package discovery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"sync"
	"time"
)

const (
	DefaultDiscoveryPort = 53319
	MulticastGroupIPv4   = "239.255.77.88"
	ProtocolVersion      = 2
	magicProbe           = "DROPDROP_V2_PROBE"
	magicHost            = "DROPDROP_V2_HOST"
	maxPacketBytes       = 2048
)

type probePacket struct {
	Magic string `json:"magic"`
	Nonce string `json:"nonce"`
}

type HostAnnouncement struct {
	Magic       string `json:"magic"`
	Protocol    int    `json:"protocol"`
	HostID      string `json:"hostId"`
	HostOS      string `json:"hostOS"`
	Addr        string `json:"addr"`
	Port        int    `json:"port"`
	Fingerprint string `json:"fingerprint"`
	Goodbye     bool   `json:"goodbye,omitempty"`
	Nonce       string `json:"nonce,omitempty"`
}

type BeaconConfig struct {
	ListenAddr  string // Defaults to ":53319"; use "127.0.0.1:0" in unit tests
	HostID      string
	HostOS      string
	ServiceAddr string
	ServicePort int
	Fingerprint string
}

// Beacon responds to LAN UDP discovery probes (multicast, subnet broadcast, and unicast)
// so peers opening the Dropdrop app automatically detect an active Host without manual entry.
type Beacon struct {
	cfg      BeaconConfig
	conn     *net.UDPConn
	mcastCon *net.UDPConn
	wg       sync.WaitGroup
	closed   chan struct{}
	once     sync.Once
}

func StartBeacon(cfg BeaconConfig) (*Beacon, error) {
	if cfg.HostID == "" || cfg.ServiceAddr == "" || cfg.ServicePort <= 0 || len(cfg.Fingerprint) != 64 {
		return nil, errors.New("incomplete beacon configuration")
	}
	listenAddr := cfg.ListenAddr
	if listenAddr == "" {
		listenAddr = ":" + strconv.Itoa(DefaultDiscoveryPort)
	}
	udpAddr, err := net.ResolveUDPAddr("udp4", listenAddr)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp4", udpAddr)
	if err != nil {
		return nil, err
	}

	b := &Beacon{
		cfg:    cfg,
		conn:   conn,
		closed: make(chan struct{}),
	}

	// Best-effort IPv4 multicast group join when bound to standard port on wildcard interface.
	if udpAddr.IP == nil || udpAddr.IP.IsUnspecified() {
		if mAddr, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(MulticastGroupIPv4, strconv.Itoa(b.LocalPort()))); err == nil {
			if mc, err := net.ListenMulticastUDP("udp4", nil, mAddr); err == nil {
				b.mcastCon = mc
				b.wg.Add(1)
				go b.serveConn(mc)
			}
		}
	}

	b.wg.Add(1)
	go b.serveConn(conn)
	return b, nil
}

func (b *Beacon) LocalPort() int {
	if addr, ok := b.conn.LocalAddr().(*net.UDPAddr); ok {
		return addr.Port
	}
	return DefaultDiscoveryPort
}

func (b *Beacon) serveConn(c *net.UDPConn) {
	defer b.wg.Done()
	buf := make([]byte, maxPacketBytes)
	for {
		n, remote, err := c.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-b.closed:
				return
			default:
			}
			continue
		}
		var probe probePacket
		if err := json.Unmarshal(buf[:n], &probe); err != nil || probe.Magic != magicProbe {
			continue
		}
		reply := HostAnnouncement{
			Magic:       magicHost,
			Protocol:    ProtocolVersion,
			HostID:      b.cfg.HostID,
			HostOS:      b.cfg.HostOS,
			Addr:        b.cfg.ServiceAddr,
			Port:        b.cfg.ServicePort,
			Fingerprint: b.cfg.Fingerprint,
			Nonce:       probe.Nonce,
		}
		payload, err := json.Marshal(reply)
		if err != nil {
			continue
		}
		_, _ = b.conn.WriteToUDP(payload, remote)
	}
}

