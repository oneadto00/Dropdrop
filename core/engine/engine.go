package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oneadto00/dropdrop/core/clipboard"
	"github.com/oneadto00/dropdrop/core/crypto"
	"github.com/oneadto00/dropdrop/core/discovery"
	"github.com/oneadto00/dropdrop/core/spool"
	"github.com/oneadto00/dropdrop/core/transport"
)

type DeviceOS string

const (
	OSWindows DeviceOS = "windows"
	OSMacOS   DeviceOS = "macos"
	OSIOS     DeviceOS = "ios"
	OSAndroid DeviceOS = "android"
	OSLinux   DeviceOS = "linux"
)

type Role string

const (
	RoleIdle   Role = "idle"
	RoleHost   Role = "host"
	RoleClient Role = "client"
)

var (
	ErrNotConnected = errors.New("engine is idle; start host or discover an active host first")
	ErrAlreadyActive = errors.New("engine is already running as host or client")
	ErrUnsupportedOS = errors.New("unsupported device OS identifier")
)

func ValidDeviceOS(osName DeviceOS) bool {
	switch osName {
	case OSWindows, OSMacOS, OSIOS, OSAndroid, OSLinux:
		return true
	default:
		return false
	}
}

type Config struct {
	DeviceOS            DeviceOS
	SpoolDir            string        // Temporary directory used when acting as Host
	SpoolTTL            time.Duration // Defaults to 2 minutes (spool.DefaultTTL)
	MaxDropBytes        int64
	MaxTotalBytes       int64
	DiscoveryPort       int           // Defaults to 53319
	DiscoveryListenAddr string        // Optional override for tests (e.g. "127.0.0.1:0")
	DiscoveryTargets    []string      // Optional explicit UDP discovery targets for tests
	BindIP              string        // Optional explicit IPv4 bind address
	AllowLoopback       bool          // Allow 127.0.0.1 fallback if no physical LAN interface is up
	DiscoverTimeout     time.Duration // Defaults to 800ms
}

type Status struct {
	Role        Role                  `json:"role"`
	DeviceID    string                `json:"deviceId"`
	DeviceOS    DeviceOS              `json:"deviceOS"`
	HostID      string                `json:"hostId,omitempty"`
	HostOS      string                `json:"hostOS,omitempty"`
	HostAddr    string                `json:"hostAddr,omitempty"`
	JoinURI     string                `json:"joinUri,omitempty"`
	Fingerprint string                `json:"fingerprint,omitempty"`
	Candidates  []discovery.Candidate `json:"candidates,omitempty"`
}

type SendTicket struct {
	Code            string `json:"code"`
	PickupURI       string `json:"pickupUri"`
	ExpiresAtUnixMs int64  `json:"expiresAtUnixMs"`
	FileCount       int    `json:"fileCount"`
	TotalBytes      int64  `json:"totalBytes"`
}

type SavedFile struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// ClipboardMessage represents a verified, unmasked clipboard payload delivered exclusively to this device.
type ClipboardMessage struct {
	FromPeerID   string `json:"fromPeerId"`
	FromOS       string `json:"fromOS"`
	FromLabel    string `json:"fromLabel"`
	Text         string `json:"text"`
	CharCount    int    `json:"charCount"`
	SentAtUnixMs int64  `json:"sentAtUnixMs"`
}

// Engine unifies LAN auto-discovery, dynamic Host startup, zero-knowledge E2EE file transfer,
// and live online-only targeted clipboard sharing across Apple, Android, Windows, and Linux shells.
type Engine struct {
	cfg      Config
	deviceID string

	mu          sync.RWMutex
	role        Role
	spool       *spool.Spool
	server      *transport.Server
	beacon      *discovery.Beacon
	client      *transport.Client
	hostID      string
	hostOS      string
	hostAddr    string
	fingerprint string
	candidates  []discovery.Candidate

	clipCancel   context.CancelFunc
	clipDone     chan struct{}
	clipPeers    []clipboard.PeerInfo
	onPeers      func([]clipboard.PeerInfo)
	onClipboard  func(ClipboardMessage)
}

