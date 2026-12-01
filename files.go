package u1

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// What is stored on a U1 is Moonraker's "gcodes" root. The host sees it as
// one storage named local, so a file is "local/part.gcode" to the host and
// "part.gcode" under the root to Moonraker.

const (
	// storageName is the first segment of every path this driver reports.
	storageName = "local"
	// moonrakerRoot is the Moonraker file root that storage is.
	moonrakerRoot = "gcodes"

	methodDirectory    = "server.files.get_directory"
	methodMetadata     = "server.files.metadata"
	methodMakeFolder   = "server.files.post_directory"
	methodDeleteFolder = "server.files.delete_directory"
	methodDeleteFile   = "server.files.delete_file"
	methodPrintStart   = "printer.print.start"

	// notifyFilesChanged is what Moonraker sends when anything under a root
	// changes, whoever changed it.
	notifyFilesChanged = "notify_filelist_changed"

	// previewLimit is the largest picture this driver passes on. The host
	// takes no more.
	previewLimit = 1 << 20

	// fileChangeBacklog bounds the changes waiting for the host.
	fileChangeBacklog = 32
)

// printable are the files a U1 prints.
//
//nolint:gochecknoglobals // a fixed list, read-only after init.
var printable = []string{".gcode", ".g", ".gco"}

// hiddenFolders are folders of the root the firmware keeps for itself.
//
//nolint:gochecknoglobals // a fixed list, read-only after init.
var hiddenFolders = []string{"calibration_data", "shaper_calibrate"}

var (
	_ connectorapi.Filesystem  = (*Session)(nil)
	_ connectorapi.FileManager = (*Session)(nil)
)

// refusedCall is a call the machine answered with an error of its own.
type refusedCall struct {
	method  string
	message string
}

func (r *refusedCall) Error() string { return "snapmaker-u1: " + r.method + ": " + r.message }

// machineReason is what the machine said, for a call it refused.
func machineReason(err error) string {
	var refused *refusedCall
	if errors.As(err, &refused) {
		return refused.message
	}

	return err.Error()
}

// rpc makes one call on a session that has begun and decodes its answer.
func (s *Session) rpc(ctx context.Context, method string, params, into any) error {
	result, refusal, err := s.call(ctx, method, params)
	if err != nil {
		return err
	}

	if refusal != nil {
		return &refusedCall{method: method, message: refusal.Message}
	}

	if into == nil {
		return nil
	}

	return decodeResult(method, result, into)
}

// underRoot turns a host path into the path under Moonraker's root. The
// storage itself is the empty path.
func underRoot(hostPath string) (string, bool) {
	trimmed := strings.Trim(hostPath, "/")
	if trimmed == storageName {
		return "", true
	}

	rest, found := strings.CutPrefix(trimmed, storageName+"/")

	return rest, found && rest != ""
}

// rooted is a path under the root as Moonraker's file calls name it.
func rooted(relative string) string {
	if relative == "" {
		return moonrakerRoot
	}

	return moonrakerRoot + "/" + relative
}

func isPrintable(name string) bool {
	return slices.Contains(printable, strings.ToLower(path.Ext(name)))
}

// directoryReply is what server.files.get_directory answers.
type directoryReply struct {
	Dirs []struct {
		Name     string  `json:"dirname"`
		Modified float64 `json:"modified"`
	} `json:"dirs"`
	Files []struct {
		Name     string  `json:"filename"`
		Size     int64   `json:"size"`
		Modified float64 `json:"modified"`
	} `json:"files"`
	Disk struct {
		Free *int64 `json:"free"`
	} `json:"disk_usage"`
}

// metadataReply is the part of server.files.metadata this driver reads.
type metadataReply struct {
	Size          int64   `json:"size"`
	Modified      float64 `json:"modified"`
	EstimatedTime float64 `json:"estimated_time"`
	LayerHeight   float64 `json:"layer_height"`
	FilamentType  string  `json:"filament_type"`
	// What each filament of the file is, by its number. They are read
	// leniently in mapping.go: a slicer writes them as it likes.
	FilamentUsed   json.RawMessage `json:"filament_used_mm"`
	FilamentColors json.RawMessage `json:"filament_colors"`
	Thumbnails     []struct {
		Width  int    `json:"width"`
		Height int    `json:"height"`
		Size   int    `json:"size"`
		Path   string `json:"relative_path"`
	} `json:"thumbnails"`
}

// Storages is the one storage of a U1, with the free space last read.
func (s *Session) Storages(context.Context) ([]connectorapi.Storage, error) {
	free, known := s.free.Load(), s.freeKnown.Load()

	return []connectorapi.Storage{{
		Mountpoint: "/" + storageName, Name: storageName, Type: "LOCAL",
		FreeSpace: free, FreeSpaceKnown: known,
	}}, nil
}

