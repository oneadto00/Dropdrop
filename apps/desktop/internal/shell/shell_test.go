package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/oneadto00/dropdrop/core/engine"
)

type stubDialogs struct {
	files   []string
	destDir string
}

func (s *stubDialogs) PickFiles() ([]string, error) {
	return s.files, nil
}

func (s *stubDialogs) PickDestDir(string) (string, error) {
	return s.destDir, nil
}

type stubClipboard struct {
	text string
}

func (c *stubClipboard) ReadText() (string, error) { return c.text, nil }
func (c *stubClipboard) WriteText(t string) error  { c.text = t; return nil }

func TestDesktopShellFullBridgeFlow(t *testing.T) {
	srcFile := filepath.Join(t.TempDir(), "report.txt")
	want := []byte("desktop-shell-e2ee-payload")
	if err := os.WriteFile(srcFile, want, 0o600); err != nil {
		t.Fatal(err)
	}
	destDir := t.TempDir()

	ctrl, err := NewController(Config{
		EngineConfig: engine.Config{
			DeviceOS:            engine.OSWindows,
			SpoolDir:            t.TempDir(),
			BindIP:              "127.0.0.1",
			AllowLoopback:       true,
			DiscoveryListenAddr: "127.0.0.1:0",
		},
		Dialogs:     &stubDialogs{files: []string{srcFile}, destDir: destDir},
		Clipboard:   &stubClipboard{text: "initial-desktop-clip"},
		DefaultDest: destDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctrl.Close() }()

	ctx := context.Background()
	invoke := func(method string, params map[string]any) map[string]any {
		t.Helper()
		reqBytes, _ := json.Marshal(map[string]any{"id": "1", "method": method, "params": params})
		raw := ctrl.InvokeJSON(ctx, string(reqBytes), nil)
		var out struct {
			OK    bool           `json:"ok"`
			Data  map[string]any `json:"data"`
			Error map[string]any `json:"error"`
		}
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatalf("invalid JSON response for %s: %s", method, raw)
		}
		if !out.OK {
			t.Fatalf("%s failed: %+v", method, out.Error)
		}
		return out.Data
	}

	// 1. Desktop scanQr reports unsupported cleanly (falls back to 6-digit code UI).
	scanData := invoke("scanQr", nil)
	if scanData["unsupported"] != true {
		t.Fatalf("expected scanQr unsupported=true on desktop, got %+v", scanData)
	}

	// 2. StartHost transitions to host.
	st := invoke("startHost", nil)
	if st["role"] != "host" {
		t.Fatalf("expected role=host, got %+v", st)
	}

	// 3. PickFiles returns native file metadata.
	picked := invoke("pickFiles", nil)
	filesList, _ := picked["files"].([]any)
	if len(filesList) != 1 {
		t.Fatalf("expected 1 picked file, got %+v", picked)
	}

	// 4. SendFiles encrypts and yields 6-digit pickup code.
	ticket := invoke("sendFiles", map[string]any{"paths": []string{srcFile}})
	code, _ := ticket["code"].(string)
	if len(code) != 6 {
		t.Fatalf("expected 6-digit code, got %q", code)
	}

	// 5. ReceiveByCode automatically invokes PickDestDir when destDir omitted by UI!
	recv := invoke("receiveByCode", map[string]any{"code": code})
	savedList, _ := recv["saved"].([]any)
	if len(savedList) != 1 {
		t.Fatalf("expected 1 saved file, got %+v", recv)
	}
	got, err := os.ReadFile(filepath.Join(destDir, "report.txt"))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("decrypted report.txt mismatch: got=%q err=%v", string(got), err)
	}

	// 6. Native clipboard bridge read/write contract.
	readClip := invoke("readClipboard", nil)
	if readClip["text"] != "initial-desktop-clip" {
		t.Fatalf("unexpected readClipboard: %+v", readClip)
	}
	writeClip := invoke("writeClipboard", map[string]any{"text": "updated-from-peer"})
	if writeClip["written"] != true {
		t.Fatalf("unexpected writeClipboard: %+v", writeClip)
	}
	readAfter := invoke("readClipboard", nil)
	if readAfter["text"] != "updated-from-peer" {
		t.Fatalf("expected updated clipboard text, got %+v", readAfter)
	}
}
