package crypto

import (
	"bytes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/hkdf"
)

const (
	MagicHeader       = "DDV2E2EE"
	ChunkPlainSize    = 64 * 1024
	KeySize           = 32
	MaxManifestBytes  = 1 << 20
	MaxFilesPerBatch  = 64
	flagIntermediate  = byte(0x00)
	flagFinal         = byte(0x01)
	argonTime         = uint32(2)
	argonMemoryKiB    = uint32(32 * 1024)
	argonThreads      = uint8(2)
)

var (
	ErrInvalidCode        = errors.New("invalid 6-digit pickup code")
	ErrInvalidFingerprint = errors.New("invalid host certificate fingerprint")
	ErrInvalidManifest    = errors.New("invalid file manifest")
	ErrCorruptCiphertext  = errors.New("corrupt or tampered ciphertext")
	ErrDecryptionFailed   = errors.New("key unwrap or AEAD authentication failed")
	ErrTruncatedStream    = errors.New("ciphertext stream truncated before final authenticated chunk")
)

type FileEntry struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type Manifest struct {
	Files []FileEntry `json:"files"`
}

// GeneratePickupCode returns a cryptographically random 6-digit numeric code ("000000".."999999").
func GeneratePickupCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// GenerateRandomKey returns a fresh 256-bit random key.
func GenerateRandomKey() ([KeySize]byte, error) {
	var k [KeySize]byte
	_, err := io.ReadFull(rand.Reader, k[:])
	return k, err
}

// Zero wipes sensitive byte slices in memory.
func Zero(buf []byte) {
	clear(buf)
}

// SanitizeFileName strips directory components and ensures a safe non-empty base name.
func SanitizeFileName(name string) (string, error) {
	cleaned := strings.ReplaceAll(name, "\\", "/")
	base := strings.TrimSpace(filepath.Base(cleaned))
	if base == "" || base == "." || base == ".." || base == "/" {
		return "", ErrInvalidManifest
	}
	if len(base) > 255 {
		return "", ErrInvalidManifest
	}
	return base, nil
}

func validateCode(code string) error {
	if len(code) != 6 {
		return ErrInvalidCode
	}
	for i := 0; i < 6; i++ {
		if code[i] < '0' || code[i] > '9' {
			return ErrInvalidCode
		}
	}
	return nil
}

func validateHex64(s string) error {
	if len(s) != 64 {
		return ErrInvalidFingerprint
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return ErrInvalidFingerprint
		}
	}
	return nil
}

// DeriveCodeKeys deterministically derives an anonymous DropID (for Host lookup)
// and a secret CodeWrapKey (never sent to Host) from the 6-digit pickup code
// bound to the Host's ephemeral TLS certificate fingerprint.
func DeriveCodeKeys(code string, hostFingerprint string) (dropID string, codeWrapKey [KeySize]byte, err error) {
	if err := validateCode(code); err != nil {
		return "", codeWrapKey, err
	}
	fp := strings.ToLower(strings.TrimSpace(hostFingerprint))
	if err := validateHex64(fp); err != nil {
		return "", codeWrapKey, err
	}

	salt := sha256.Sum256([]byte("dropdrop-v2-argon2-salt:" + fp))
	derived := argon2.IDKey([]byte(code), salt[:], argonTime, argonMemoryKiB, argonThreads, 64)
	defer Zero(derived)

	mac := hmac.New(sha256.New, derived[:32])
	mac.Write([]byte("dropdrop-v2-drop-id"))
	dropID = hex.EncodeToString(mac.Sum(nil))

	copy(codeWrapKey[:], derived[32:64])
	return dropID, codeWrapKey, nil
}

type streamSubkeys struct {
	manifestKey [KeySize]byte
	chunkKey    [KeySize]byte
	noncePrefix [15]byte
}

func deriveStreamSubkeys(masterKey [KeySize]byte, dropID string) (streamSubkeys, error) {
	var sk streamSubkeys
	r1 := hkdf.New(sha256.New, masterKey[:], []byte(dropID), []byte("dropdrop-v2-manifest-key"))
	if _, err := io.ReadFull(r1, sk.manifestKey[:]); err != nil {
		return sk, err
	}
	r2 := hkdf.New(sha256.New, masterKey[:], []byte(dropID), []byte("dropdrop-v2-chunk-key"))
	if _, err := io.ReadFull(r2, sk.chunkKey[:]); err != nil {
		return sk, err
	}
	r3 := hkdf.New(sha256.New, masterKey[:], []byte(dropID), []byte("dropdrop-v2-chunk-nonce"))
	if _, err := io.ReadFull(r3, sk.noncePrefix[:]); err != nil {
		return sk, err
	}
	return sk, nil
}