// List is one folder, or one file with what its slicer wrote about it.
func (s *Session) List(ctx context.Context, hostPath string) (connectorapi.Listing, error) {
	if err := connectorapi.RefusePathEscape(hostPath); err != nil {
		return connectorapi.Listing{}, err
	}

	if strings.Trim(hostPath, "/") == "" {
		return connectorapi.Listing{
			Directory: connectorapi.File{Folder: true},
			Entries:   []connectorapi.File{{Path: storageName, Name: storageName, Folder: true}},
		}, nil
	}

	relative, ok := underRoot(hostPath)
	if !ok {
		return connectorapi.Listing{}, listingRefused(hostPath, "this printer has one storage, "+storageName)
	}

	if isPrintable(relative) {
		if listing, err := s.listFile(ctx, relative); err == nil {
			return listing, nil
		}
	}

	return s.listFolder(ctx, hostPath, relative)
}

func (s *Session) listFolder(ctx context.Context, hostPath, relative string) (connectorapi.Listing, error) {
	var reply directoryReply

	params := map[string]any{"path": rooted(relative), "extended": false}
	if err := s.rpc(ctx, methodDirectory, params, &reply); err != nil {
		return connectorapi.Listing{}, listingRefused(hostPath, machineReason(err))
	}

	if reply.Disk.Free != nil {
		s.free.Store(*reply.Disk.Free)
		s.freeKnown.Store(true)
	}

	prefix := storageName
	if relative != "" {
		prefix += "/" + relative
	}

	listing := connectorapi.Listing{Directory: connectorapi.File{
		Path: prefix, Name: path.Base(prefix), Folder: true,
	}}

	for _, dir := range reply.Dirs {
		if strings.HasPrefix(dir.Name, ".") || relative == "" && slices.Contains(hiddenFolders, dir.Name) {
			continue
		}

		listing.Entries = append(listing.Entries, connectorapi.File{
			Path: prefix + "/" + dir.Name, Name: dir.Name, Folder: true, Modified: int64(dir.Modified),
		})
	}

	for _, file := range reply.Files {
		if strings.HasPrefix(file.Name, ".") || !isPrintable(file.Name) {
			continue
		}

		listing.Entries = append(listing.Entries, connectorapi.File{
			Path: prefix + "/" + file.Name, Name: file.Name, Size: file.Size, Modified: int64(file.Modified),
		})
	}

	return listing, nil
}

// listFile is a listing of one file: its size, and what the slicer wrote.
func (s *Session) listFile(ctx context.Context, relative string) (connectorapi.Listing, error) {
	meta, err := s.metadata(ctx, relative)
	if err != nil {
		return connectorapi.Listing{}, err
	}

	file := connectorapi.File{
		Path: storageName + "/" + relative, Name: path.Base(relative),
		Size: meta.Size, Modified: int64(meta.Modified),
		EstimatedSeconds: int64(meta.EstimatedTime),
		LayerHeightMM:    meta.LayerHeight,
		Material:         meta.FilamentType,
	}

	// The largest picture the slicer left that the host will take.
	best := -1

	for index, thumb := range meta.Thumbnails {
		if thumb.Size > previewLimit || thumb.Path == "" {
			continue
		}

		if best < 0 || thumb.Width > meta.Thumbnails[best].Width {
			best = index
		}
	}

	if best >= 0 {
		picture := path.Join(path.Dir(relative), meta.Thumbnails[best].Path)
		if raw, fetchErr := s.fetch(ctx, picture); fetchErr == nil {
			file.Preview = raw
		}
	}

	return connectorapi.Listing{Directory: file}, nil
}

func (s *Session) metadata(ctx context.Context, relative string) (metadataReply, error) {
	var meta metadataReply

	err := s.rpc(ctx, methodMetadata, map[string]any{"filename": relative}, &meta)

	return meta, err
}

// fetch reads one small file out of the root: over HTTP from a machine this
// driver dialled, and through the relay from one that dialled in.
func (s *Session) fetch(ctx context.Context, relative string) ([]byte, error) {
	target := "/server/files/" + moonrakerRoot + "/" + escapePath(relative)

	if s.httpBase == "" {
		var reply struct {
			Status int    `json:"status"`
			Body   string `json:"body"`
		}

		if err := s.rpc(ctx, relayHTTPGet, map[string]any{"path": target}, &reply); err != nil {
			return nil, err
		}

		if reply.Status != http.StatusOK {
			return nil, fmt.Errorf("snapmaker-u1: %s answered %d", target, reply.Status)
		}

		return base64.StdEncoding.DecodeString(reply.Body)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.httpBase+target, nil)
	if err != nil {
		return nil, fmt.Errorf("snapmaker-u1: %s: %w", target, err)
	}

	response, err := s.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("snapmaker-u1: %s: %w", target, err)
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("snapmaker-u1: %s answered %d", target, response.StatusCode)
	}

	return io.ReadAll(io.LimitReader(response.Body, previewLimit))
}

