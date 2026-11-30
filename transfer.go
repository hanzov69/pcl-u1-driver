package u1

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"strconv"

	"github.com/gorilla/websocket"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// A file reaches a U1 through Moonraker's own upload, which is an HTTP form.
// A machine this driver dialled takes it straight. A machine that dialled in
// has no HTTP this server can reach, so the bytes go down the tunnel as
// binary frames and the relay on the machine posts the same form to the
// Moonraker beside it. Moonraker never sends or reads a binary frame of its
// own, so the two cannot be confused.

const (
	// The calls the relay answers itself and does not pass to Moonraker.
	relayInfo        = "konnect.info"
	relayHTTPGet     = "konnect.http.get"
	relayUploadBegin = "konnect.upload.begin"
	relayUploadEnd   = "konnect.upload.end"
	relayUploadAbort = "konnect.upload.abort"

	// featureUpload is what a relay that can take a file says it has.
	featureUpload = "upload"

	// uploadChunk is how much of a file one frame or one read carries.
	uploadChunk = 256 << 10
)

var _ connectorapi.Transfers = (*Session)(nil)

// Send puts one file on the machine and confirms it landed.
func (s *Session) Send(ctx context.Context, up connectorapi.Upload) error {
	if !s.caps.Has(connectorapi.VerbFileUpload) {
		return connectorapi.CapabilityNotSupported.New("the printer cannot take a file from this server").
			With(fault.StringParam("verb", connectorapi.VerbFileUpload.String()))
	}

	if err := connectorapi.RefusePathEscape(up.Path); err != nil {
		return err
	}

	relative, ok := underRoot(up.Path)
	if !ok || relative == "" {
		return transferRefused(up.Path, "that path is not inside the storage "+storageName)
	}

	if !s.sending.CompareAndSwap(false, true) {
		return connectorapi.TransferBusy.New("the printer is already taking a file").
			With(fault.StringParam("path", up.Path)).Wrap(connectorapi.ErrTransferBusy)
	}

	defer s.sending.Store(false)

	size := up.Content.Size()
	progress := connectorapi.Progress{Total: size}

	report := func() {
		if up.Progress != nil {
			up.Progress(progress)
		}
	}

	report()

	content, err := up.Content.Open(ctx, 0)
	if err != nil {
		return transferFailed(up.Path, "the file could not be read on this server: "+err.Error())
	}

	defer func() { _ = content.Close() }()

	counted := &countingReader{from: content, each: func(sent int64) {
		progress.Sent = min(sent, size)
		report()
	}}

	if s.httpBase != "" {
		err = s.uploadHTTP(ctx, relative, size, counted)
	} else {
		err = s.uploadTunnel(ctx, relative, size, counted)
	}

	if err != nil {
		var refused *refusedCall
		if errors.As(err, &refused) {
			return transferRefused(up.Path, refused.message)
		}

		return transferFailed(up.Path, err.Error())
	}

	// Moonraker reads a new file before it answers for it, so the size it
	// reports is the size that landed.
	meta, err := s.metadata(ctx, relative)

	switch {
	case err != nil:
		return connectorapi.TransferNotOnStorage.New("the file is not on the printer's storage").
			With(fault.StringParam("path", up.Path), fault.IntParam("expected_size", size),
				fault.StringParam("found", "absent"))
	case meta.Size != size:
		return connectorapi.TransferNotOnStorage.New("the file on the printer's storage is not the one sent").
			With(fault.StringParam("path", up.Path), fault.IntParam("expected_size", size),
				fault.StringParam("found", strconv.FormatInt(meta.Size, 10)))
	}

	progress.Sent, progress.Received, progress.Known = size, size, true
	report()

	return nil
}

