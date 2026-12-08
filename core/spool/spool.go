package spool

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"sync"
	"time"
)

const (
	DefaultTTL           = 2 * time.Minute
	DefaultMaxDropBytes  = int64(20) << 30 // 20 GiB
	DefaultMaxTotalBytes = int64(50) << 30 // 50 GiB
	MaxClientStrikes     = 3
	StrikeWindow         = 2 * time.Minute
	scrubHeaderBytes     = 4096
	copyBufSize          = 64 * 1024
)

var (
	ErrDropUnavailable = errors.New("drop unavailable or already destroyed")
	ErrDropCollision   = errors.New("drop id already exists")
	ErrSpoolFull       = errors.New("spool capacity exceeded")
	ErrSpoolClosed     = errors.New("spool is closed")
	ErrRateLimited     = errors.New("too many failed claim attempts")
	ErrInvalidDropID   = errors.New("invalid drop id")
)

type Config struct {
	Dir           string
	TTL           time.Duration
	MaxDropBytes  int64
	MaxTotalBytes int64
	Now           func() time.Time
}

type dropState uint8

const (
	stateUploading dropState = iota + 1
	stateWaiting
)

type dropEntry struct {
	fileName  string
	size      int64
	state     dropState
	expiresAt time.Time
	cancel    context.CancelFunc
}

type strikeRecord struct {
	count int
	until time.Time
}

// Spool manages anonymous encrypted drop files inside an os.Root sandboxed directory.
// Every drop expires automatically after TTL (default 2 minutes) and is scrubbed + deleted
// immediately upon a single claim (whether streaming completes or disconnects).
type Spool struct {
	dir           string
	root          *os.Root
	ttl           time.Duration
	maxDropBytes  int64
	maxTotalBytes int64
	now           func() time.Time

	mu            sync.Mutex
	closed        bool
	storedBytes   int64
	uploadingJobs int
	drops         map[string]*dropEntry
	strikes       map[string]*strikeRecord
	activeCancels map[uint64]context.CancelFunc
	nextTaskID    uint64

	wg       sync.WaitGroup
	stopTick chan struct{}
}

func New(cfg Config) (*Spool, error) {
	if cfg.Dir == "" {
		return nil, errors.New("spool directory required")
	}
	if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
		return nil, err
	}
	// Scrub any leftover artifacts from previous interrupted runs.
	if err := wipeDirectoryEntries(cfg.Dir); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(cfg.Dir)
	if err != nil {
		return nil, err
	}

	ttl := cfg.TTL
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	maxDrop := cfg.MaxDropBytes
	if maxDrop <= 0 {
		maxDrop = DefaultMaxDropBytes
	}
	maxTotal := cfg.MaxTotalBytes
	if maxTotal <= 0 {
		maxTotal = DefaultMaxTotalBytes
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	s := &Spool{
		dir:           cfg.Dir,
		root:          root,
		ttl:           ttl,
		maxDropBytes:  maxDrop,
		maxTotalBytes: maxTotal,
		now:           nowFn,
		drops:         make(map[string]*dropEntry),
		strikes:       make(map[string]*strikeRecord),
		activeCancels: make(map[uint64]context.CancelFunc),
		stopTick:      make(chan struct{}),
	}

	s.wg.Add(1)
	go s.sweepLoop()
	return s, nil
}

func (s *Spool) TTL() time.Duration {
	return s.ttl
}

func (s *Spool) sweepLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopTick:
			return
		case <-ticker.C:
			s.Sweep()
		}
	}
}

// Sweep removes all expired drops and expired client strike records.
func (s *Spool) Sweep() {
	now := s.now()
	var toScrub []string

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	for id, entry := range s.drops {
		if entry.state == stateWaiting && !now.Before(entry.expiresAt) {
			delete(s.drops, id)
			s.storedBytes -= entry.size
			toScrub = append(toScrub, entry.fileName)
		}
	}
	for clientKey, rec := range s.strikes {
		if !now.Before(rec.until) {
			delete(s.strikes, clientKey)
		}
	}
	s.mu.Unlock()

	for _, name := range toScrub {
		s.scrubAndRemove(name)
	}
}

