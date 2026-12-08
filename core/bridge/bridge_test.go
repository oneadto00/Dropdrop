package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/oneadto00/dropdrop/core/engine"
)

func TestBridgeDispatchEndToEndContract(t *testing.T) {
	eng, err := engine.New(engine.Config{
		DeviceOS:            engine.OSLinux,
		SpoolDir:            t.TempDir(),
		BindIP:              "127.0.0.1",
		AllowLoopback:       true,
		DiscoveryListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Stop() }()

	router := NewRouter(eng)
	var events []string
	emit := func(ev string) { events = append(events, ev) }

	// 1. Initial status is idle
	raw := router.DispatchJSON(context.Background(), `{"id":"1","method":"status"}`, emit)
	var resp struct {
		ID   string         `json:"id"`
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &resp); err != nil || !resp.OK || resp.Data["role"] != "idle" {
		t.Fatalf("unexpected idle status response: %s", raw)
	}

	// 2. StartHost transitions to host and emits status event
	raw = router.DispatchJSON(context.Background(), `{"id":"2","method":"startHost"}`, emit)
	if err := json.Unmarshal([]byte(raw), &resp); err != nil || !resp.OK || resp.Data["role"] != "host" {
		t.Fatalf("unexpected startHost response: %s", raw)
	}

	// 3. SendFiles encrypts and returns 6-digit code + pickupUri
	srcFile := filepath.Join(t.TempDir(), "hello.txt")
	want := []byte("bridge-contract-e2ee-test-content")
	if err := os.WriteFile(srcFile, want, 0o600); err != nil {
		t.Fatal(err)
	}
	sendReq, _ := json.Marshal(map[string]any{
		"id":     "3",
		"method": "sendFiles",
		"params": map[string]any{"paths": []string{srcFile}},
	})
	raw = router.DispatchJSON(context.Background(), string(sendReq), emit)
	if err := json.Unmarshal([]byte(raw), &resp); err != nil || !resp.OK {
		t.Fatalf("sendFiles failed: %s", raw)
	}
	code, _ := resp.Data["code"].(string)
	if len(code) != 6 {
		t.Fatalf("expected 6-digit code, got %q", code)
	}

	// 4. ReceiveByCode decrypts and burns
	destDir := t.TempDir()
	recvReq, _ := json.Marshal(map[string]any{
		"id":     "4",
		"method": "receiveByCode",
		"params": map[string]any{"code": code, "destDir": destDir},
	})
	raw = router.DispatchJSON(context.Background(), string(recvReq), emit)
	if err := json.Unmarshal([]byte(raw), &resp); err != nil || !resp.OK {
		t.Fatalf("receiveByCode failed: %s", raw)
	}
	got, err := os.ReadFile(filepath.Join(destDir, "hello.txt"))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("decrypted file content mismatch: got=%q err=%v", string(got), err)
	}

	// 5. Re-claiming returns unified DROP_UNAVAILABLE error code
	raw = router.DispatchJSON(context.Background(), string(recvReq), emit)
	var errResp Response
	if err := json.Unmarshal([]byte(raw), &errResp); err != nil || errResp.OK || errResp.Error == nil || errResp.Error.Code != "DROP_UNAVAILABLE" {
		t.Fatalf("expected DROP_UNAVAILABLE on second claim, got: %s", raw)
	}

	// 6. Stop returns cleanly to idle
	raw = router.DispatchJSON(context.Background(), `{"id":"5","method":"stop"}`, emit)
	if err := json.Unmarshal([]byte(raw), &resp); err != nil || !resp.OK || resp.Data["role"] != "idle" {
		t.Fatalf("expected idle after stop, got: %s", raw)
	}
	if len(events) < 3 {
		t.Fatalf("expected status + progress events emitted, got %d", len(events))
	}
}
