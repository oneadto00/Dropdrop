package clipboard

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const testHostFP = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestMaskUnmaskRoundTripAndAADIsolation(t *testing.T) {
	secret := "OTP: 849201 https://internal.lan/demo"
	masked, err := MaskText(testHostFP, "peer-mac", "peer-android", secret)
	if err != nil {
		t.Fatalf("MaskText failed: %v", err)
	}
	if strings.Contains(masked.CipherB64, "849201") || strings.Contains(masked.CipherB64, "OTP") {
		t.Fatal("masked payload leaked plaintext")
	}

	got, err := UnmaskText(testHostFP, "peer-mac", "peer-android", masked)
	if err != nil || got != secret {
		t.Fatalf("UnmaskText = %q (err=%v), want %q", got, err, secret)
	}

	// Wrong target peer AAD must be rejected!
	if _, err := UnmaskText(testHostFP, "peer-mac", "peer-windows", masked); !errors.Is(err, ErrInvalidMaskFrame) {
		t.Fatalf("expected ErrInvalidMaskFrame for wrong target peer, got %v", err)
	}

	// Oversized text rejected cleanly.
	if _, err := MaskText(testHostFP, "peer-mac", "peer-android", strings.Repeat("a", MaxTextBytes+1)); !errors.Is(err, ErrClipboardTooLarge) {
		t.Fatalf("expected ErrClipboardTooLarge, got %v", err)
	}
}

func TestHubStrictUnicastAcrossFourOnlineDevices(t *testing.T) {
	hub := NewHub()
	defer hub.Close()

	_, chWin, unregWin, err := hub.Register("p-win", "windows")
	if err != nil {
		t.Fatal(err)
	}
	defer unregWin()
	_, chMac, unregMac, err := hub.Register("p-mac", "macos")
	if err != nil {
		t.Fatal(err)
	}
	defer unregMac()
	_, chIOS, unregIOS, err := hub.Register("p-ios", "ios")
	if err != nil {
		t.Fatal(err)
	}
	defer unregIOS()
	_, chAnd, unregAnd, err := hub.Register("p-and", "android")
	if err != nil {
		t.Fatal(err)
	}
	defer unregAnd()

	drainRoster := func(ch <-chan HubEvent) {
		for {
			select {
			case ev := <-ch:
				if ev.Type != "peers" {
					t.Fatalf("unexpected non-roster event during setup: %+v", ev)
				}
			default:
				return
			}
		}
	}
	drainRoster(chWin)
	drainRoster(chMac)
	drainRoster(chIOS)
	drainRoster(chAnd)

	// macOS sends strictly to Android among 4 online devices.
	masked, err := MaskText(testHostFP, "p-mac", "p-and", "hello-android-only")
	if err != nil {
		t.Fatal(err)
	}
	if err := hub.SendUnicast("p-mac", "p-and", *masked); err != nil {
		t.Fatalf("SendUnicast failed: %v", err)
	}

	// Android receives the clipboard frame immediately.
	select {
	case ev := <-chAnd:
		if ev.Type != "clipboard" || ev.Clipboard == nil {
			t.Fatalf("expected clipboard event on Android, got %+v", ev)
		}
		plain, err := UnmaskText(testHostFP, ev.Clipboard.FromPeerID, ev.Clipboard.TargetPeerID, &ev.Clipboard.Payload)
		if err != nil || plain != "hello-android-only" {
			t.Fatalf("Android unmask failed: plain=%q err=%v", plain, err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for Android clipboard event")
	}

	// Windows, iOS, and macOS MUST receive ZERO clipboard notifications!
	for name, ch := range map[string]<-chan HubEvent{"Windows": chWin, "iOS": chIOS, "macOS": chMac} {
		select {
		case ev := <-ch:
			t.Fatalf("non-target peer %s unexpectedly received event: %+v", name, ev)
		case <-time.After(40 * time.Millisecond):
		}
	}

	// Once Android goes offline, sending to Android fails immediately with ErrTargetOffline (no caching!).
	unregAnd()
	if err := hub.SendUnicast("p-mac", "p-and", *masked); !errors.Is(err, ErrTargetOffline) {
		t.Fatalf("expected ErrTargetOffline after Android disconnect, got %v", err)
	}
}