func validDropID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func randomObjectName() (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
		return "", err
	}
	return "obj-" + hex.EncodeToString(b[:]) + ".bin", nil
}

// Put streams anonymous ciphertext from src into an isolated temporary file inside os.Root
// and publishes it for a single pickup within TTL (default 2 minutes).
func (s *Spool) Put(ctx context.Context, dropID string, src io.Reader) (time.Time, error) {
	if !validDropID(dropID) {
		return time.Time{}, ErrInvalidDropID
	}
	objName, err := randomObjectName()
	if err != nil {
		return time.Time{}, err
	}

	taskCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return time.Time{}, ErrSpoolClosed
	}
	if _, exists := s.drops[dropID]; exists {
		s.mu.Unlock()
		return time.Time{}, ErrDropCollision
	}
	if s.storedBytes >= s.maxTotalBytes || len(s.drops) >= 1024 {
		s.mu.Unlock()
		return time.Time{}, ErrSpoolFull
	}
	entry := &dropEntry{
		fileName: objName,
		state:    stateUploading,
		cancel:   cancel,
	}
	s.drops[dropID] = entry
	s.nextTaskID++
	taskID := s.nextTaskID
	s.activeCancels[taskID] = cancel
	s.wg.Add(1)
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.activeCancels, taskID)
		s.mu.Unlock()
		s.wg.Done()
	}()

	f, err := s.root.OpenFile(objName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		s.abortUpload(dropID, "")
		return time.Time{}, err
	}

	buf := make([]byte, copyBufSize)
	var written int64
	copyErr := func() error {
		defer func() { _ = f.Close() }()
		for {
			if err := taskCtx.Err(); err != nil {
				return err
			}
			n, rErr := src.Read(buf)
			if n > 0 {
				written += int64(n)
				if written > s.maxDropBytes {
					return ErrSpoolFull
				}
				s.mu.Lock()
				overBudget := s.storedBytes+written > s.maxTotalBytes
				closed := s.closed
				s.mu.Unlock()
				if closed {
					return ErrSpoolClosed
				}
				if overBudget {
					return ErrSpoolFull
				}
				if _, wErr := f.Write(buf[:n]); wErr != nil {
					return wErr
				}
			}
			if errors.Is(rErr, io.EOF) {
				if written == 0 {
					return ErrDropUnavailable
				}
				return nil
			}
			if rErr != nil {
				return rErr
			}
		}
	}()

	if copyErr != nil {
		s.abortUpload(dropID, objName)
		return time.Time{}, copyErr
	}

	s.mu.Lock()
	if s.closed {
		delete(s.drops, dropID)
		s.mu.Unlock()
		s.scrubAndRemove(objName)
		return time.Time{}, ErrSpoolClosed
	}
	expiresAt := s.now().Add(s.ttl)
	entry.size = written
	entry.state = stateWaiting
	entry.expiresAt = expiresAt
	entry.cancel = nil
	s.storedBytes += written
	s.mu.Unlock()

	return expiresAt, nil
}

func (s *Spool) abortUpload(dropID string, objName string) {
	s.mu.Lock()
	delete(s.drops, dropID)
	s.mu.Unlock()
	if objName != "" {
		s.scrubAndRemove(objName)
	}
}