func (b *Beacon) Close() error {
	var err error
	b.once.Do(func() {
		close(b.closed)
		if b.mcastCon != nil {
			_ = b.mcastCon.Close()
		}
		err = b.conn.Close()
		b.wg.Wait()
	})
	return err
}

type DiscoverOptions struct {
	Port        int      // Defaults to DefaultDiscoveryPort (53319)
	TargetAddrs []string // Optional explicit target host:port list (used in tests or manual hints)
	FirstOnly   bool     // Return immediately as soon as the first valid Host responds
}

// Discover broadcasts/multicasts UDP discovery probes across active LAN interfaces
// and collects live HostAnnouncements until ctx expires or FirstOnly is satisfied.
func Discover(ctx context.Context, opts DiscoverOptions) ([]HostAnnouncement, error) {
	port := opts.Port
	if port <= 0 {
		port = DefaultDiscoveryPort
	}

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()

	var nonceBytes [12]byte
	_, _ = rand.Read(nonceBytes[:])
	nonce := hex.EncodeToString(nonceBytes[:])
	probeBytes, err := json.Marshal(probePacket{
		Magic: magicProbe,
		Nonce: nonce,
	})
	if err != nil {
		return nil, err
	}

	targets := buildProbeTargets(port, opts.TargetAddrs)

	sendProbes := func() {
		for _, dst := range targets {
			_, _ = conn.WriteToUDP(probeBytes, dst)
		}
	}
	sendProbes()

	seen := make(map[string]HostAnnouncement)
	var results []HostAnnouncement

	// Close socket promptly when context finishes to unblock ReadFromUDP.
	stopDone := make(chan struct{})
	defer close(stopDone)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetReadDeadline(time.Now())
		case <-stopDone:
		}
	}()

	reprobe := time.NewTicker(180 * time.Millisecond)
	defer reprobe.Stop()
	go func() {
		for {
			select {
			case <-stopDone:
				return
			case <-ctx.Done():
				return
			case <-reprobe.C:
				sendProbes()
			}
		}
	}()

	buf := make([]byte, maxPacketBytes)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				continue
			}
			break
		}

		var ann HostAnnouncement
		if err := json.Unmarshal(buf[:n], &ann); err != nil {
			continue
		}
		if ann.Magic != magicHost || ann.Protocol != ProtocolVersion || ann.Goodbye {
			continue
		}
		if ann.HostID == "" || ann.Addr == "" || ann.Port <= 0 || len(ann.Fingerprint) != 64 {
			continue
		}
		if ann.Nonce != "" && ann.Nonce != nonce {
			continue
		}
		if _, dup := seen[ann.HostID]; dup {
			continue
		}
		seen[ann.HostID] = ann
		results = append(results, ann)
		if opts.FirstOnly {
			return results, nil
		}
	}

	return results, nil
}

func buildProbeTargets(port int, explicit []string) []*net.UDPAddr {
	var targets []*net.UDPAddr
	added := make(map[string]bool)
	add := func(hostPort string) {
		if added[hostPort] {
			return
		}
		if ua, err := net.ResolveUDPAddr("udp4", hostPort); err == nil {
			added[hostPort] = true
			targets = append(targets, ua)
		}
	}

	if len(explicit) > 0 {
		for _, hp := range explicit {
			add(hp)
		}
		return targets
	}

	portStr := strconv.Itoa(port)
	add(net.JoinHostPort(MulticastGroupIPv4, portStr))
	add(net.JoinHostPort("255.255.255.255", portStr))
	add(net.JoinHostPort("127.0.0.1", portStr))

	if cands, err := SystemCandidates(); err == nil {
		for _, c := range cands {
			if c.IsUsable && c.Broadcast != "" {
				add(net.JoinHostPort(c.Broadcast, portStr))
			}
		}
	}
	return targets
}
