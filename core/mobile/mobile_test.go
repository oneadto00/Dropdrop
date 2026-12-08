package mobile

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/oneadto00/dropdrop/core/engine"
)

type countingProgress struct {
	calls atomic.Int32
}

func (c *countingProgress) OnProgress(_, _ int64) {
	c.calls.Add(1)
}

func TestMobileNodeJSONEndToEndTransfer(t *testing.T) {
	// Spin up a loopback Host engine so mobile Nodes can exercise full JSON bridge methods.
	hostEng, err := engine.New(engine.Config{
		DeviceOS:            engine.OSMacOS,
		SpoolDir:            t.TempDir(),
		BindIP:              "127.0.0.1",
		AllowLoopback:       true,
		DiscoveryListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hostEng.Stop() }()

	hostSt, err := hostEng.StartHost()
	if err != nil {
		t.Fatal(err)
	}

	iosSender, err := NewNode("ios", t.TempDir())
	if err != nil {
		t.Fatalf("NewNode(ios) failed: %v", err)
	}
	defer func() { _ = iosSender.Stop() }()

	stRaw, err := iosSender.StatusJSON()
	if err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	if err := json.Unmarshal([]byte(stRaw), &st); err != nil {
		t.Fatal(err)
	}
	if st["role"] != "idle" || st["deviceOS"] != "ios" {
		t.Fatalf("unexpected initial status: %v", st)
	}

	// Join Host via JoinURI
	if _, err := iosSender.ConnectJoinURIJSON(hostSt.JoinURI); err != nil {
		t.Fatalf("ConnectJoinURIJSON failed: %v", err)
	}

	srcFile := filepath.Join(t.TempDir(), "photo.png")
	wantBytes := []byte("mobile-bridge-e2ee-binary-data")
	if err := os.WriteFile(srcFile, wantBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	pathsJSON, _ := json.Marshal([]string{srcFile})
	prog := &countingProgress{}

	ticketJSON, err := iosSender.SendFilesJSON(string(pathsJSON), prog)
	if err != nil {
		t.Fatalf("SendFilesJSON failed: %v", err)
	}
	if prog.calls.Load() == 0 {
		t.Fatal("expected ProgressListener callbacks during SendFilesJSON")
	}

	var ticket engine.SendTicket
	if err := json.Unmarshal([]byte(ticketJSON), &ticket); err != nil {
		t.Fatal(err)
	}

	// Android receiver connects and claims via 6-digit code JSON API
	androidRecv, err := NewNode("android", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = androidRecv.Stop() }()
	if _, err := androidRecv.ConnectJoinURIJSON(hostSt.JoinURI); err != nil {
		t.Fatal(err)
	}

	destDir := t.TempDir()
	savedJSON, err := androidRecv.ReceiveByCodeJSON(ticket.Code, destDir, prog)
	if err != nil {
		t.Fatalf("ReceiveByCodeJSON failed: %v", err)
	}
	var saved []engine.SavedFile
	if err := json.Unmarshal([]byte(savedJSON), &saved); err != nil || len(saved) != 1 {
		t.Fatalf("unexpected saved response: %s (err=%v)", savedJSON, err)
	}
	gotBytes, err := os.ReadFile(saved[0].Path)
	if err != nil || !bytes.Equal(gotBytes, wantBytes) {
		t.Fatal("mobile bridge decrypted file mismatch")
	}

	// Verify invalid OS rejected cleanly.
	if _, err := NewNode("unknown-os", filepath.Join(os.TempDir(), "dd-invalid")); err == nil {
		t.Fatal("expected error for unsupported OS")
	}
}