func New(cfg Config) (*Engine, error) {
	if !ValidDeviceOS(cfg.DeviceOS) {
		return nil, ErrUnsupportedOS
	}
	if cfg.SpoolDir == "" {
		return nil, errors.New("spool directory required")
	}
	if cfg.SpoolTTL <= 0 {
		cfg.SpoolTTL = spool.DefaultTTL
	}
	if cfg.DiscoverTimeout <= 0 {
		cfg.DiscoverTimeout = 800 * time.Millisecond
	}
	var idBytes [8]byte
	if _, err := io.ReadFull(rand.Reader, idBytes[:]); err != nil {
		return nil, err
	}
	return &Engine{
		cfg:      cfg,
		deviceID: hex.EncodeToString(idBytes[:]),
		role:     RoleIdle,
	}, nil
}

// Boot probes the LAN for an already-running Dropdrop Host.
// If one is discovered and passes TLS 1.3 fingerprint verification, the engine automatically
// joins as RoleClient (skipping the "启动" button screen); otherwise it remains RoleIdle.
func (e *Engine) Boot(ctx context.Context) (Status, error) {
	dCtx, cancel := context.WithTimeout(ctx, e.cfg.DiscoverTimeout)
	defer cancel()

	hosts, err := discovery.Discover(dCtx, discovery.DiscoverOptions{
		Port:        e.cfg.DiscoveryPort,
		TargetAddrs: e.cfg.DiscoveryTargets,
		FirstOnly:   true,
	})
	if err != nil || len(hosts) == 0 {
		return e.Status(), nil
	}

	h := hosts[0]
	hostAddr := net.JoinHostPort(h.Addr, strconv.Itoa(h.Port))
	if err := e.ConnectHost(ctx, hostAddr, h.Fingerprint); err != nil {
		return e.Status(), nil
	}
	return e.Status(), nil
}

// ConnectHost connects this node as RoleClient to a known Host address and TLS fingerprint.
func (e *Engine) ConnectHost(ctx context.Context, hostAddr string, fingerprint string) error {
	cl, err := transport.NewClient(hostAddr, fingerprint)
	if err != nil {
		return err
	}
	pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	info, err := cl.Ping(pingCtx)
	if err != nil {
		cl.Close()
		return err
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.role != RoleIdle {
		cl.Close()
		return ErrAlreadyActive
	}
	e.role = RoleClient
	e.client = cl
	e.hostID = info.HostID
	e.hostOS = info.HostOS
	e.hostAddr = hostAddr
	e.fingerprint = info.Fingerprint
	return nil
}

// ConnectJoinURI joins an active Host via a scanned or pasted join URI (AP-isolation fallback).
func (e *Engine) ConnectJoinURI(ctx context.Context, joinURI string) (Status, error) {
	addr, fp, err := ParseHostJoinURI(joinURI)
	if err != nil {
		return e.Status(), err
	}
	if err := e.ConnectHost(ctx, addr, fp); err != nil {
		return e.Status(), err
	}
	return e.Status(), nil
}

// StartHost transitions an idle node into the LAN Host on a random free port ("启动" button action).
func (e *Engine) StartHost() (Status, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.role != RoleIdle {
		return e.statusLocked(), ErrAlreadyActive
	}

	bindIP := e.cfg.BindIP
	var cands []discovery.Candidate
	if bindIP == "" {
		var err error
		bindIP, cands, err = discovery.BestLANAddress(e.cfg.AllowLoopback)
		if err != nil {
			return e.statusLocked(), err
		}
	} else {
		cands, _ = discovery.SystemCandidates()
	}

	sp, err := spool.New(spool.Config{
		Dir:           e.cfg.SpoolDir,
		TTL:           e.cfg.SpoolTTL,
		MaxDropBytes:  e.cfg.MaxDropBytes,
		MaxTotalBytes: e.cfg.MaxTotalBytes,
	})
	if err != nil {
		return e.statusLocked(), err
	}

	srv, err := transport.StartServer(transport.ServerConfig{
		BindAddr: net.JoinHostPort(bindIP, "0"),
		HostID:   e.deviceID,
		HostOS:   string(e.cfg.DeviceOS),
		Spool:    sp,
	})
	if err != nil {
		_ = sp.Close()
		return e.statusLocked(), err
	}

	beaconListen := e.cfg.DiscoveryListenAddr
	if beaconListen == "" && e.cfg.DiscoveryPort > 0 {
		beaconListen = ":" + strconv.Itoa(e.cfg.DiscoveryPort)
	}
	bcn, err := discovery.StartBeacon(discovery.BeaconConfig{
		ListenAddr:  beaconListen,
		HostID:      e.deviceID,
		HostOS:      string(e.cfg.DeviceOS),
		ServiceAddr: bindIP,
		ServicePort: srv.Port(),
		Fingerprint: srv.Fingerprint(),
	})
	if err != nil {
		_ = srv.Close()
		_ = sp.Close()
		return e.statusLocked(), err
	}

	hostAddr := net.JoinHostPort(bindIP, strconv.Itoa(srv.Port()))
	cl, err := transport.NewClient(hostAddr, srv.Fingerprint())
	if err != nil {
		_ = bcn.Close()
		_ = srv.Close()
		_ = sp.Close()
		return e.statusLocked(), err
	}

	e.role = RoleHost
	e.spool = sp
	e.server = srv
	e.beacon = bcn
	e.client = cl
	e.hostID = e.deviceID
	e.hostOS = string(e.cfg.DeviceOS)
	e.hostAddr = hostAddr
	e.fingerprint = srv.Fingerprint()
	e.candidates = cands

	return e.statusLocked(), nil
}

// BeaconPort returns the active UDP discovery port when running as Host (useful for parallel tests).
func (e *Engine) BeaconPort() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.beacon != nil {
		return e.beacon.LocalPort()
	}
	return 0
}