// uploadHTTP posts Moonraker's upload form. The length is worked out ahead,
// so the file is streamed and never held.
func (s *Session) uploadHTTP(ctx context.Context, relative string, size int64, content io.Reader) error {
	var head bytes.Buffer

	form := multipart.NewWriter(&head)
	_ = form.WriteField("root", moonrakerRoot)

	if dir := path.Dir(relative); dir != "." {
		_ = form.WriteField("path", dir)
	}

	if _, err := form.CreateFormFile("file", path.Base(relative)); err != nil {
		return fmt.Errorf("build the upload form: %w", err)
	}

	tail := "\r\n--" + form.Boundary() + "--\r\n"
	body := io.MultiReader(&head, io.LimitReader(content, size), bytes.NewReader([]byte(tail)))

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.httpBase+"/server/files/upload", body)
	if err != nil {
		return fmt.Errorf("build the upload: %w", err)
	}

	request.ContentLength = int64(head.Len()) + size + int64(len(tail))
	request.Header.Set("Content-Type", form.FormDataContentType())

	response, err := s.client.Do(request)
	if err != nil {
		return fmt.Errorf("send the file: %w", err)
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode >= http.StatusBadRequest {
		said, _ := io.ReadAll(io.LimitReader(response.Body, 512))

		return &refusedCall{method: "upload", message: fmt.Sprintf("HTTP %d %s", response.StatusCode, bytes.TrimSpace(said))}
	}

	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, uploadChunk))

	return nil
}

// uploadTunnel sends the file down the tunnel for the relay to post.
func (s *Session) uploadTunnel(ctx context.Context, relative string, size int64, content io.Reader) error {
	begin := map[string]any{"root": moonrakerRoot, "path": relative, "size": size}
	if err := s.rpc(ctx, relayUploadBegin, begin, nil); err != nil {
		return err
	}

	buffer := make([]byte, uploadChunk)

	for sent := int64(0); sent < size; {
		if err := ctx.Err(); err != nil {
			s.abortUpload()

			return err
		}

		n, err := io.ReadFull(content, buffer[:min(int64(uploadChunk), size-sent)])
		if n > 0 {
			if writeErr := s.writeBinary(buffer[:n]); writeErr != nil {
				return writeErr
			}

			sent += int64(n)
		}

		if err != nil && sent < size {
			s.abortUpload()

			return fmt.Errorf("read the file on this server: %w", err)
		}
	}

	return s.rpc(ctx, relayUploadEnd, nil, nil)
}

// abortUpload tells the relay to drop what it has. The caller has given up,
// so this call is bounded by the session's own timeout and not by theirs.
func (s *Session) abortUpload() {
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()

	_ = s.rpc(ctx, relayUploadAbort, nil, nil)
}

// writeBinary puts one binary frame on the wire.
func (s *Session) writeBinary(data []byte) error {
	s.writing.Lock()
	defer s.writing.Unlock()

	if err := s.conn.SetWriteDeadline(s.deadline()); err != nil {
		return fmt.Errorf("%w: arm the write deadline: %w", ErrUnreachable, err)
	}

	if err := s.conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
		return fmt.Errorf("%w: send a part of the file: %w", ErrUnreachable, err)
	}

	return nil
}

// countingReader reports how much has been read, a chunk at a time.
type countingReader struct {
	from io.Reader
	each func(sent int64)
	sent int64
	told int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.from.Read(p)
	c.sent += int64(n)

	if c.sent-c.told >= uploadChunk || err != nil {
		c.told = c.sent
		c.each(c.sent)
	}

	return n, err
}

func transferRefused(hostPath, reason string) error {
	return connectorapi.TransferRefused.New("the printer refused the file").
		With(fault.StringParam("path", hostPath), fault.StringParam("machine_reason", reason),
			fault.StringParam("reason", reason)).
		Wrap(connectorapi.ErrTransferRefused)
}

func transferFailed(hostPath, reason string) error {
	return connectorapi.TransferFailed.New("the file did not reach the printer").
		With(fault.StringParam("path", hostPath), fault.StringParam("event", "FAILED"),
			fault.StringParam("machine_reason", reason), fault.StringParam("reason", reason)).
		Wrap(connectorapi.ErrTransferFailed)
}
