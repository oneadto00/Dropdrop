package crypto_suite

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/oneadto00/dropdrop/core/crypto"
)

type discardCloser struct{ bytes.Buffer }

func (d *discardCloser) Close() error { return nil }

func TestSuiteCryptoDomainSeparationAcrossHosts(t *testing.T) {
	fpA := strings.Repeat("1a", 32)
	fpB := strings.Repeat("2b", 32)

	idA, keyA, err := crypto.DeriveCodeKeys("482910", fpA)
	if err != nil {
		t.Fatal(err)
	}
	idB, keyB, err := crypto.DeriveCodeKeys("482910", fpB)
	if err != nil {
		t.Fatal(err)
	}
	if idA == idB {
		t.Fatal("same 6-digit code across different host fingerprints must not share DropID")
	}
	if bytes.Equal(keyA[:], keyB[:]) {
		t.Fatal("same 6-digit code across different host fingerprints must not share wrap key")
	}
}

func TestSuiteCryptoChunkBoundariesAndZeroLeak(t *testing.T) {
	fp := strings.Repeat("c3", 32)
	dropID, codeKey, err := crypto.DeriveCodeKeys("000042", fp)
	if err != nil {
		t.Fatal(err)
	}
	qrKey, err := crypto.GenerateRandomKey()
	if err != nil {
		t.Fatal(err)
	}

	sizes := []int{0, 1, crypto.ChunkPlainSize - 1, crypto.ChunkPlainSize, crypto.ChunkPlainSize + 1, 256*1024 + 17}
	for _, sz := range sizes {
		t.Run(fmt.Sprintf("size_%d", sz), func(t *testing.T) {
			plain := make([]byte, sz)
			if sz > 0 {
				if _, err := io.ReadFull(rand.Reader, plain); err != nil {
					t.Fatal(err)
				}
			}
			secretName := "confidential-ledger-2026.pdf"
			var enc bytes.Buffer
			err := crypto.EncryptPackage(
				&enc,
				dropID,
				codeKey,
				qrKey,
				crypto.Manifest{Files: []crypto.FileEntry{{Name: secretName, Size: int64(sz)}}},
				bytes.NewReader(plain),
				nil,
			)
			if err != nil {
				t.Fatalf("EncryptPackage(size=%d) failed: %v", sz, err)
			}
			if bytes.Contains(enc.Bytes(), []byte(secretName)) {
				t.Fatalf("ciphertext leaked filename for size=%d", sz)
			}

			var out discardCloser
			_, err = crypto.DecryptPackage(
				bytes.NewReader(enc.Bytes()),
				dropID,
				crypto.SlotPickupCode,
				codeKey,
				func(crypto.FileEntry, int) (io.WriteCloser, error) { return &out, nil },
				nil,
			)
			if err != nil {
				t.Fatalf("DecryptPackage(size=%d) failed: %v", sz, err)
			}
			if !bytes.Equal(out.Bytes(), plain) {
				t.Fatalf("plaintext mismatch for size=%d", sz)
			}
		})
	}
}

func TestSuiteCryptoAdversarialTamperMatrix(t *testing.T) {
	fp := strings.Repeat("d4", 32)
	dropID, codeKey, err := crypto.DeriveCodeKeys("778899", fp)
	if err != nil {
		t.Fatal(err)
	}
	qrKey, err := crypto.GenerateRandomKey()
	if err != nil {
		t.Fatal(err)
	}

	plain := make([]byte, crypto.ChunkPlainSize*2+1024)
	if _, err := io.ReadFull(rand.Reader, plain); err != nil {
		t.Fatal(err)
	}
	var enc bytes.Buffer
	if err := crypto.EncryptPackage(
		&enc,
		dropID,
		codeKey,
		qrKey,
		crypto.Manifest{Files: []crypto.FileEntry{{Name: "matrix.bin", Size: int64(len(plain))}}},
		bytes.NewReader(plain),
		nil,
	); err != nil {
		t.Fatal(err)
	}
	valid := enc.Bytes()

	cases := []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{"corrupt_magic", func(b []byte) []byte { b[0] ^= 0x01; return b }},
		{"corrupt_slot1", func(b []byte) []byte { b[16] ^= 0x80; return b }},
		{"corrupt_manifest", func(b []byte) []byte { b[184] ^= 0x40; return b }},
		{"corrupt_first_chunk", func(b []byte) []byte { b[len(b)/2] ^= 0x20; return b }},
		{"corrupt_final_tag", func(b []byte) []byte { b[len(b)-1] ^= 0x01; return b }},
		{"truncate_final_chunk", func(b []byte) []byte { return b[:len(b)-128] }},
		{"append_garbage", func(b []byte) []byte { return append(b, 0x01, 0x00, 0x00, 0x00, 0x10) }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mutated := tc.mutate(bytes.Clone(valid))
			_, err := crypto.DecryptPackage(
				bytes.NewReader(mutated),
				dropID,
				crypto.SlotPickupCode,
				codeKey,
				func(crypto.FileEntry, int) (io.WriteCloser, error) { return &discardCloser{}, nil },
				nil,
			)
			if err == nil {
				t.Fatalf("attack %s unexpectedly succeeded", tc.name)
			}
			if !errors.Is(err, crypto.ErrCorruptCiphertext) &&
				!errors.Is(err, crypto.ErrDecryptionFailed) &&
				!errors.Is(err, crypto.ErrTruncatedStream) {
				t.Fatalf("attack %s returned unexpected error class: %v", tc.name, err)
			}
		})
	}
}