// ClaimAndStream atomically claims a waiting drop for one-time retrieval, streams the ciphertext
// to dst, and unconditionally scrubs + deletes the underlying ciphertext file upon exit.
func (s *Spool) ClaimAndStream(ctx context.Context, clientKey string, dropID string, dst io.Writer) error {
	now := s.now()
	taskCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrSpoolClosed
	}
	if clientKey != "" {
		if rec, ok := s.strikes[clientKey]; ok {
			if now.Before(rec.until) && rec.count >= MaxClientStrikes {
				s.mu.Unlock()
				return ErrRateLimited
			}
			if !now.Before(rec.until) {
				delete(s.strikes, clientKey)
			}
		}
	}

	if !validDropID(dropID) {
		s.recordStrikeLocked(clientKey, now)
		s.mu.Unlock()
		return ErrDropUnavailable
	}

	entry, ok := s.drops[dropID]
	if !ok || entry.state != stateWaiting {
		s.recordStrikeLocked(clientKey, now)
		s.mu.Unlock()
		return ErrDropUnavailable
	}

	// Atomic burn reservation: remove from map immediately so no second caller can ever claim it.
	delete(s.drops, dropID)
	s.storedBytes -= entry.size

	if !now.Before(entry.expiresAt) {
		s.recordStrikeLocked(clientKey, now)
		s.mu.Unlock()
		s.scrubAndRemove(entry.fileName)
		return ErrDropUnavailable
	}

	s.nextTaskID++
	taskID := s.nextTaskID
	s.activeCancels[taskID] = cancel
	s.wg.Add(1)
	s.mu.Unlock()

	defer func() {
		// Cryptographic header wipe + file unlink unconditionally on completion or abort.
		s.scrubAndRemove(entry.fileName)
		s.mu.Lock()
		delete(s.activeCancels, taskID)
		s.mu.Unlock()
		s.wg.Done()
	}()

	f, err := s.root.Open(entry.fileName)
	if err != nil {
		return ErrDropUnavailable
	}
	defer func() { _ = f.Close() }()

	buf := make([]byte, copyBufSize)
	for {
		if err := taskCtx.Err(); err != nil {
			return err
		}
		n, rErr := f.Read(buf)
		if n > 0 {
			if _, wErr := dst.Write(buf[:n]); wErr != nil {
				return wErr
			}
		}
		if errors.Is(rErr, io.EOF) {
			return nil
		}
		if rErr != nil {
			return rErr
		}
	}
}

func (s *Spool) recordStrikeLocked(clientKey string, now time.Time) {
	if clientKey == "" {
		return
	}
	rec, ok := s.strikes[clientKey]
	if !ok || !now.Before(rec.until) {
		rec = &strikeRecord{until: now.Add(StrikeWindow)}
		s.strikes[clientKey] = rec
	}
	rec.count++
	rec.until = now.Add(StrikeWindow)
}

// ActiveCount returns the number of currently waiting drops in memory.
func (s *Spool) ActiveCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, e := range s.drops {
		if e.state == stateWaiting {
			count++
		}
	}
	return count
}

// StoredBytes returns the total ciphertext bytes currently awaiting pickup.
func (s *Spool) StoredBytes() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.storedBytes
}

// scrubAndRemove overwrites the dual-slot wrapped master key preamble with zeros,
// truncates the file, and removes it from the os.Root sandbox.
func (s *Spool) scrubAndRemove(fileName string) {
	if f, err := s.root.OpenFile(fileName, os.O_WRONLY, 0); err == nil {
		var zeros [scrubHeaderBytes]byte
		_, _ = f.WriteAt(zeros[:], 0)
		_ = f.Truncate(0)
		_ = f.Close()
	}
	_ = s.root.Remove(fileName)
}

// Close aborts all in-flight streams, stops background sweeping, and wipes every file in the spool directory.
func (s *Spool) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.stopTick)
	for _, cancel := range s.activeCancels {
		cancel()
	}
	var pendingFiles []string
	for id, entry := range s.drops {
		pendingFiles = append(pendingFiles, entry.fileName)
		delete(s.drops, id)
	}
	s.storedBytes = 0
	clear(s.strikes)
	s.mu.Unlock()

	s.wg.Wait()

	for _, name := range pendingFiles {
		s.scrubAndRemove(name)
	}
	_ = s.root.Close()
	return wipeDirectoryEntries(s.dir)
}

func wipeDirectoryEntries(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var zeros [scrubHeaderBytes]byte
	for _, e := range entries {
		p := dir + string(os.PathSeparator) + e.Name()
		if !e.IsDir() {
			if f, err := os.OpenFile(p, os.O_WRONLY, 0); err == nil {
				_, _ = f.WriteAt(zeros[:], 0)
				_ = f.Truncate(0)
				_ = f.Close()
			}
		}
		_ = os.RemoveAll(p)
	}
	return nil
}
