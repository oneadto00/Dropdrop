package crypto

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"strings"
	"testing"
)

const sampleFingerprint = "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"
const otherFingerprint = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"

type memFileSink struct {
	bytes.Buffer
}

func (m *memFileSink) Close() error { return nil }

func TestDualSlotMultiFileRoundTripAndBoundaries(t *testing.T) {
	code, err := GeneratePickupCode()
	if err != nil || len(code) != 6 {
		t.Fatalf("GeneratePickupCode failed: code=%q err=%v", code, err)
	}
	dropID, codeKey, err := DeriveCodeKeys(code, sampleFingerprint)
	if err != nil {
		t.Fatalf("DeriveCodeKeys failed: %v", err)
	}
	qrKey, err := GenerateRandomKey()
	if err != nil {
		t.Fatalf("GenerateRandomKey failed: %v", err)
	}

	// Cover 0-byte, exact 64KiB boundary, 64KiB+1 boundary, and multi-chunk payload + path traversal name.
	f0 := []byte{}
	f1 := make([]byte, ChunkPlainSize)
	f2 := make([]byte, ChunkPlainSize+1)
	f3 := make([]byte, ChunkPlainSize*2+321)
	for _, b := range [][]byte{f1, f2, f3} {
		if _, err := io.ReadFull(rand.Reader, b); err != nil {
			t.Fatal(err)
		}
	}

	manifest := Manifest{
		Files: []FileEntry{
			{Name: "empty.txt", Size: 0},
			{Name: "../../exact64k.bin", Size: int64(len(f1))},
			{Name: "..\\plus1.bin", Size: int64(len(f2))},
			{Name: "large.dat", Size: int64(len(f3))},
		},
	}

	payload := bytes.Join([][]byte{f0, f1, f2, f3}, nil)
	var encrypted bytes.Buffer
	var lastEncProgress int64
	if err := EncryptPackage(&encrypted, dropID, codeKey, qrKey, manifest, bytes.NewReader(payload), func(n int64) {
		lastEncProgress = n
	}); err != nil {
		t.Fatalf("EncryptPackage failed: %v", err)
	}
	if lastEncProgress != int64(len(payload)) {
		t.Fatalf("expected encrypted progress %d, got %d", len(payload), lastEncProgress)
	}

	// Ensure ciphertext does not leak plaintext filenames.
	if bytes.Contains(encrypted.Bytes(), []byte("exact64k.bin")) || bytes.Contains(encrypted.Bytes(), []byte("large.dat")) {
		t.Fatal("ciphertext leaked plaintext filename")
	}

	// Test unlocking via BOTH Slot 1 (6-digit code) and Slot 2 (QR 256-bit key).
	for _, tc := range []struct {
		name string
		slot UnlockSlot
		key  [KeySize]byte
	}{
		{name: "Slot1_PickupCode", slot: SlotPickupCode, key: codeKey},
		{name: "Slot2_QRCode", slot: SlotQRCode, key: qrKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sinks []*memFileSink
			var gotNames []string
			var lastDecProgress int64

			gotManifest, err := DecryptPackage(
				bytes.NewReader(encrypted.Bytes()),
				dropID,
				tc.slot,
				tc.key,
				func(entry FileEntry, _ int) (io.WriteCloser, error) {
					s := &memFileSink{}
					sinks = append(sinks, s)
					gotNames = append(gotNames, entry.Name)
					return s, nil
				},
				func(n int64) { lastDecProgress = n },
			)
			if err != nil {
				t.Fatalf("DecryptPackage(%s) failed: %v", tc.name, err)
			}
			if len(gotManifest.Files) != 4 {
				t.Fatalf("unexpected file count: %d", len(gotManifest.Files))
			}
			wantNames := []string{"empty.txt", "exact64k.bin", "plus1.bin", "large.dat"}
			for i, want := range wantNames {
				if gotNames[i] != want {
					t.Fatalf("file[%d] sanitized name = %q, want %q", i, gotNames[i], want)
				}
			}
			wantBodies := [][]byte{f0, f1, f2, f3}
			for i, wantBody := range wantBodies {
				if !bytes.Equal(sinks[i].Bytes(), wantBody) {
					t.Fatalf("file[%d] content mismatch (got %d bytes, want %d)", i, sinks[i].Len(), len(wantBody))
				}
			}
			if lastDecProgress != int64(len(payload)) {
				t.Fatalf("decrypt progress = %d, want %d", lastDecProgress, len(payload))
			}
		})
	}
}

func TestTamperTruncationAndWrongKeyRejection(t *testing.T) {
	dropID, codeKey, err := DeriveCodeKeys("123456", sampleFingerprint)
	if err != nil {
		t.Fatal(err)
	}
	qrKey, err := GenerateRandomKey()
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(strings.Repeat("secret-payload-block-", 5000))
	manifest := Manifest{Files: []FileEntry{{Name: "secret.txt", Size: int64(len(body))}}}

	var cipherBuf bytes.Buffer
	if err := EncryptPackage(&cipherBuf, dropID, codeKey, qrKey, manifest, bytes.NewReader(body), nil); err != nil {
		t.Fatal(err)
	}
	raw := cipherBuf.Bytes()

	discardSink := func(FileEntry, int) (io.WriteCloser, error) { return &memFileSink{}, nil }

	// 1. Wrong 6-digit code
	_, wrongCodeKey, _ := DeriveCodeKeys("654321", sampleFingerprint)
	if _, err := DecryptPackage(bytes.NewReader(raw), dropID, SlotPickupCode, wrongCodeKey, discardSink, nil); !errors.Is(err, ErrDecryptionFailed) {
		t.Fatalf("expected ErrDecryptionFailed for wrong code, got %v", err)
	}

	// 2. Wrong host fingerprint
	_, wrongFPKey, _ := DeriveCodeKeys("123456", otherFingerprint)
	if _, err := DecryptPackage(bytes.NewReader(raw), dropID, SlotPickupCode, wrongFPKey, discardSink, nil); !errors.Is(err, ErrDecryptionFailed) {
		t.Fatalf("expected ErrDecryptionFailed for wrong fingerprint, got %v", err)
	}

	// 3. Bit flip inside ciphertext body
	tampered := bytes.Clone(raw)
	tampered[len(tampered)-10] ^= 0xff
	if _, err := DecryptPackage(bytes.NewReader(tampered), dropID, SlotQRCode, qrKey, discardSink, nil); !errors.Is(err, ErrDecryptionFailed) {
		t.Fatalf("expected ErrDecryptionFailed for tampered chunk, got %v", err)
	}

	// 4. Truncated stream (cut off final chunk)
	truncated := raw[:len(raw)-50]
	if _, err := DecryptPackage(bytes.NewReader(truncated), dropID, SlotQRCode, qrKey, discardSink, nil); !errors.Is(err, ErrTruncatedStream) {
		t.Fatalf("expected ErrTruncatedStream for truncated stream, got %v", err)
	}

	// 5. Trailing unauthenticated bytes appended
	trailing := append(bytes.Clone(raw), 0x00, 0x00, 0x00, 0x00, 0x10)
	if _, err := DecryptPackage(bytes.NewReader(trailing), dropID, SlotQRCode, qrKey, discardSink, nil); err == nil {
		t.Fatal("expected error for trailing unauthenticated bytes, got nil")
	}
}
