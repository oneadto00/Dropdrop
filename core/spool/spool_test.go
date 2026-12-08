package spool

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testDropID1 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
const testDropID2 = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"

func assertDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s) failed: %v", dir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected 0 files remaining in spool dir %s, found %d", dir, len(entries))
	}
}

func TestDefaultTwoMinuteExpiryAndDiskWipe(t *testing.T) {
	if DefaultTTL != 2*time.Minute {
		t.Fatalf("DefaultTTL = %v, want 2m", DefaultTTL)
	}

	dir := t.TempDir()
	// Pre-populate stale file to verify startup wipe.
	if err := os.WriteFile(dir+"/stale.bin", []byte("leftover"), 0o600); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	now := time.Unix(1_700_000_000, 0)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	s, err := New(Config{Dir: dir, Now: clock})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	assertDirEmpty(t, dir)

	payload := []byte("encrypted-anonymous-blob-content")
	exp, err := s.Put(context.Background(), testDropID1, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("Put failed: %v", err)
	}
	if !exp.Equal(clock().Add(2 * time.Minute)) {
		t.Fatalf("expiresAt = %v, want +2m", exp)
	}

	// Still valid at 1m59s
	advance(119 * time.Second)
	s.Sweep()
	if s.ActiveCount() != 1 {
		t.Fatalf("ActiveCount at 1m59s = %d, want 1", s.ActiveCount())
	}

	// Auto-burned at 2m00s
	advance(1 * time.Second)
	s.Sweep()
	if s.ActiveCount() != 0 || s.StoredBytes() != 0 {
		t.Fatalf("expected active=0 bytes=0 at 2m, got active=%d bytes=%d", s.ActiveCount(), s.StoredBytes())
	}
	assertDirEmpty(t, dir)

	var out bytes.Buffer
	if err := s.ClaimAndStream(context.Background(), "192.168.1.20", testDropID1, &out); !errors.Is(err, ErrDropUnavailable) {
		t.Fatalf("expected ErrDropUnavailable after 2m expiry, got %v", err)
	}
}

func TestAtomicSingleClaimRaceAndImmediateBurn(t *testing.T) {
	dir := t.TempDir()
	s, err := New(Config{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	want := []byte(strings.Repeat("ciphertext-chunk-", 4096))
	if _, err := s.Put(context.Background(), testDropID1, bytes.NewReader(want)); err != nil {
		t.Fatal(err)
	}

	const contenders = 16
	var wins atomic.Int32
	var misses atomic.Int32
	var wg sync.WaitGroup
	wg.Add(contenders)

	for i := 0; i < contenders; i++ {
		go func(idx int) {
			defer wg.Done()
			var buf bytes.Buffer
			clientIP := "10.0.0." + string(rune('1'+idx))
			err := s.ClaimAndStream(context.Background(), clientIP, testDropID1, &buf)
			if err == nil {
				if !bytes.Equal(buf.Bytes(), want) {
					t.Errorf("winner received %d bytes, want %d", buf.Len(), len(want))
				}
				wins.Add(1)
			} else if errors.Is(err, ErrDropUnavailable) {
				misses.Add(1)
			} else {
				t.Errorf("unexpected error: %v", err)
			}
		}(i)
	}
	wg.Wait()

	if wins.Load() != 1 || misses.Load() != contenders-1 {
		t.Fatalf("expected exactly 1 winner and %d misses, got wins=%d misses=%d", contenders-1, wins.Load(), misses.Load())
	}
	if s.StoredBytes() != 0 {
		t.Fatalf("StoredBytes = %d, want 0", s.StoredBytes())
	}
	assertDirEmpty(t, dir)
}

type failingWriter struct {
	limit   int
	written int
}

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.written+len(p) > w.limit {
		return 0, io.ErrClosedPipe
	}
	w.written += len(p)
	return len(p), nil
}

func TestInterruptedClaimStillBurnsCiphertext(t *testing.T) {
	dir := t.TempDir()
	s, err := New(Config{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	blob := make([]byte, 256*1024)
	if _, err := s.Put(context.Background(), testDropID2, bytes.NewReader(blob)); err != nil {
		t.Fatal(err)
	}

	fw := &failingWriter{limit: 32 * 1024}
	if err := s.ClaimAndStream(context.Background(), "192.168.1.9", testDropID2, fw); err == nil {
		t.Fatal("expected stream write error, got nil")
	}

	assertDirEmpty(t, dir)
	if s.ActiveCount() != 0 {
		t.Fatalf("expected 0 active drops after aborted claim, got %d", s.ActiveCount())
	}
}

func TestThreeStrikeBruteForceProtection(t *testing.T) {
	dir := t.TempDir()
	s, err := New(Config{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	attacker := "192.168.1.99"
	for i := 0; i < MaxClientStrikes; i++ {
		if err := s.ClaimAndStream(context.Background(), attacker, testDropID1, io.Discard); !errors.Is(err, ErrDropUnavailable) {
			t.Fatalf("attempt %d: expected ErrDropUnavailable, got %v", i+1, err)
		}
	}
	if err := s.ClaimAndStream(context.Background(), attacker, testDropID1, io.Discard); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("4th attempt: expected ErrRateLimited, got %v", err)
	}
}