func makeChunkNonce(prefix [15]byte, index uint64, flag byte) []byte {
	nonce := make([]byte, chacha20poly1305.NonceSizeX) // 24 bytes
	copy(nonce[:15], prefix[:])
	binary.BigEndian.PutUint64(nonce[15:23], index)
	nonce[23] = flag
	return nonce
}

func makeChunkAAD(dropID string, index uint64, flag byte) []byte {
	aad := make([]byte, len(dropID)+9)
	copy(aad, dropID)
	binary.BigEndian.PutUint64(aad[len(dropID):len(dropID)+8], index)
	aad[len(dropID)+8] = flag
	return aad
}

func sealSlot(wrapKey [KeySize]byte, masterKey [KeySize]byte, aad string) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(wrapKey[:])
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	out := make([]byte, 0, chacha20poly1305.NonceSizeX+KeySize+chacha20poly1305.Overhead)
	out = append(out, nonce...)
	out = aead.Seal(out, nonce, masterKey[:], []byte(aad))
	return out, nil
}

func openSlot(wrapKey [KeySize]byte, slotBytes []byte, aad string) ([KeySize]byte, error) {
	var mk [KeySize]byte
	if len(slotBytes) != chacha20poly1305.NonceSizeX+KeySize+chacha20poly1305.Overhead {
		return mk, ErrCorruptCiphertext
	}
	aead, err := chacha20poly1305.NewX(wrapKey[:])
	if err != nil {
		return mk, err
	}
	plain, err := aead.Open(nil, slotBytes[:chacha20poly1305.NonceSizeX], slotBytes[chacha20poly1305.NonceSizeX:], []byte(aad))
	if err != nil {
		return mk, ErrDecryptionFailed
	}
	defer Zero(plain)
	copy(mk[:], plain)
	return mk, nil
}

// EncryptPackage writes a zero-knowledge dual-slot encrypted envelope containing the manifest
// and all file payloads read sequentially from payloadReader into dst.
func EncryptPackage(
	dst io.Writer,
	dropID string,
	codeWrapKey [KeySize]byte,
	qrWrapKey [KeySize]byte,
	manifest Manifest,
	payloadReader io.Reader,
	onProgress func(plainBytes int64),
) error {
	if err := validateHex64(dropID); err != nil {
		return err
	}
	if len(manifest.Files) == 0 || len(manifest.Files) > MaxFilesPerBatch {
		return ErrInvalidManifest
	}
	var expectedTotal int64
	normalized := Manifest{Files: make([]FileEntry, len(manifest.Files))}
	for i, f := range manifest.Files {
		safeName, err := SanitizeFileName(f.Name)
		if err != nil || f.Size < 0 {
			return ErrInvalidManifest
		}
		normalized.Files[i] = FileEntry{Name: safeName, Size: f.Size}
		expectedTotal += f.Size
	}

	masterKey, err := GenerateRandomKey()
	if err != nil {
		return err
	}
	defer Zero(masterKey[:])

	slot1, err := sealSlot(codeWrapKey, masterKey, "slot1:"+dropID)
	if err != nil {
		return err
	}
	slot2, err := sealSlot(qrWrapKey, masterKey, "slot2:"+dropID)
	if err != nil {
		return err
	}

	subkeys, err := deriveStreamSubkeys(masterKey, dropID)
	if err != nil {
		return err
	}
	defer func() {
		Zero(subkeys.manifestKey[:])
		Zero(subkeys.chunkKey[:])
	}()

	manifestJSON, err := json.Marshal(normalized)
	if err != nil {
		return err
	}
	if len(manifestJSON) > MaxManifestBytes {
		return ErrInvalidManifest
	}
	manifestAEAD, err := chacha20poly1305.NewX(subkeys.manifestKey[:])
	if err != nil {
		return err
	}
	manifestNonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err := io.ReadFull(rand.Reader, manifestNonce); err != nil {
		return err
	}
	manifestCipher := manifestAEAD.Seal(nil, manifestNonce, manifestJSON, []byte("manifest:"+dropID))

	// Write fixed preamble: Magic (8) + Slot1 (72) + Slot2 (72) + ManifestNonce (24) + ManifestLen (4) + ManifestCipher
	if _, err := io.WriteString(dst, MagicHeader); err != nil {
		return err
	}
	if _, err := dst.Write(slot1); err != nil {
		return err
	}
	if _, err := dst.Write(slot2); err != nil {
		return err
	}
	if _, err := dst.Write(manifestNonce); err != nil {
		return err
	}
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(manifestCipher)))
	if _, err := dst.Write(lenBuf[:]); err != nil {
		return err
	}
	if _, err := dst.Write(manifestCipher); err != nil {
		return err
	}

	chunkAEAD, err := chacha20poly1305.NewX(subkeys.chunkKey[:])
	if err != nil {
		return err
	}

	plainBuf := make([]byte, ChunkPlainSize)
	cipherBuf := make([]byte, 0, ChunkPlainSize+chacha20poly1305.Overhead)
	var frameHdr [5]byte
	var chunkIndex uint64
	var totalRead int64

	// To know reliably whether the current chunk is the final chunk without extra lag,
	// keep a 1-byte lookahead or use expectedTotal + EOF check.
	for {
		n, readErr := io.ReadFull(payloadReader, plainBuf)
		if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
			return readErr
		}
		totalRead += int64(n)
		if totalRead > expectedTotal {
			return ErrInvalidManifest
		}

		var peek [1]byte
		peekN, peekErr := io.ReadFull(payloadReader, peek[:])
		if peekErr != nil && !errors.Is(peekErr, io.EOF) && !errors.Is(peekErr, io.ErrUnexpectedEOF) {
			return peekErr
		}

		isFinal := peekN == 0
		if isFinal && totalRead != expectedTotal {
			return ErrInvalidManifest
		}

		flag := flagIntermediate
		if isFinal {
			flag = flagFinal
		}
		if err := writeEncryptedChunk(dst, chunkAEAD, subkeys.noncePrefix, dropID, chunkIndex, flag, plainBuf[:n], cipherBuf[:0], frameHdr[:]); err != nil {
			return err
		}
		chunkIndex++
		if onProgress != nil && n > 0 {
			onProgress(totalRead)
		}
		if isFinal {
			break
		}

		// Prepend the 1 peeked byte into the next iteration via MultiReader.
		payloadReader = io.MultiReader(bytes.NewReader([]byte{peek[0]}), payloadReader)
	}
	return nil
}

