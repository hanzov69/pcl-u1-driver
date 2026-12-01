package u1sim

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
)

// The storage of the fake: Moonraker's "gcodes" root, held in memory. It
// answers the file calls and the two HTTP routes a client of Moonraker uses,
// and it tells every open connection when something under the root changes.

const (
	methodDirectory    = "server.files.get_directory"
	methodMetadata     = "server.files.metadata"
	methodMakeFolder   = "server.files.post_directory"
	methodDeleteFolder = "server.files.delete_directory"
	methodDeleteFile   = "server.files.delete_file"
	methodPrintStart   = "printer.print.start"
	methodRestart      = "printer.firmware_restart"

	notifyFilesChanged = "notify_filelist_changed"

	root         = "gcodes"
	uploadRoute  = "/server/files/upload"
	fileRoute    = "/server/files/" + root + "/"
	freeBytes    = 26013560832
	modifiedAt   = 1793669388.93
	slicedFor    = 4478
	uploadMemory = 1 << 20
)

// Thumbnail is the picture the fake's slicer left in every file: a one pixel
// PNG.
//
//nolint:gochecknoglobals // a fixture, read-only after init.
var Thumbnail, _ = base64.StdEncoding.DecodeString(
	"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")

// PutFile puts one file on the storage, as a slicer sending it would.
func (h *Host) PutFile(name string, content []byte) {
	h.mu.Lock()
	h.files[name] = content
	h.mu.Unlock()

	h.Notify(notifyFilesChanged, []any{map[string]any{
		"action": "create_file",
		"item":   map[string]any{"path": name, "root": root, "size": len(content), "modified": modifiedAt},
	}})
}

// Slice puts a file on the storage with what its slicer said of each
// filament: the length used, the type and the colour, by filament number.
func (h *Host) Slice(name string, usedMM []float64, types string, colors []string) {
	h.mu.Lock()
	h.files[name] = []byte("G28\n")
	h.sliced[name] = map[string]any{
		"filament_used_mm": usedMM, "filament_type": types, "filament_colors": colors,
	}
	h.mu.Unlock()
}

// File is one file of the storage, and whether it is there.
func (h *Host) File(name string) ([]byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	content, held := h.files[name]

	return content, held
}

// Notify sends one notification to every open connection.
func (h *Host) Notify(method string, params any) {
	h.mu.Lock()
	open := slices.Clone(h.conns)
	h.mu.Unlock()

	frame := map[string]any{"jsonrpc": jsonrpcVersion, "method": method, "params": params}
	for _, held := range open {
		_ = held.write(frame)
	}
}

// under is a path Moonraker's file calls name, without the root.
func under(named string) (string, bool) {
	if named == root {
		return "", true
	}

	return strings.CutPrefix(named, root+"/")
}

func (h *Host) answerFiles(id uint64, method string, params json.RawMessage) (map[string]any, bool) {
	var asked struct {
		Path     string `json:"path"`
		Filename string `json:"filename"`
	}

	_ = json.Unmarshal(params, &asked)

	switch method {
	case methodDirectory:
		return h.directory(id, asked.Path), true
	case methodMetadata:
		return h.metadata(id, asked.Filename), true
	case methodMakeFolder, methodDeleteFolder, methodDeleteFile:
		return h.change(id, method, asked.Path), true
	case methodPrintStart:
		return h.printStart(id, asked.Filename), true
	case methodRestart:
		return resultFrame(id, "ok"), true
	default:
		return nil, false
	}
}

func (h *Host) directory(id uint64, named string) map[string]any {
	relative, ok := under(named)

	h.mu.Lock()
	defer h.mu.Unlock()

	if !ok || relative != "" && !h.dirs[relative] {
		return errorFrame(id, requestRefused, "Directory does not exist")
	}

	dirs, files := []any{}, []any{}

	for dir := range h.dirs {
		if path.Dir(dir) == orDot(relative) {
			dirs = append(dirs, map[string]any{"dirname": path.Base(dir), "modified": modifiedAt})
		}
	}

	for name, content := range h.files {
		if path.Dir(name) == orDot(relative) {
			files = append(files, map[string]any{
				"filename": path.Base(name), "size": len(content), "modified": modifiedAt,
			})
		}
	}

	return resultFrame(id, map[string]any{
		"dirs": dirs, "files": files,
		"disk_usage": map[string]any{"free": freeBytes, "total": freeBytes * 2, "used": freeBytes},
	})
}

