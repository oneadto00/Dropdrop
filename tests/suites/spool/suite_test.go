package spool_suite

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oneadto00/dropdrop/core/spool"
)

func assertZeroFilesOnDisk(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected 0 leftover files in %s, found %d", dir, len(entries))
	}
}

func TestSuiteSpoolTwoMinuteTTLAndZeroTombstone(t *testing.T) {
	if spool.DefaultTTL != 2*time.Minute {
		t.Fatalf("expected DefaultTTL=2m, got %v", spool.DefaultTTL)
	}
	dir := t.TempDir()
	var mu sync.Mutex
	now := time.Unix(1_750_000_000, 0)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	sp, err := spool.New(spool.Config{Dir: dir, Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sp.Close() }()

	id := strings.Repeat("aa", 32)
	if _, err := sp.Put(context.Background(), id, bytes.NewReader([]byte("cipher-blob"))); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	now = now.Add(2 * time.Minute)
	mu.Unlock()
	sp.Sweep()

	assertZeroFilesOnDisk(t, dir)

	// Missing drop and expired drop must both produce identical opaque ErrDropUnavailable.
	errExpired := sp.ClaimAndStream(context.Background(), "10.0.0.1", id, io.Discard)
	errNeverExisted := sp.ClaimAndStream(context.Background(), "10.0.0.2", strings.Repeat("bb", 32), io.Discard)
	if !errors.Is(errExpired, spool.ErrDropUnavailable) || !errors.Is(errNeverExisted, spool.ErrDropUnavailable) {
		t.Fatalf("expected identical opaque ErrDropUnavailable: expired=%v never=%v", errExpired, errNeverExisted)
	}
}

func TestSuiteSpool32WayRaceAndHostCloseScrub(t *testing.T) {
	dir := t.TempDir()
	sp, err := spool.New(spool.Config{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}

	id1 := strings.Repeat("11", 32)
	id2 := strings.Repeat("22", 32)
	blob := bytes.Repeat([]byte("encrypted"), 16384)
	if _, err := sp.Put(context.Background(), id1, bytes.NewReader(blob)); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Put(context.Background(), id2, bytes.NewReader(blob)); err != nil {
		t.Fatal(err)
	}

	const workers = 32
	var wins atomic.Int32
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			var buf bytes.Buffer
			if err := sp.ClaimAndStream(context.Background(), "192.168.1."+strconv.Itoa(10+idx), id1, &buf); err == nil {
				if bytes.Equal(buf.Bytes(), blob) {
					wins.Add(1)
				}
			}
		}(i)
	}
	wg.Wait()

	if wins.Load() != 1 {
		t.Fatalf("expected strictly 1 winner among %d racers, got %d", workers, wins.Load())
	}

	// id2 is still awaiting pickup; closing spool must scrub and remove it cleanly.
	if err := sp.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	assertZeroFilesOnDisk(t, dir)
}
