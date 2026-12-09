package clipboard_suite

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/oneadto00/dropdrop/core/clipboard"
	"github.com/oneadto00/dropdrop/core/engine"
)

// TestSuiteFiveOSClipboardStrictUnicastAndZeroRetention spins up 5 real Engine nodes
// (Windows, macOS, iOS, Android, Linux) over pinned TLS 1.3 + SSE and verifies:
// 1. All 5 OS types are reported accurately in online rosters.
// 2. Sending clipboard from macOS -> Android delivers ONLY to Android; Windows/iOS/Linux receive nothing.
// 3. Host writes 0 files to disk and drops fail immediately with ErrTargetOffline once target disconnects.
func TestSuiteFiveOSClipboardStrictUnicastAndZeroRetention(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	hostSpool := t.TempDir()
	hostEng, err := engine.New(engine.Config{
		DeviceOS:            engine.OSMacOS,
		SpoolDir:            hostSpool,
		BindIP:              "127.0.0.1",
		AllowLoopback:       true,
		DiscoveryListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hostEng.Stop() }()

	if _, err := hostEng.StartHost(); err != nil {
		t.Fatalf("StartHost failed: %v", err)
	}
	beaconTarget := net.JoinHostPort("127.0.0.1", strconv.Itoa(hostEng.BeaconPort()))

	type peerNode struct {
		eng      *engine.Engine
		incoming chan engine.ClipboardMessage
	}

	nodes := map[engine.DeviceOS]*peerNode{
		engine.OSMacOS: {eng: hostEng, incoming: make(chan engine.ClipboardMessage, 4)},
	}

	for _, osType := range []engine.DeviceOS{engine.OSWindows, engine.OSIOS, engine.OSAndroid, engine.OSLinux} {
		eng, err := engine.New(engine.Config{
			DeviceOS:         osType,
			SpoolDir:         t.TempDir(),
			DiscoveryTargets: []string{beaconTarget},
			DiscoverTimeout:  2 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func(e *engine.Engine) { _ = e.Stop() }(eng)

		if st, err := eng.Boot(ctx); err != nil || st.Role != engine.RoleClient {
			t.Fatalf("%s auto-discovery failed: st=%+v err=%v", osType, st, err)
		}
		nodes[osType] = &peerNode{eng: eng, incoming: make(chan engine.ClipboardMessage, 4)}
	}

	var rosterMu sync.Mutex
	var latestRoster []clipboard.PeerInfo
	allFiveReady := make(chan struct{})
	var readyOnce sync.Once

	for osType, node := range nodes {
		osCopy := osType
		nCopy := node
		err := nCopy.eng.JoinClipboard(
			ctx,
			func(peers []clipboard.PeerInfo) {
				if osCopy == engine.OSMacOS {
					rosterMu.Lock()
					latestRoster = peers
					if len(peers) == 5 {
						readyOnce.Do(func() { close(allFiveReady) })
					}
					rosterMu.Unlock()
				}
			},
			func(msg engine.ClipboardMessage) {
				nCopy.incoming <- msg
			},
		)
		if err != nil {
			t.Fatalf("%s JoinClipboard failed: %v", osType, err)
		}
	}

	select {
	case <-allFiveReady:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for all 5 OS peers to appear online")
	}

	// Verify all 5 distinct OS identifiers are present.
	rosterMu.Lock()
	seenOS := make(map[string]bool)
	for _, p := range latestRoster {
		seenOS[p.DeviceOS] = true
	}
	rosterMu.Unlock()
	for _, wantOS := range []string{"windows", "macos", "ios", "android", "linux"} {
		if !seenOS[wantOS] {
			t.Fatalf("missing OS %q in online clipboard roster", wantOS)
		}
	}

	// macOS sends clipboard strictly to Android.
	androidID := nodes[engine.OSAndroid].eng.Status().DeviceID
	secretClip := "Dropdrop 定向单播剪切板测试 · 仅 Android 可见"
	if err := nodes[engine.OSMacOS].eng.SendClipboardText(ctx, androidID, secretClip); err != nil {
		t.Fatalf("SendClipboardText(macOS -> Android) failed: %v", err)
	}

	// Android MUST receive the exact unmasked text.
	select {
	case msg := <-nodes[engine.OSAndroid].incoming:
		if msg.Text != secretClip || msg.FromOS != "macos" {
			t.Fatalf("Android received unexpected clipboard message: %+v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Android did not receive targeted clipboard message")
	}

	// Windows, iOS, Linux, and macOS MUST NOT receive any notification!
	for _, otherOS := range []engine.DeviceOS{engine.OSWindows, engine.OSIOS, engine.OSLinux, engine.OSMacOS} {
		select {
		case unexpected := <-nodes[otherOS].incoming:
			t.Fatalf("non-target device %s unexpectedly received clipboard: %+v", otherOS, unexpected)
		case <-time.After(60 * time.Millisecond):
		}
	}

	// Host disk spool must have ZERO files (zero persistence).
	if entries, err := os.ReadDir(hostSpool); err != nil || len(entries) != 0 {
		t.Fatalf("expected 0 disk files on host for clipboard relay, found %d (err=%v)", len(entries), err)
	}

	// Self-targeting is rejected.
	macID := nodes[engine.OSMacOS].eng.Status().DeviceID
	if err := nodes[engine.OSMacOS].eng.SendClipboardText(ctx, macID, "nope"); !errors.Is(err, clipboard.ErrSelfTarget) {
		t.Fatalf("expected ErrSelfTarget, got %v", err)
	}

	// Once Android leaves clipboard, sending immediately fails with ErrTargetOffline (zero queuing!).
	nodes[engine.OSAndroid].eng.LeaveClipboard()
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := nodes[engine.OSMacOS].eng.SendClipboardText(ctx, androidID, "offline-check")
		if errors.Is(err, clipboard.ErrTargetOffline) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected ErrTargetOffline after Android disconnected, got %v", err)
		}
		time.Sleep(25 * time.Millisecond)
	}
}