func writeEncryptedChunk(
	dst io.Writer,
	aead cipher.AEAD,
	prefix [15]byte,
	dropID string,
	index uint64,
	flag byte,
	plain []byte,
	cipherScratch []byte,
	frameHdr []byte,
) error {
	nonce := makeChunkNonce(prefix, index, flag)
	aad := makeChunkAAD(dropID, index, flag)
	sealed := aead.Seal(cipherScratch, nonce, plain, aad)

	frameHdr[0] = flag
	binary.BigEndian.PutUint32(frameHdr[1:5], uint32(len(sealed)))
	if _, err := dst.Write(frameHdr[:5]); err != nil {
		return err
	}
	_, err := dst.Write(sealed)
	return err
}

// UnlockSlot selects which key slot in the envelope header to open.
type UnlockSlot uint8

const (
	SlotPickupCode UnlockSlot = 1
	SlotQRCode     UnlockSlot = 2
)

// DecryptPackage reads and authenticates an encrypted package stream from src,
// unwraps the FileMasterKey using either Slot 1 (pickup code key) or Slot 2 (QR key),
// decrypts the manifest, and streams authenticated plaintext file-by-file into openFileSink.
func DecryptPackage(
	src io.Reader,
	dropID string,
	slot UnlockSlot,
	wrapKey [KeySize]byte,
	openFileSink func(entry FileEntry, index int) (io.WriteCloser, error),
	onProgress func(plainBytes int64),
) (*Manifest, error) {
	if err := validateHex64(dropID); err != nil {
		return nil, err
	}

	const slotWireLen = chacha20poly1305.NonceSizeX + KeySize + chacha20poly1305.Overhead // 72
	var preamble [8 + slotWireLen*2 + chacha20poly1305.NonceSizeX + 4]byte                 // 180 bytes
	if _, err := io.ReadFull(src, preamble[:]); err != nil {
		return nil, ErrCorruptCiphertext
	}
	if string(preamble[:8]) != MagicHeader {
		return nil, ErrCorruptCiphertext
	}

	slot1Bytes := preamble[8 : 8+slotWireLen]
	slot2Bytes := preamble[8+slotWireLen : 8+slotWireLen*2]
	manifestNonce := preamble[8+slotWireLen*2 : 8+slotWireLen*2+chacha20poly1305.NonceSizeX]
	manifestCipherLen := binary.BigEndian.Uint32(preamble[len(preamble)-4:])

	if manifestCipherLen == 0 || manifestCipherLen > MaxManifestBytes+chacha20poly1305.Overhead {
		return nil, ErrCorruptCiphertext
	}

	var masterKey [KeySize]byte
	var err error
	switch slot {
	case SlotPickupCode:
		masterKey, err = openSlot(wrapKey, slot1Bytes, "slot1:"+dropID)
	case SlotQRCode:
		masterKey, err = openSlot(wrapKey, slot2Bytes, "slot2:"+dropID)
	default:
		return nil, ErrDecryptionFailed
	}
	if err != nil {
		return nil, err
	}
	defer Zero(masterKey[:])

	subkeys, err := deriveStreamSubkeys(masterKey, dropID)
	if err != nil {
		return nil, err
	}
	defer func() {
		Zero(subkeys.manifestKey[:])
		Zero(subkeys.chunkKey[:])
	}()

	manifestCipher := make([]byte, manifestCipherLen)
	if _, err := io.ReadFull(src, manifestCipher); err != nil {
		return nil, ErrCorruptCiphertext
	}
	manifestAEAD, err := chacha20poly1305.NewX(subkeys.manifestKey[:])
	if err != nil {
		return nil, err
	}
	manifestPlain, err := manifestAEAD.Open(nil, manifestNonce, manifestCipher, []byte("manifest:"+dropID))
	if err != nil {
		return nil, ErrDecryptionFailed
	}

	var manifest Manifest
	if err := json.Unmarshal(manifestPlain, &manifest); err != nil {
		return nil, ErrCorruptCiphertext
	}
	if len(manifest.Files) == 0 || len(manifest.Files) > MaxFilesPerBatch {
		return nil, ErrInvalidManifest
	}
	var expectedTotal int64
	for i, f := range manifest.Files {
		safeName, err := SanitizeFileName(f.Name)
		if err != nil || f.Size < 0 {
			return nil, ErrInvalidManifest
		}
		manifest.Files[i].Name = safeName
		expectedTotal += f.Size
	}

	chunkAEAD, err := chacha20poly1305.NewX(subkeys.chunkKey[:])
	if err != nil {
		return nil, err
	}

	// Sequential sink writer across manifest.Files
	var currentSink io.WriteCloser
	fileIdx := 0
	var fileRemaining int64
	closeCurrent := func() error {
		if currentSink != nil {
			c := currentSink
			currentSink = nil
			return c.Close()
		}
		return nil
	}
	defer func() { _ = closeCurrent() }()

	// Advance past any 0-byte files at start or boundary.
	advanceZeroFiles := func() error {
		for fileIdx < len(manifest.Files) && manifest.Files[fileIdx].Size == 0 {
			w, err := openFileSink(manifest.Files[fileIdx], fileIdx)
			if err != nil {
				return err
			}
			if err := w.Close(); err != nil {
				return err
			}
			fileIdx++
		}
		if fileIdx < len(manifest.Files) && currentSink == nil {
			w, err := openFileSink(manifest.Files[fileIdx], fileIdx)
			if err != nil {
				return err
			}
			currentSink = w
			fileRemaining = manifest.Files[fileIdx].Size
		}
		return nil
	}
	if err := advanceZeroFiles(); err != nil {
		return nil, err
	}

	var frameHdr [5]byte
	cipherBuf := make([]byte, ChunkPlainSize+chacha20poly1305.Overhead)
	plainBuf := make([]byte, 0, ChunkPlainSize)
	var chunkIndex uint64
	var totalPlain int64
	sawFinal := false

	for {
		_, err := io.ReadFull(src, frameHdr[:])
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, ErrTruncatedStream
		}
		if sawFinal {
			return nil, ErrCorruptCiphertext
		}
		flag := frameHdr[0]
		if flag != flagIntermediate && flag != flagFinal {
			return nil, ErrCorruptCiphertext
		}
		cLen := binary.BigEndian.Uint32(frameHdr[1:5])
		if cLen < chacha20poly1305.Overhead || cLen > ChunkPlainSize+chacha20poly1305.Overhead {
			return nil, ErrCorruptCiphertext
		}
		if _, err := io.ReadFull(src, cipherBuf[:cLen]); err != nil {
			return nil, ErrTruncatedStream
		}

		nonce := makeChunkNonce(subkeys.noncePrefix, chunkIndex, flag)
		aad := makeChunkAAD(dropID, chunkIndex, flag)
		decrypted, err := chunkAEAD.Open(plainBuf[:0], nonce, cipherBuf[:cLen], aad)
		if err != nil {
			return nil, ErrDecryptionFailed
		}
		chunkIndex++

		rem := decrypted
		for len(rem) > 0 {
			if currentSink == nil {
				return nil, ErrCorruptCiphertext
			}
			toWrite := int64(len(rem))
			if toWrite > fileRemaining {
				toWrite = fileRemaining
			}
			if _, err := currentSink.Write(rem[:toWrite]); err != nil {
				return nil, err
			}
			rem = rem[toWrite:]
			fileRemaining -= toWrite
			totalPlain += toWrite

			if fileRemaining == 0 {
				if err := closeCurrent(); err != nil {
					return nil, err
				}
				fileIdx++
				if err := advanceZeroFiles(); err != nil {
					return nil, err
				}
			}
		}
		if onProgress != nil && len(decrypted) > 0 {
			onProgress(totalPlain)
		}
		if flag == flagFinal {
			sawFinal = true
		}
	}

	if !sawFinal {
		return nil, ErrTruncatedStream
	}
	if totalPlain != expectedTotal || fileIdx != len(manifest.Files) {
		return nil, ErrCorruptCiphertext
	}
	return &manifest, nil
}