func escapePath(relative string) string {
	segments := strings.Split(relative, "/")
	for index, segment := range segments {
		segments[index] = url.PathEscape(segment)
	}

	return strings.Join(segments, "/")
}

// CreateFolder makes one folder.
func (s *Session) CreateFolder(ctx context.Context, hostPath string) error {
	return s.changeFiles(ctx, hostPath, methodMakeFolder, nil)
}

// DeleteFile removes one file.
func (s *Session) DeleteFile(ctx context.Context, hostPath string) error {
	return s.changeFiles(ctx, hostPath, methodDeleteFile, nil)
}

// DeleteFolder removes one folder and what is in it, as the machine's own
// screen does.
func (s *Session) DeleteFolder(ctx context.Context, hostPath string) error {
	return s.changeFiles(ctx, hostPath, methodDeleteFolder, map[string]any{"force": true})
}

func (s *Session) changeFiles(ctx context.Context, hostPath, method string, extra map[string]any) error {
	if err := connectorapi.RefusePathEscape(hostPath); err != nil {
		return err
	}

	relative, ok := underRoot(hostPath)
	if !ok || relative == "" {
		return fileChangeRefused(hostPath, "that path is not inside the storage "+storageName)
	}

	params := map[string]any{"path": rooted(relative)}
	for key, value := range extra {
		params[key] = value
	}

	if err := s.rpc(ctx, method, params, nil); err != nil {
		return fileChangeRefused(hostPath, machineReason(err))
	}

	return nil
}

func listingRefused(hostPath, reason string) error {
	return connectorapi.ListingRefused.New("the printer would not list that path").
		With(fault.StringParam("path", hostPath), fault.StringParam("machine_reason", reason),
			fault.StringParam("reason", reason)).
		Wrap(connectorapi.ErrListingRefused)
}

func fileChangeRefused(hostPath, reason string) error {
	return connectorapi.FileChangeRefused.New("the printer refused that change to its storage").
		With(fault.StringParam("path", hostPath), fault.StringParam("machine_reason", reason),
			fault.StringParam("reason", reason)).
		Wrap(connectorapi.ErrFileChangeRefused)
}

// FilesChanged is what changed on the storage, whoever changed it. The host
// finds it by its name. It closes with the session.
func (s *Session) FilesChanged() <-chan connectorapi.FileChange { return s.fileChanges }

// filesChanged turns one notify_filelist_changed into a change for the host.
func (s *Session) filesChanged(params json.RawMessage) {
	var carried []struct {
		Action string `json:"action"`
		Item   struct {
			Path     string  `json:"path"`
			Root     string  `json:"root"`
			Size     int64   `json:"size"`
			Modified float64 `json:"modified"`
		} `json:"item"`
		Source *struct {
			Path string `json:"path"`
			Root string `json:"root"`
		} `json:"source_item"`
	}

	if json.Unmarshal(params, &carried) != nil {
		return
	}

	for _, change := range carried {
		if change.Source != nil && change.Source.Root == moonrakerRoot {
			s.fileChange(connectorapi.FileChange{
				File: connectorapi.File{Path: storageName + "/" + change.Source.Path}, Removed: true,
			})
		}

		if change.Item.Root != moonrakerRoot || strings.HasPrefix(path.Base(change.Item.Path), ".") ||
			strings.HasPrefix(change.Item.Path, ".") {
			continue
		}

		folder := strings.HasSuffix(change.Action, "_dir")
		s.fileChange(connectorapi.FileChange{
			File: connectorapi.File{
				Path: storageName + "/" + change.Item.Path, Name: path.Base(change.Item.Path),
				Folder: folder, Size: change.Item.Size, Modified: int64(change.Item.Modified),
			},
			Removed: strings.HasPrefix(change.Action, "delete_"),
		})
	}
}

// fileChange queues one change and never waits. A host that is not reading
// is told to list the storage again when it next does.
func (s *Session) fileChange(change connectorapi.FileChange) {
	select {
	case s.fileChanges <- change:
	default:
		select {
		case <-s.fileChanges:
		default:
		}

		select {
		case s.fileChanges <- connectorapi.FileChange{
			File: connectorapi.File{Path: storageName, Folder: true}, Rescan: true,
		}:
		default:
		}
	}
}
