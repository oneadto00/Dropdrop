package cluster_suite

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

	"github.com/oneadto00/dropdrop/core/engine"
	"github.com/oneadto00/dropdrop/core/spool"
)

// TestSuiteFiveOSClusterEndToEnd simulates all five Dropdrop platforms
// (iOS Host + Windows, Android, Linux, macOS Clients) auto-discovering and exchanging E2EE drops.
func TestSuiteFiveOSClusterEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// 1. iOS device boots on an empty LAN -> stays idle ("启动" button) -> taps StartHost!
	iosSpool := t.TempDir()
	iosHost, err := engine.New(engine.Config{
		DeviceOS:            engine.OSIOS,
		SpoolDir:            iosSpool,
		BindIP:              "127.0.0.1",
		AllowLoopback:       true,
		DiscoveryListenAddr: "127.0.0.1:0",
		DiscoveryTargets:    []string{"127.0.0.1:1"},
		DiscoverTimeout:     100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = iosHost.Stop() }()

	if st, err := iosHost.Boot(ctx); err != nil || st.Role != engine.RoleIdle {
		t.Fatalf("iOS initial boot should be idle, got st=%+v err=%v", st, err)
	}
	hostSt, err := iosHost.StartHost()
	if err != nil || hostSt.Role != engine.RoleHost {
		t.Fatalf("iOS StartHost failed: st=%+v err=%v", hostSt, err)
	}
	beaconTarget := net.JoinHostPort("127.0.0.1", strconv.Itoa(iosHost.BeaconPort()))

	newAutoClient := func(osType engine.DeviceOS) *engine.Engine {
		t.Helper()
		eng, err := engine.New(engine.Config{
			DeviceOS:         osType,
			SpoolDir:         t.TempDir(),
			DiscoveryTargets: []string{beaconTarget},
			DiscoverTimeout:  1500 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		st, err := eng.Boot(ctx)
		if err != nil || st.Role != engine.RoleClient || st.HostOS != "ios" {
			t.Fatalf("%s auto-discovery failed: st=%+v err=%v", osType, st, err)
		}
		return eng
	}

	winClient := newAutoClient(engine.OSWindows)
	defer func() { _ = winClient.Stop() }()
	androidClient := newAutoClient(engine.OSAndroid)
	defer func() { _ = androidClient.Stop() }()
	linuxClient := newAutoClient(engine.OSLinux)
	defer func() { _ = linuxClient.Stop() }()

	// 2. Windows sends 3 files (0B + text + 300KiB random binary), then closes its app!
	srcDir := t.TempDir()
	f0 := filepath.Join(srcDir, "empty.flag")
	f1 := filepath.Join(srcDir, "plan.md")
	f2 := filepath.Join(srcDir, "video.bin")
	d1 := []byte("# Zero-Knowledge LAN Transfer\n")
	d2 := make([]byte, 300*1024)
	if _, err := io.ReadFull(rand.Reader, d2); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(f0, nil, 0o600)
	_ = os.WriteFile(f1, d1, 0o600)
	_ = os.WriteFile(f2, d2, 0o600)

	ticket, err := winClient.SendFiles(ctx, []string{f0, f1, f2}, nil)
	if err != nil {
		t.Fatalf("Windows SendFiles failed: %v", err)
	}
	_ = winClient.Stop() // Sender closes completely before receiver fetches!

	// 3. Android extracts via 6-digit pickup code -> decrypted files match & Host immediately burns ciphertext.
	androidDest := t.TempDir()
	saved, err := androidClient.ReceiveByCode(ctx, ticket.Code, androidDest, nil)
	if err != nil {
		t.Fatalf("Android ReceiveByCode failed: %v", err)
	}
	if len(saved) != 3 {
		t.Fatalf("expected 3 saved files, got %d", len(saved))
	}
	if got1, _ := os.ReadFile(saved[1].Path); !bytes.Equal(got1, d1) {
		t.Fatal("plan.md mismatch")
	}
	if got2, _ := os.ReadFile(saved[2].Path); !bytes.Equal(got2, d2) {
		t.Fatal("video.bin mismatch")
	}

	// Host spool must already be completely empty; Linux attempting same code must fail!
	if entries, _ := os.ReadDir(iosSpool); len(entries) != 0 {
		t.Fatalf("expected 0 spool files on iOS host after burn, found %d", len(entries))
	}
	if _, err := linuxClient.ReceiveByCode(ctx, ticket.Code, t.TempDir(), nil); !errors.Is(err, spool.ErrDropUnavailable) {
		t.Fatalf("Linux second claim should get ErrDropUnavailable, got %v", err)
	}

	// 4. Linux sends a file -> unbooted macOS client extracts directly via QR URI (AP-isolation fallback)!
	ticketQR, err := linuxClient.SendFiles(ctx, []string{f1}, nil)
	if err != nil {
		t.Fatalf("Linux SendFiles failed: %v", err)
	}
	macClient, err := engine.New(engine.Config{
		DeviceOS: engine.OSMacOS,
		SpoolDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = macClient.Stop() }()

	macDest := t.TempDir()
	macSaved, err := macClient.ReceiveByQR(ctx, ticketQR.PickupURI, macDest, nil)
	if err != nil || len(macSaved) != 1 {
		t.Fatalf("macOS ReceiveByQR failed: saved=%+v err=%v", macSaved, err)
	}
	if got, _ := os.ReadFile(macSaved[0].Path); !bytes.Equal(got, d1) {
		t.Fatal("macOS QR decrypted file mismatch")
	}

	// 5. Stopping iOS Host leaves zero artifacts and resets Host to idle.
	if err := iosHost.Stop(); err != nil {
		t.Fatalf("iOS Stop failed: %v", err)
	}
	if st := iosHost.Status(); st.Role != engine.RoleIdle {
		t.Fatalf("expected iOS host role=idle after stop, got %q", st.Role)
	}
	if entries, _ := os.ReadDir(iosSpool); len(entries) != 0 {
		t.Fatalf("expected 0 spool files after host stop, found %d", len(entries))
	}
}
