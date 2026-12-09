package clipboard

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

var (
	ErrHubClosed      = errors.New("clipboard hub is closed")
	ErrInvalidPeer    = errors.New("invalid peer id or unsupported OS")
	ErrTargetOffline  = errors.New("target device is not online")
	ErrSelfTarget     = errors.New("cannot send clipboard to self")
	ErrTargetBusy     = errors.New("target device clipboard channel is busy")
	ErrSenderOffline  = errors.New("sender device is not connected to clipboard hub")
)

type PeerInfo struct {
	PeerID          string `json:"peerId"`
	DeviceOS        string `json:"deviceOS"`
	Label           string `json:"label"`
	ConnectedAtUnix int64  `json:"connectedAtUnixMs"`
}

type IncomingClipboard struct {
	FromPeerID   string        `json:"fromPeerId"`
	FromOS       string        `json:"fromOS"`
	FromLabel    string        `json:"fromLabel"`
	TargetPeerID string        `json:"targetPeerId"`
	Payload      MaskedPayload `json:"payload"`
	SentAtUnixMs int64         `json:"sentAtUnixMs"`
}

type HubEvent struct {
	Type      string             `json:"type"` // "peers" | "clipboard"
	Peers     []PeerInfo         `json:"peers,omitempty"`
	Clipboard *IncomingClipboard `json:"clipboard,omitempty"`
}

type peerConn struct {
	info PeerInfo
	ch   chan HubEvent
}

// Hub maintains live online device presence across Windows/macOS/iOS/Android/Linux
// and routes clipboard frames strictly via zero-retention in-memory unicast.
type Hub struct {
	mu       sync.Mutex
	closed   bool
	osCounts map[string]int
	peers    map[string]*peerConn
}

func NewHub() *Hub {
	return &Hub{
		osCounts: make(map[string]int),
		peers:    make(map[string]*peerConn),
	}
}

func osDisplayName(deviceOS string) (string, bool) {
	switch deviceOS {
	case "windows":
		return "Windows", true
	case "macos":
		return "macOS", true
	case "ios":
		return "iOS", true
	case "android":
		return "Android", true
	case "linux":
		return "Linux", true
	default:
		return "", false
	}
}

// Register attaches an online peer stream to the Hub and notifies online peers of the updated roster.
func (h *Hub) Register(peerID string, deviceOS string) (PeerInfo, <-chan HubEvent, func(), error) {
	osTitle, ok := osDisplayName(deviceOS)
	if peerID == "" || !ok {
		return PeerInfo{}, nil, nil, ErrInvalidPeer
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return PeerInfo{}, nil, nil, ErrHubClosed
	}

	// If peer re-connects with the same peerID, replace cleanly.
	if prev, exists := h.peers[peerID]; exists {
		close(prev.ch)
		delete(h.peers, peerID)
	}

	h.osCounts[deviceOS]++
	label := fmt.Sprintf("%s · #%d", osTitle, h.osCounts[deviceOS])
	info := PeerInfo{
		PeerID:          peerID,
		DeviceOS:        deviceOS,
		Label:           label,
		ConnectedAtUnix: time.Now().UnixMilli(),
	}
	pc := &peerConn{
		info: info,
		ch:   make(chan HubEvent, 16),
	}
	h.peers[peerID] = pc
	h.broadcastRosterLocked()
	h.mu.Unlock()

	var once sync.Once
	unregister := func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if cur, ok := h.peers[peerID]; ok && cur == pc {
				delete(h.peers, peerID)
				close(pc.ch)
				if !h.closed {
					h.broadcastRosterLocked()
				}
			}
		})
	}
	return info, pc.ch, unregister, nil
}

// Peers returns a sorted snapshot of currently online peers.
func (h *Hub) Peers() []PeerInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snapshotPeersLocked()
}

// SendUnicast forwards a masked clipboard payload exclusively to targetPeerID.
// No clipboard data is stored or cached on the Host; other online peers receive nothing.
func (h *Hub) SendUnicast(fromPeerID string, targetPeerID string, payload MaskedPayload) error {
	if fromPeerID == "" || targetPeerID == "" {
		return ErrInvalidPeer
	}
	if fromPeerID == targetPeerID {
		return ErrSelfTarget
	}
	if payload.NonceHex == "" || payload.CipherB64 == "" || len(payload.CipherB64) > (MaxTextBytes*2) {
		return ErrInvalidMaskFrame
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return ErrHubClosed
	}
	sender, ok := h.peers[fromPeerID]
	if !ok {
		return ErrSenderOffline
	}
	target, ok := h.peers[targetPeerID]
	if !ok {
		return ErrTargetOffline
	}

	msg := HubEvent{
		Type: "clipboard",
		Clipboard: &IncomingClipboard{
			FromPeerID:   sender.info.PeerID,
			FromOS:       sender.info.DeviceOS,
			FromLabel:    sender.info.Label,
			TargetPeerID: target.info.PeerID,
			Payload:      payload,
			SentAtUnixMs: time.Now().UnixMilli(),
		},
	}

	select {
	case target.ch <- msg:
		return nil
	default:
		return ErrTargetBusy
	}
}

func (h *Hub) snapshotPeersLocked() []PeerInfo {
	list := make([]PeerInfo, 0, len(h.peers))
	for _, p := range h.peers {
		list = append(list, p.info)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].ConnectedAtUnix != list[j].ConnectedAtUnix {
			return list[i].ConnectedAtUnix < list[j].ConnectedAtUnix
		}
		return list[i].PeerID < list[j].PeerID
	})
	return list
}

func (h *Hub) broadcastRosterLocked() {
	roster := h.snapshotPeersLocked()
	ev := HubEvent{Type: "peers", Peers: roster}
	for _, p := range h.peers {
		select {
		case p.ch <- ev:
		default:
			// Drop stale roster snapshot if channel is full; next update supersedes it.
		}
	}
}

func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	for id, p := range h.peers {
		close(p.ch)
		delete(h.peers, id)
	}
}
