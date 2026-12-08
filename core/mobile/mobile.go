package mobile

import (
	"context"
	"encoding/json"
	"time"

	"github.com/oneadto00/dropdrop/core/bridge"
	"github.com/oneadto00/dropdrop/core/engine"
)

// ProgressListener uses gomobile-compatible scalar types for Swift/Kotlin transfer progress callbacks.
type ProgressListener interface {
	OnProgress(transferredBytes int64, totalBytes int64)
}

// EventListener delivers unified bridge JSON events (progress/status) to mobile WebViews.
type EventListener interface {
	OnEvent(eventJSON string)
}

// Node wraps engine.Engine and bridge.Router with gomobile-safe exported signatures
// for Apple (.xcframework) and Android (.aar).
type Node struct {
	eng    *engine.Engine
	router *bridge.Router
}

// NewNode initializes a platform node ("ios", "macos", "android", "windows", "linux") with a dedicated spool directory.
func NewNode(deviceOS string, spoolDir string) (*Node, error) {
	eng, err := engine.New(engine.Config{
		DeviceOS:      engine.DeviceOS(deviceOS),
		SpoolDir:      spoolDir,
		AllowLoopback: false,
	})
	if err != nil {
		return nil, err
	}
	return &Node{
		eng:    eng,
		router: bridge.NewRouter(eng),
	}, nil
}

// DispatchJSON executes a unified DropdropBridge JSON RPC request and returns the JSON response.
func (n *Node) DispatchJSON(reqJSON string, listener EventListener) string {
	var emit bridge.Emitter
	if listener != nil {
		emit = listener.OnEvent
	}
	return n.router.DispatchJSON(context.Background(), reqJSON, emit)
}

// BootJSON runs LAN auto-discovery and returns the resulting Status as JSON.
func (n *Node) BootJSON(timeoutMs int64) (string, error) {
	timeout := 900 * time.Millisecond
	if timeoutMs > 0 {
		timeout = time.Duration(timeoutMs) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout+3*time.Second)
	defer cancel()
	st, err := n.eng.Boot(ctx)
	if err != nil {
		return "", err
	}
	return marshalJSON(st)
}

// StartHostJSON starts the LAN Host service on a random free port ("启动" button) and returns Status JSON.
func (n *Node) StartHostJSON() (string, error) {
	st, err := n.eng.StartHost()
	if err != nil {
		return "", err
	}
	return marshalJSON(st)
}

// ConnectJoinURIJSON joins a Host via a scanned or entered dropdrop://v2/join URI.
func (n *Node) ConnectJoinURIJSON(joinURI string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := n.eng.ConnectJoinURI(ctx, joinURI)
	if err != nil {
		return "", err
	}
	return marshalJSON(st)
}

// StatusJSON returns the current node status JSON.
func (n *Node) StatusJSON() (string, error) {
	return marshalJSON(n.eng.Status())
}

// SendFilesJSON encrypts and uploads files (JSON string array of paths) and returns SendTicket JSON.
func (n *Node) SendFilesJSON(pathsJSON string, listener ProgressListener) (string, error) {
	var paths []string
	if err := json.Unmarshal([]byte(pathsJSON), &paths); err != nil {
		return "", err
	}
	var cb func(int64, int64)
	if listener != nil {
		cb = listener.OnProgress
	}
	ticket, err := n.eng.SendFiles(context.Background(), paths, cb)
	if err != nil {
		return "", err
	}
	return marshalJSON(ticket)
}

// ReceiveByCodeJSON claims and decrypts a one-time drop using a 6-digit pickup code into destDir.
func (n *Node) ReceiveByCodeJSON(code string, destDir string, listener ProgressListener) (string, error) {
	var cb func(int64)
	if listener != nil {
		cb = func(rcvd int64) { listener.OnProgress(rcvd, 0) }
	}
	saved, err := n.eng.ReceiveByCode(context.Background(), code, destDir, cb)
	if err != nil {
		return "", err
	}
	return marshalJSON(saved)
}

// ReceiveByQRJSON claims and decrypts a one-time drop using a scanned dropdrop://v2/pickup URI into destDir.
func (n *Node) ReceiveByQRJSON(pickupURI string, destDir string, listener ProgressListener) (string, error) {
	var cb func(int64)
	if listener != nil {
		cb = func(rcvd int64) { listener.OnProgress(rcvd, 0) }
	}
	saved, err := n.eng.ReceiveByQR(context.Background(), pickupURI, destDir, cb)
	if err != nil {
		return "", err
	}
	return marshalJSON(saved)
}

// Stop stops the Host/Client session and wipes all temporary ciphertexts.
func (n *Node) Stop() error {
	return n.eng.Stop()
}

func marshalJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
