package discovery

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRankAddressesPrioritizesPhysicalPrivateLAN(t *testing.T) {
	mask24 := net.CIDRMask(24, 32)
	inputs := []InterfaceInput{
		{
			Name: "utun3",
			IsUp: true,
			Addrs: []InterfaceAddr{
				{IP: net.ParseIP("198.18.0.1"), Mask: net.CIDRMask(15, 32)},
				{IP: net.ParseIP("192.168.100.2"), Mask: mask24},
			},
		},
		{
			Name: "en0",
			IsUp: true,
			Addrs: []InterfaceAddr{
				{IP: net.ParseIP("169.254.12.34"), Mask: net.CIDRMask(16, 32)},
				{IP: net.ParseIP("10.0.1.8"), Mask: mask24},
			},
		},
		{
			Name: "eth0",
			IsUp: true,
			Addrs: []InterfaceAddr{
				{IP: net.ParseIP("192.168.1.42"), Mask: mask24},
			},
		},
	}

	ranked := RankAddresses(inputs)
	if len(ranked) != 5 {
		t.Fatalf("expected 5 candidates, got %d", len(ranked))
	}
	if ranked[0].Address != "192.168.1.42" || ranked[0].Broadcast != "192.168.1.255" {
		t.Fatalf("top candidate = %+v, want 192.168.1.42 (bcast 192.168.1.255)", ranked[0])
	}
	if ranked[1].Address != "10.0.1.8" {
		t.Fatalf("second candidate = %+v, want physical 10.0.1.8 before virtual utun3", ranked[1])
	}
	if ranked[2].Address != "192.168.100.2" || !ranked[2].IsVirtual {
		t.Fatalf("third candidate = %+v, want virtual 192.168.100.2", ranked[2])
	}
	if ranked[3].IsUsable || ranked[4].IsUsable {
		t.Fatalf("expected link-local and 198.18.* to be marked unusable: %+v %+v", ranked[3], ranked[4])
	}
}

func TestUDPBeaconAutoDiscoveryRoundTrip(t *testing.T) {
	fp := strings.Repeat("a5", 32)
	beacon, err := StartBeacon(BeaconConfig{
		ListenAddr:  "127.0.0.1:0",
		HostID:      "host-alpha",
		HostOS:      "macos",
		ServiceAddr: "127.0.0.1",
		ServicePort: 54321,
		Fingerprint: fp,
	})
	if err != nil {
		t.Fatalf("StartBeacon failed: %v", err)
	}
	defer func() { _ = beacon.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	target := net.JoinHostPort("127.0.0.1", strconv.Itoa(beacon.LocalPort()))
	found, err := Discover(ctx, DiscoverOptions{
		TargetAddrs: []string{target},
		FirstOnly:   true,
	})
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	if len(found) != 1 {
		t.Fatalf("expected 1 discovered host, got %d", len(found))
	}
	got := found[0]
	if got.HostID != "host-alpha" || got.HostOS != "macos" || got.Port != 54321 || got.Fingerprint != fp {
		t.Fatalf("unexpected announcement: %+v", got)
	}
}