// Stop shuts down Host services (or disconnects Client), scrubs all temporary ciphertexts,
// and resets the engine back to RoleIdle.
func (e *Engine) Stop() error {
	e.LeaveClipboard()

	e.mu.Lock()
	bcn := e.beacon
	srv := e.server
	sp := e.spool
	cl := e.client

	e.role = RoleIdle
	e.beacon = nil
	e.server = nil
	e.spool = nil
	e.client = nil
	e.hostID = ""
	e.hostOS = ""
	e.hostAddr = ""
	e.fingerprint = ""
	e.candidates = nil
	e.clipPeers = nil
	e.mu.Unlock()

	if cl != nil {
		cl.Close()
	}
	if bcn != nil {
		_ = bcn.Close()
	}
	if srv != nil {
		_ = srv.Close()
	}
	if sp != nil {
		return sp.Close()
	}
	return nil
}

// JoinClipboard opens this device's live presence & targeted unicast clipboard stream to the Host.
// Clipboard transfers require both sender and target peers to be online simultaneously.
func (e *Engine) JoinClipboard(
	ctx context.Context,
	onPeers func([]clipboard.PeerInfo),
	onIncoming func(ClipboardMessage),
) error {
	e.LeaveClipboard()

	e.mu.Lock()
	cl := e.client
	fp := e.fingerprint
	if cl == nil || fp == "" {
		e.mu.Unlock()
		return ErrNotConnected
	}
	streamCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	e.clipCancel = cancel
	e.clipDone = done
	e.onPeers = onPeers
	e.onClipboard = onIncoming
	e.mu.Unlock()

	ready := make(chan error, 1)
	readySent := false
	signalReady := func(err error) {
		if !readySent {
			readySent = true
			ready <- err
		}
	}

	go func() {
		defer close(done)
		err := cl.SubscribeClipboard(
			streamCtx,
			e.deviceID,
			string(e.cfg.DeviceOS),
			func() { signalReady(nil) },
			func(ev clipboard.HubEvent) {
				switch ev.Type {
				case "peers":
					e.mu.Lock()
					e.clipPeers = append([]clipboard.PeerInfo(nil), ev.Peers...)
					cb := e.onPeers
					e.mu.Unlock()
					if cb != nil {
						cb(append([]clipboard.PeerInfo(nil), ev.Peers...))
					}
				case "clipboard":
					if ev.Clipboard == nil {
						return
					}
					plain, uErr := clipboard.UnmaskText(fp, ev.Clipboard.FromPeerID, e.deviceID, &ev.Clipboard.Payload)
					if uErr != nil {
						return
					}
					e.mu.RLock()
					cb := e.onClipboard
					e.mu.RUnlock()
					if cb != nil {
						cb(ClipboardMessage{
							FromPeerID:   ev.Clipboard.FromPeerID,
							FromOS:       ev.Clipboard.FromOS,
							FromLabel:    ev.Clipboard.FromLabel,
							Text:         plain,
							CharCount:    ev.Clipboard.Payload.CharCount,
							SentAtUnixMs: ev.Clipboard.SentAtUnixMs,
						})
					}
				}
			},
		)
		signalReady(err)
	}()

	select {
	case err := <-ready:
		if err != nil {
			e.LeaveClipboard()
			return err
		}
		return nil
	case <-ctx.Done():
		e.LeaveClipboard()
		return ctx.Err()
	}
}

