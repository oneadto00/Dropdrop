package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/oneadto00/dropdrop/core/spool"
)

func TestMultiDeviceAutoDiscoverE2EESendCloseAndBurnOnReceive(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// 1. Device 1 (macOS) opens app when no Host is on LAN -> remains RoleIdle ("启动" button shown).
	hostSpoolDir := t.TempDir()
	device1, err := New(Config{
		DeviceOS:            OSMacOS,
		SpoolDir:            hostSpoolDir,
		BindIP:              "127.0.0.1",
		AllowLoopback:       true,
		DiscoveryListenAddr: "127.0.0.1:0",
		DiscoveryTargets:    []string{"127.0.0.1:1"}, // unoccupied probe target before start
		DiscoverTimeout:     120 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = device1.Stop() }()

	st1, err := device1.Boot(ctx)
	if err != nil {
		t.Fatalf("device1 Boot failed: %v", err)
	}
	if st1.Role != RoleIdle {
		t.Fatalf("device1 Role before StartHost = %q, want idle", st1.Role)
	}

	// Device 1 taps "启动" -> becomes Host on random free port!
	st1, err = device1.StartHost()
	if err != nil {
		t.Fatalf("device1 StartHost failed: %v", err)
	}
	if st1.Role != RoleHost || st1.HostAddr == "" || len(st1.Fingerprint) != 64 {
		t.Fatalf("unexpected host status: %+v", st1)
	}
	beaconTarget := net.JoinHostPort("127.0.0.1", strconv.Itoa(device1.BeaconPort()))

	// 2. Device 2 (Android) opens app -> automatically discovers Device 1 and skips "启动" screen!
	device2, err := New(Config{
		DeviceOS:         OSAndroid,
		SpoolDir:         t.TempDir(),
		DiscoveryTargets: []string{beaconTarget},
		DiscoverTimeout:  1 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = device2.Stop() }()

	st2, err := device2.Boot(ctx)
	if err != nil {
		t.Fatalf("device2 Boot failed: %v", err)
	}
	if st2.Role != RoleClient || st2.HostID != st1.DeviceID || st2.HostOS != "macos" {
		t.Fatalf("device2 failed auto-discovery join: %+v", st2)
	}

	// Prepare 2 source files on Device 2 (Android).
	srcDir := t.TempDir()
	fileA := filepath.Join(srcDir, "notes.txt")
	fileB := filepath.Join(srcDir, "archive.bin")
	contentA := []byte("Dropdrop zero-knowledge E2EE payload A")
	contentB := make([]byte, 150*1024) // > 2 x 64KiB chunks
	if _, err := io.ReadFull(rand.Reader, contentB); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileA, contentA, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, contentB, 0o600); err != nil {
		t.Fatal(err)
	}

	// Device 2 encrypts and uploads files to Host, then IMMEDIATELY closes/stops its app!
	ticket, err := device2.SendFiles(ctx, []string{fileA, fileB}, nil)
	if err != nil {
		t.Fatalf("device2 SendFiles failed: %v", err)
	}
	if len(ticket.Code) != 6 || ticket.FileCount != 2 {
		t.Fatalf("unexpected ticket: %+v", ticket)
	}
	if err := device2.Stop(); err != nil {
		t.Fatalf("device2 Stop failed: %v", err)
	}

	// Verify Host disk contains exactly 1 anonymous ciphertext file and NO plaintext filenames.
	spoolEntries, err := os.ReadDir(hostSpoolDir)
	if err != nil || len(spoolEntries) != 1 {
		t.Fatalf("expected 1 anonymous ciphertext file in host spool, got %d (err=%v)", len(spoolEntries), err)
	}
	rawOnHost, err := os.ReadFile(filepath.Join(hostSpoolDir, spoolEntries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rawOnHost, []byte("notes.txt")) || bytes.Contains(rawOnHost, contentA) {
		t.Fatal("host spool leaked plaintext filename or content!")
	}

	// 3. Device 3 (Windows) opens app, auto-discovers Host, enters 6-digit pickup code -> receives & burns!
	device3, err := New(Config{
		DeviceOS:         OSWindows,
		SpoolDir:         t.TempDir(),
		DiscoveryTargets: []string{beaconTarget},
		DiscoverTimeout:  1 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = device3.Stop() }()

	if st3, err := device3.Boot(ctx); err != nil || st3.Role != RoleClient {
		t.Fatalf("device3 Boot failed: st=%+v err=%v", st3, err)
	}

	recvDir := t.TempDir()
	// Pre-create colliding filename to verify non-destructive auto-rename ("notes (1).txt").
	if err := os.WriteFile(filepath.Join(recvDir, "notes.txt"), []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}

	saved, err := device3.ReceiveByCode(ctx, ticket.Code, recvDir, nil)
	if err != nil {
		t.Fatalf("device3 ReceiveByCode failed: %v", err)
	}
	if len(saved) != 2 {
		t.Fatalf("expected 2 saved files, got %d", len(saved))
	}
	if saved[0].Name != "notes (1).txt" {
		t.Fatalf("expected auto-deduplicated name 'notes (1).txt', got %q", saved[0].Name)
	}
	gotA, err := os.ReadFile(saved[0].Path)
	if err != nil || !bytes.Equal(gotA, contentA) {
		t.Fatal("decrypted file A mismatch")
	}
	gotB, err := os.ReadFile(saved[1].Path)
	if err != nil || !bytes.Equal(gotB, contentB) {
		t.Fatal("decrypted file B mismatch")
	}

	// Verify immediate burn on Host: 0 files left in spool directory, and 2nd pickup fails!
	spoolEntriesAfter, err := os.ReadDir(hostSpoolDir)
	if err != nil || len(spoolEntriesAfter) != 0 {
		t.Fatalf("expected 0 files in host spool after single pickup, got %d", len(spoolEntriesAfter))
	}
	if _, err := device3.ReceiveByCode(ctx, ticket.Code, t.TempDir(), nil); !errors.Is(err, spool.ErrDropUnavailable) {
		t.Fatalf("expected ErrDropUnavailable after burn, got %v", err)
	}

	// 4. Test QR Code extraction flow (Slot 2) from an unbooted iOS device directly!
	ticket2, err := device3.SendFiles(ctx, []string{fileA}, nil)
	if err != nil {
		t.Fatalf("SendFiles for QR test failed: %v", err)
	}
	device4, err := New(Config{
		DeviceOS: OSIOS,
		SpoolDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = device4.Stop() }()

	qrDest := t.TempDir()
	savedQR, err := device4.ReceiveByQR(ctx, ticket2.PickupURI, qrDest, nil)
	if err != nil {
		t.Fatalf("device4 ReceiveByQR failed: %v", err)
	}
	if len(savedQR) != 1 {
		t.Fatalf("expected 1 QR saved file, got %d", len(savedQR))
	}
	gotQR, err := os.ReadFile(savedQR[0].Path)
	if err != nil || !bytes.Equal(gotQR, contentA) {
		t.Fatal("QR decrypted content mismatch")
	}
}
