package u1_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
)

// tunnel is what konnect's u1 backend is on a real machine, in Go: it joins
// the server's connection to Moonraker's, and answers the calls named
// konnect.* itself. konnect/tunnel.py is the one that ships. This one exists
// so the driver's half is tested against the same exchange.
type tunnel struct {
	up, down *websocket.Conn
	machine  string
	// plain is a relay from before the konnect.* calls: it passes everything.
	plain bool

	writing sync.Mutex
	upload  *struct {
		dir, name string
		size      int64
		body      bytes.Buffer
	}
}

// plainRelays are the cases that asked for a relay with no calls of its own.
//
//nolint:gochecknoglobals // set by a case before it dials, read by its relay.
var plainRelays sync.Map

func plainRelay(t *testing.T) bool {
	t.Helper()

	_, plain := plainRelays.Load(t.Name())

	return plain
}

func (j *tunnel) toServer(kind int, data []byte) error {
	j.writing.Lock()
	defer j.writing.Unlock()

	return j.up.WriteMessage(kind, data)
}

func (j *tunnel) fromMachine() {
	defer func() { _, _ = j.up.Close(), j.down.Close() }()

	for {
		kind, data, err := j.down.ReadMessage()
		if err != nil || j.toServer(kind, data) != nil {
			return
		}
	}
}

func (j *tunnel) fromServer() {
	defer func() { _, _ = j.up.Close(), j.down.Close() }()

	for {
		kind, data, err := j.up.ReadMessage()
		if err != nil {
			return
		}

		if kind == websocket.BinaryMessage {
			if j.upload != nil {
				j.upload.body.Write(data)
			}

			continue
		}

		var call struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			ID     uint64          `json:"id"`
		}

		if j.plain || json.Unmarshal(data, &call) != nil || !strings.HasPrefix(call.Method, "konnect.") {
			if j.down.WriteMessage(kind, data) != nil {
				return
			}

			continue
		}

		frame := map[string]any{"jsonrpc": "2.0", "id": call.ID}
		if result, refusal := j.answer(call.Method, call.Params); refusal != "" {
			frame["error"] = map[string]any{"code": 400, "message": refusal}
		} else {
			frame["result"] = result
		}

		encoded, _ := json.Marshal(frame)
		if j.toServer(websocket.TextMessage, encoded) != nil {
			return
		}
	}
}

func (j *tunnel) answer(method string, params json.RawMessage) (result any, refusal string) {
	switch method {
	case "konnect.info":
		return map[string]any{"version": "test", "features": []string{"upload", "http.get"}}, ""
	case "konnect.http.get":
		var asked struct {
			Path string `json:"path"`
		}

		_ = json.Unmarshal(params, &asked)

		response, err := http.Get(j.machine + asked.Path) //nolint:noctx // a test relay.
		if err != nil {
			return nil, err.Error()
		}

		defer func() { _ = response.Body.Close() }()

		body, _ := io.ReadAll(response.Body)

		return map[string]any{"status": response.StatusCode, "body": base64.StdEncoding.EncodeToString(body)}, ""
	case "konnect.upload.begin":
		var asked struct {
			Path string `json:"path"`
			Size int64  `json:"size"`
		}

		_ = json.Unmarshal(params, &asked)
		j.upload = &struct {
			dir, name string
			size      int64
			body      bytes.Buffer
		}{dir: path.Dir(asked.Path), name: path.Base(asked.Path), size: asked.Size}

		return map[string]any{}, ""
	case "konnect.upload.abort":
		j.upload = nil

		return map[string]any{}, ""
	case "konnect.upload.end":
		return j.finish()
	default:
		return nil, "Method not found"
	}
}

func (j *tunnel) finish() (any, string) {
	taken := j.upload
	j.upload = nil

	if taken == nil || int64(taken.body.Len()) != taken.size {
		return nil, "the file did not arrive whole"
	}

	var form bytes.Buffer

	writer := multipart.NewWriter(&form)
	_ = writer.WriteField("root", "gcodes")

	if taken.dir != "." {
		_ = writer.WriteField("path", taken.dir)
	}

	part, _ := writer.CreateFormFile("file", taken.name)
	_, _ = part.Write(taken.body.Bytes())
	_ = writer.Close()

	response, err := http.Post(j.machine+"/server/files/upload", writer.FormDataContentType(), &form) //nolint:noctx // a test relay.
	if err != nil {
		return nil, err.Error()
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode >= http.StatusBadRequest {
		said, _ := io.ReadAll(response.Body)

		return nil, "HTTP " + response.Status + " " + strings.TrimSpace(string(said))
	}

	return map[string]any{"size": taken.size}, ""
}