// LeaveClipboard cleanly closes this device's live clipboard stream so the Host drops it from online peers.
func (e *Engine) LeaveClipboard() {
	e.mu.Lock()
	cancel := e.clipCancel
	done := e.clipDone
	e.clipCancel = nil
	e.clipDone = nil
	e.clipPeers = nil
	e.onPeers = nil
	e.onClipboard = nil
	e.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// ClipboardPeers returns the latest snapshot of online peers in the clipboard channel.
func (e *Engine) ClipboardPeers() []clipboard.PeerInfo {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return append([]clipboard.PeerInfo(nil), e.clipPeers...)
}

// SendClipboardText masks text with a per-frame key bound to the route and sends it strictly
// to targetPeerID on the active Host (zero caching, zero broadcast).
func (e *Engine) SendClipboardText(ctx context.Context, targetPeerID string, text string) error {
	e.mu.RLock()
	cl := e.client
	fp := e.fingerprint
	e.mu.RUnlock()
	if cl == nil || fp == "" {
		return ErrNotConnected
	}
	if targetPeerID == "" {
		return clipboard.ErrInvalidPeer
	}
	if targetPeerID == e.deviceID {
		return clipboard.ErrSelfTarget
	}

	masked, err := clipboard.MaskText(fp, e.deviceID, targetPeerID, text)
	if err != nil {
		return err
	}
	return cl.SendClipboard(ctx, e.deviceID, targetPeerID, *masked)
}

func (e *Engine) Status() Status {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.statusLocked()
}

func (e *Engine) statusLocked() Status {
	st := Status{
		Role:        e.role,
		DeviceID:    e.deviceID,
		DeviceOS:    e.cfg.DeviceOS,
		HostID:      e.hostID,
		HostOS:      e.hostOS,
		HostAddr:    e.hostAddr,
		Fingerprint: e.fingerprint,
		Candidates:  e.candidates,
	}
	if e.hostAddr != "" && e.fingerprint != "" {
		st.JoinURI = FormatHostJoinURI(e.hostAddr, e.fingerprint)
	}
	return st
}

// SendFiles encrypts 1..64 local files end-to-end on this device and streams the anonymous
// ciphertext package to the active Host's 2-minute burn-on-read spool.
func (e *Engine) SendFiles(
	ctx context.Context,
	filePaths []string,
	onProgress func(sentBytes, totalBytes int64),
) (*SendTicket, error) {
	if len(filePaths) == 0 || len(filePaths) > crypto.MaxFilesPerBatch {
		return nil, crypto.ErrInvalidManifest
	}

	e.mu.RLock()
	cl := e.client
	hostAddr := e.hostAddr
	fp := e.fingerprint
	e.mu.RUnlock()
	if cl == nil || fp == "" {
		return nil, ErrNotConnected
	}

	entries := make([]crypto.FileEntry, len(filePaths))
	var totalBytes int64
	for i, p := range filePaths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, crypto.ErrInvalidManifest
		}
		safeName, err := crypto.SanitizeFileName(filepath.Base(p))
		if err != nil {
			return nil, err
		}
		entries[i] = crypto.FileEntry{Name: safeName, Size: info.Size()}
		totalBytes += info.Size()
	}
	manifest := crypto.Manifest{Files: entries}

	for attempt := 0; attempt < 8; attempt++ {
		code, err := crypto.GeneratePickupCode()
		if err != nil {
			return nil, err
		}
		dropID, codeKey, err := crypto.DeriveCodeKeys(code, fp)
		if err != nil {
			return nil, err
		}
		qrKey, err := crypto.GenerateRandomKey()
		if err != nil {
			crypto.Zero(codeKey[:])
			return nil, err
		}

		exp, err := uploadEncryptedFiles(ctx, cl, dropID, codeKey, qrKey, manifest, filePaths, totalBytes, onProgress)
		crypto.Zero(codeKey[:])
		if errors.Is(err, spool.ErrDropCollision) {
			crypto.Zero(qrKey[:])
			continue
		}
		if err != nil {
			crypto.Zero(qrKey[:])
			return nil, err
		}

		uri := FormatPickupURI(PickupToken{
			HostAddr:    hostAddr,
			Fingerprint: fp,
			DropID:      dropID,
			QRKey:       qrKey,
		})
		crypto.Zero(qrKey[:])

		return &SendTicket{
			Code:            code,
			PickupURI:       uri,
			ExpiresAtUnixMs: exp.UnixMilli(),
			FileCount:       len(filePaths),
			TotalBytes:      totalBytes,
		}, nil
	}
	return nil, spool.ErrDropCollision
}

