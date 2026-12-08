package transport

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oneadto00/dropdrop/core/spool"
)

func TestPinnedTLS13UploadAndOneTimeClaimBurn(t *testing.T) {
	spoolDir := t.TempDir()
	sp, err := spool.New(spool.Config{Dir: spoolDir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sp.Close() }()

	srv, err := StartServer(ServerConfig{
		BindAddr: "127.0.0.1:0",
		HostID:   "host-test-1",
		HostOS:   "macos",
		Spool:    sp,
	})
	if err != nil {
		t.Fatalf("StartServer failed: %v", err)
	}
	defer func() { _ = srv.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Wrong fingerprint must be rejected during TLS 1.3 handshake!
	badClient, err := NewClient(srv.Addr(), strings.Repeat("00", 32))
	if err != nil {
		t.Fatal(err)
	}
	defer badClient.Close()
	if _, err := badClient.Ping(ctx); err == nil {
		t.Fatal("expected TLS fingerprint mismatch error, got nil")
	}

	// 2. Pinned client succeeds Ping, UploadDrop, and single ClaimDrop.
	client, err := NewClient(srv.Addr(), srv.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	info, err := client.Ping(ctx)
	if err != nil {
		t.Fatalf("Ping failed: %v", err)
	}
	if info.HostID != "host-test-1" || info.HostOS != "macos" {
		t.Fatalf("unexpected HostInfo: %+v", info)
	}

	dropID := strings.Repeat("ab", 32)
	ciphertext := []byte(strings.Repeat("opaque-e2ee-stream-", 2048))

	exp, err := client.UploadDrop(ctx, dropID, bytes.NewReader(ciphertext))
	if err != nil {
		t.Fatalf("UploadDrop failed: %v", err)
	}
	if time.Until(exp) > 2*time.Minute+5*time.Second || time.Until(exp) < time.Minute {
		t.Fatalf("unexpected 2-minute TTL expiry: %v", exp)
	}

	// Duplicate DropID collision returns ErrDropCollision.
	if _, err := client.UploadDrop(ctx, dropID, bytes.NewReader(ciphertext)); !errors.Is(err, spool.ErrDropCollision) {
		t.Fatalf("expected ErrDropCollision, got %v", err)
	}

	// First claim succeeds and burns the drop.
	rc, err := client.ClaimDrop(ctx, dropID)
	if err != nil {
		t.Fatalf("ClaimDrop failed: %v", err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("ReadAll claimed stream failed: %v", err)
	}
	if !bytes.Equal(got, ciphertext) {
		t.Fatalf("claimed payload mismatch: got %d bytes, want %d", len(got), len(ciphertext))
	}

	// Second claim immediately returns ErrDropUnavailable.
	if _, err := client.ClaimDrop(ctx, dropID); !errors.Is(err, spool.ErrDropUnavailable) {
		t.Fatalf("expected ErrDropUnavailable on second claim, got %v", err)
	}
}
