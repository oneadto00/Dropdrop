package discovery

import (
	"errors"
	"net"
	"regexp"
	"sort"
)

var virtualIfacePattern = regexp.MustCompile(`(?i)^(utun|tun|tap|bridge|docker|br-|veth|vmnet|vboxnet|vethernet|awdl|llw|feth|zt|tailscale|wg)`)

type InterfaceAddr struct {
	IP   net.IP
	Mask net.IPMask
}

type InterfaceInput struct {
	Name       string
	IsUp       bool
	IsLoopback bool
	Addrs      []InterfaceAddr
}

type Candidate struct {
	InterfaceName string `json:"interfaceName"`
	Address       string `json:"address"`
	Broadcast     string `json:"broadcast,omitempty"`
	IsUsable      bool   `json:"isUsable"`
	IsVirtual     bool   `json:"isVirtual"`
}

func isSkippedIPv4(ip4 net.IP) bool {
	// Skip 169.254.0.0/16 (link-local) and 198.18.0.0/15 (proxy benchmark/FakeIP).
	if ip4[0] == 169 && ip4[1] == 254 {
		return true
	}
	if ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) {
		return true
	}
	return false
}

func subnetPriority(ip4 net.IP) int {
	switch {
	case ip4[0] == 192 && ip4[1] == 168:
		return 0
	case ip4[0] == 10:
		return 1
	case ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31:
		return 2
	default:
		return 3
	}
}

func computeBroadcast(ip4 net.IP, mask net.IPMask) string {
	if len(mask) != net.IPv4len {
		return ""
	}
	// Ignore /31 and /32 point-to-point masks.
	if mask[3] >= 0xfe && mask[0] == 0xff && mask[1] == 0xff && mask[2] == 0xff {
		return ""
	}
	bcast := make(net.IP, net.IPv4len)
	for i := 0; i < net.IPv4len; i++ {
		bcast[i] = ip4[i] | ^mask[i]
	}
	return bcast.String()
}

// RankAddresses filters and orders IPv4 interface addresses, prioritizing usable physical
// private LAN interfaces over virtual/VPN adapters and link-local ranges.
func RankAddresses(ifaces []InterfaceInput) []Candidate {
	type scored struct {
		cand     Candidate
		priority int
	}
	var list []scored

	for _, iface := range ifaces {
		if !iface.IsUp || iface.IsLoopback {
			continue
		}
		isVirt := virtualIfacePattern.MatchString(iface.Name)
		for _, addr := range iface.Addrs {
			ip4 := addr.IP.To4()
			if ip4 == nil || ip4.IsLoopback() {
				continue
			}
			usable := !isSkippedIPv4(ip4)
			list = append(list, scored{
				cand: Candidate{
					InterfaceName: iface.Name,
					Address:       ip4.String(),
					Broadcast:     computeBroadcast(ip4, addr.Mask),
					IsUsable:      usable,
					IsVirtual:     isVirt,
				},
				priority: subnetPriority(ip4),
			})
		}
	}

	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.cand.IsUsable != b.cand.IsUsable {
			return a.cand.IsUsable
		}
		if !a.cand.IsUsable {
			return false
		}
		if a.cand.IsVirtual != b.cand.IsVirtual {
			return !a.cand.IsVirtual
		}
		return a.priority < b.priority
	})

	out := make([]Candidate, len(list))
	for i, item := range list {
		out[i] = item.cand
	}
	return out
}

// SystemCandidates inspects the machine's active network interfaces and returns ranked IPv4 candidates.
func SystemCandidates() ([]Candidate, error) {
	sysIfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	inputs := make([]InterfaceInput, 0, len(sysIfaces))
	for _, sif := range sysIfaces {
		addrs, err := sif.Addrs()
		if err != nil {
			continue
		}
		in := InterfaceInput{
			Name:       sif.Name,
			IsUp:       sif.Flags&net.FlagUp != 0,
			IsLoopback: sif.Flags&net.FlagLoopback != 0,
		}
		for _, a := range addrs {
			switch v := a.(type) {
			case *net.IPNet:
				in.Addrs = append(in.Addrs, InterfaceAddr{IP: v.IP, Mask: v.Mask})
			case *net.IPAddr:
				in.Addrs = append(in.Addrs, InterfaceAddr{IP: v.IP})
			}
		}
		inputs = append(inputs, in)
	}
	return RankAddresses(inputs), nil
}

// BestLANAddress selects the highest-ranked usable LAN IPv4 address.
// If allowLoopbackFallback is true and no physical LAN interface is up, "127.0.0.1" is returned.
func BestLANAddress(allowLoopbackFallback bool) (string, []Candidate, error) {
	candidates, err := SystemCandidates()
	if err != nil && !allowLoopbackFallback {
		return "", nil, err
	}
	for _, c := range candidates {
		if c.IsUsable {
			return c.Address, candidates, nil
		}
	}
	if allowLoopbackFallback {
		return "127.0.0.1", candidates, nil
	}
	return "", candidates, errors.New("no usable LAN IPv4 interface available")
}