func orDot(relative string) string {
	if relative == "" {
		return "."
	}

	return relative
}

func (h *Host) metadata(id uint64, name string) map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()

	content, held := h.files[name]
	if !held {
		return errorFrame(id, requestRefused, "Metadata not available for <"+name+">")
	}

	stem := strings.TrimSuffix(path.Base(name), path.Ext(name))

	meta := map[string]any{
		"filename": name, "size": len(content), "modified": modifiedAt,
		"estimated_time": slicedFor, "layer_height": 0.2, "filament_type": "PLA;PETG",
		"thumbnails": []any{map[string]any{
			"width": 300, "height": 300, "size": len(Thumbnail),
			"relative_path": ".thumbs/" + stem + "-300x300.png",
		}},
	}

	for key, value := range h.sliced[name] {
		meta[key] = value
	}

	return resultFrame(id, meta)
}

func (h *Host) change(id uint64, method, named string) map[string]any {
	relative, ok := under(named)
	if !ok || relative == "" {
		return errorFrame(id, requestRefused, "Invalid path")
	}

	h.mu.Lock()

	_, isFile := h.files[relative]
	isDir := h.dirs[relative]

	var refusal, action string

	switch {
	case method == methodMakeFolder && (isDir || isFile):
		refusal = "Path already exists"
	case method == methodMakeFolder:
		h.dirs[relative], action = true, "create_dir"
	case method == methodDeleteFile && !isFile:
		refusal = "File does not exist"
	case method == methodDeleteFile:
		delete(h.files, relative)

		action = "delete_file"
	case !isDir:
		refusal = "Directory does not exist"
	default:
		delete(h.dirs, relative)

		for name := range h.files {
			if strings.HasPrefix(name, relative+"/") {
				delete(h.files, name)
			}
		}

		action = "delete_dir"
	}

	h.mu.Unlock()

	if refusal != "" {
		return errorFrame(id, requestRefused, refusal)
	}

	h.Notify(notifyFilesChanged, []any{map[string]any{
		"action": action, "item": map[string]any{"path": relative, "root": root},
	}})

	return resultFrame(id, map[string]any{"action": action})
}

func (h *Host) printStart(id uint64, name string) map[string]any {
	if _, held := h.File(name); !held {
		return errorFrame(id, requestRefused, "File not found: "+name)
	}

	go h.Push(map[string]map[string]any{
		"print_stats": {
			"state": "printing", "filename": name, "print_duration": 0.0, "total_duration": 0.0,
			"filament_used": 0.0,
		},
		"display_status": {"progress": 0.0},
	})

	return resultFrame(id, "ok")
}

// upload takes Moonraker's upload form.
func (h *Host) upload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	if err := r.ParseMultipartForm(uploadMemory); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	file, header, err := r.FormFile("file")
	if err != nil || r.FormValue("root") != root {
		http.Error(w, "the form names no file under the gcodes root", http.StatusBadRequest)

		return
	}

	defer func() { _ = file.Close() }()

	content, err := io.ReadAll(file)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	name := path.Join(r.FormValue("path"), header.Filename)

	if message, refused := h.refusal("upload"); refused {
		http.Error(w, message, http.StatusForbidden)

		return
	}

	h.PutFile(name, content)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{
		"item": map[string]any{"path": name, "root": root, "size": len(content)}, "action": "create_file",
	}})
}

// download serves one file of the root. A picture under .thumbs is the
// fixture, for a file that is there.
func (h *Host) download(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, fileRoute)

	if strings.HasPrefix(path.Base(path.Dir(name)), ".thumbs") || strings.HasPrefix(name, ".thumbs/") {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(Thumbnail)

		return
	}

	content, held := h.File(name)
	if !held {
		http.NotFound(w, r)

		return
	}

	_, _ = w.Write(content)
}

// overHTTP answers one call over HTTP, as Moonraker serves every call both
// ways. konnect reads what the machine is this way before it has a tunnel.
func (h *Host) overHTTP(method string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		frame := h.answer(0, method, nil)

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"result": frame["result"]})
	}
}