type multiFileReader struct {
	paths   []string
	idx     int
	current *os.File
}

func (m *multiFileReader) Read(p []byte) (int, error) {
	for {
		if m.current == nil {
			if m.idx >= len(m.paths) {
				return 0, io.EOF
			}
			f, err := os.Open(m.paths[m.idx])
			if err != nil {
				return 0, err
			}
			m.current = f
			m.idx++
		}
		n, err := m.current.Read(p)
		if errors.Is(err, io.EOF) {
			_ = m.current.Close()
			m.current = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (m *multiFileReader) Close() error {
	if m.current != nil {
		err := m.current.Close()
		m.current = nil
		return err
	}
	return nil
}

func uploadEncryptedFiles(
	ctx context.Context,
	cl *transport.Client,
	dropID string,
	codeKey [crypto.KeySize]byte,
	qrKey [crypto.KeySize]byte,
	manifest crypto.Manifest,
	filePaths []string,
	totalBytes int64,
	onProgress func(sentBytes, totalBytes int64),
) (time.Time, error) {
	pr, pw := io.Pipe()
	mfr := &multiFileReader{paths: filePaths}

	go func() {
		defer func() { _ = mfr.Close() }()
		var progressCb func(int64)
		if onProgress != nil {
			progressCb = func(sent int64) { onProgress(sent, totalBytes) }
		}
		err := crypto.EncryptPackage(pw, dropID, codeKey, qrKey, manifest, mfr, progressCb)
		_ = pw.CloseWithError(err)
	}()

	exp, err := cl.UploadDrop(ctx, dropID, pr)
	_ = pr.Close()
	return exp, err
}

// ReceiveByCode claims and decrypts a one-time drop using the 6-digit pickup code
// into destDir, while the Host simultaneously destroys the ciphertext.
func (e *Engine) ReceiveByCode(
	ctx context.Context,
	code string,
	destDir string,
	onProgress func(receivedBytes int64),
) ([]SavedFile, error) {
	e.mu.RLock()
	cl := e.client
	fp := e.fingerprint
	e.mu.RUnlock()
	if cl == nil || fp == "" {
		return nil, ErrNotConnected
	}

	cleanedCode := strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	dropID, codeKey, err := crypto.DeriveCodeKeys(cleanedCode, fp)
	if err != nil {
		return nil, err
	}
	defer crypto.Zero(codeKey[:])

	return claimAndDecryptToDir(ctx, cl, dropID, crypto.SlotPickupCode, codeKey, destDir, onProgress)
}

// ReceiveByQR claims and decrypts a one-time drop using a scanned dropdrop://v2/pickup URI.
// If not yet connected (e.g., AP-isolated network), it connects directly using the pinned fingerprint in the QR.
func (e *Engine) ReceiveByQR(
	ctx context.Context,
	pickupURI string,
	destDir string,
	onProgress func(receivedBytes int64),
) ([]SavedFile, error) {
	tok, err := ParsePickupURI(pickupURI)
	if err != nil {
		return nil, err
	}
	defer crypto.Zero(tok.QRKey[:])

	e.mu.RLock()
	cl := e.client
	sameHost := cl != nil && e.hostAddr == tok.HostAddr && e.fingerprint == tok.Fingerprint
	e.mu.RUnlock()

	var tempClient *transport.Client
	if !sameHost {
		tempClient, err = transport.NewClient(tok.HostAddr, tok.Fingerprint)
		if err != nil {
			return nil, err
		}
		defer tempClient.Close()
		cl = tempClient
	}

	return claimAndDecryptToDir(ctx, cl, tok.DropID, crypto.SlotQRCode, tok.QRKey, destDir, onProgress)
}

type stagedSink struct {
	tempName    string
	desiredName string
	size        int64
}

func claimAndDecryptToDir(
	ctx context.Context,
	cl *transport.Client,
	dropID string,
	slot crypto.UnlockSlot,
	wrapKey [crypto.KeySize]byte,
	destDir string,
	onProgress func(receivedBytes int64),
) ([]SavedFile, error) {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(destDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()

	stream, err := cl.ClaimDrop(ctx, dropID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stream.Close() }()

	var staged []stagedSink
	cleanupStaged := func() {
		for _, st := range staged {
			_ = root.Remove(st.tempName)
		}
	}

	var batchTag [6]byte
	_, _ = rand.Read(batchTag[:])
	tagHex := hex.EncodeToString(batchTag[:])

	_, err = crypto.DecryptPackage(
		stream,
		dropID,
		slot,
		wrapKey,
		func(entry crypto.FileEntry, index int) (io.WriteCloser, error) {
			tmpName := fmt.Sprintf(".dropdrop-part-%s-%d", tagHex, index)
			f, err := root.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			if err != nil {
				return nil, err
			}
			staged = append(staged, stagedSink{
				tempName:    tmpName,
				desiredName: entry.Name,
				size:        entry.Size,
			})
			return f, nil
		},
		onProgress,
	)
	if err != nil {
		cleanupStaged()
		return nil, err
	}

	saved := make([]SavedFile, 0, len(staged))
	for _, st := range staged {
		finalName, err := commitUniqueFile(root, st.tempName, st.desiredName)
		if err != nil {
			cleanupStaged()
			return nil, err
		}
		saved = append(saved, SavedFile{
			Name: finalName,
			Path: filepath.Join(destDir, finalName),
			Size: st.size,
		})
	}
	return saved, nil
}

func commitUniqueFile(root *os.Root, tempName string, desired string) (string, error) {
	ext := filepath.Ext(desired)
	stem := strings.TrimSuffix(desired, ext)

	for n := 0; n < 1000; n++ {
		candidate := desired
		if n > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
		// Atomically check & link without overwriting existing user files.
		if _, err := root.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			if err := root.Rename(tempName, candidate); err != nil {
				return "", err
			}
			return candidate, nil
		}
	}
	return "", errors.New("unable to allocate unique destination filename")
}
