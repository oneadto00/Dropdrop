package clipboard

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/hkdf"
)

const MaxTextBytes = 256 * 1024 // 256 KiB UTF-8 clipboard limit

var (
	ErrEmptyClipboard    = errors.New("clipboard text is empty")
	ErrClipboardTooLarge = errors.New("clipboard text exceeds 256 KiB limit")
	ErrInvalidMaskFrame  = errors.New("invalid or tampered clipboard frame")
)

// MaskedPayload carries an obfuscated & authenticated clipboard payload so raw plaintext
// never traverses wire frames or logs while requiring zero manual password ceremony.
type MaskedPayload struct {
	NonceHex  string `json:"nonceHex"`
	CipherB64 string `json:"cipherB64"`
	CharCount int    `json:"charCount"`
}

func deriveMaskKey(hostFingerprint string, nonce []byte) ([32]byte, error) {
	var key [32]byte
	fp := strings.ToLower(strings.TrimSpace(hostFingerprint))
	if len(fp) != 64 {
		return key, ErrInvalidMaskFrame
	}
	r := hkdf.New(sha256.New, []byte(fp), nonce, []byte("dropdrop-v2-clipboard-mask"))
	_, err := io.ReadFull(r, key[:])
	return key, err
}

func maskAAD(fromPeerID, targetPeerID string) []byte {
	return []byte("clip:" + fromPeerID + "->" + targetPeerID)
}

// MaskText wraps UTF-8 clipboard text into a per-message masked XChaCha20-Poly1305 frame
// bound to the Host fingerprint and (fromPeerID -> targetPeerID) route.
func MaskText(hostFingerprint, fromPeerID, targetPeerID, plain string) (*MaskedPayload, error) {
	if plain == "" {
		return nil, ErrEmptyClipboard
	}
	if len(plain) > MaxTextBytes {
		return nil, ErrClipboardTooLarge
	}

	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	key, err := deriveMaskKey(hostFingerprint, nonce)
	if err != nil {
		return nil, err
	}
	defer clear(key[:])

	aead, err := chacha20poly1305.NewX(key[:])
	if err != nil {
		return nil, err
	}
	cipherBytes := aead.Seal(nil, nonce, []byte(plain), maskAAD(fromPeerID, targetPeerID))
	defer clear(cipherBytes)

	return &MaskedPayload{
		NonceHex:  hex.EncodeToString(nonce),
		CipherB64: base64.RawStdEncoding.EncodeToString(cipherBytes),
		CharCount: utf8.RuneCountInString(plain),
	}, nil
}

// UnmaskText verifies the route AAD and recovers the clipboard text on the target peer only.
func UnmaskText(hostFingerprint, fromPeerID, targetPeerID string, p *MaskedPayload) (string, error) {
	if p == nil || p.NonceHex == "" || p.CipherB64 == "" {
		return "", ErrInvalidMaskFrame
	}
	nonce, err := hex.DecodeString(p.NonceHex)
	if err != nil || len(nonce) != chacha20poly1305.NonceSizeX {
		return "", ErrInvalidMaskFrame
	}
	cipherBytes, err := base64.RawStdEncoding.DecodeString(p.CipherB64)
	if err != nil || len(cipherBytes) < chacha20poly1305.Overhead || len(cipherBytes) > MaxTextBytes+chacha20poly1305.Overhead {
		return "", ErrInvalidMaskFrame
	}

	key, err := deriveMaskKey(hostFingerprint, nonce)
	if err != nil {
		return "", err
	}
	defer clear(key[:])

	aead, err := chacha20poly1305.NewX(key[:])
	if err != nil {
		return "", err
	}
	plainBytes, err := aead.Open(nil, nonce, cipherBytes, maskAAD(fromPeerID, targetPeerID))
	if err != nil {
		return "", ErrInvalidMaskFrame
	}
	out := string(plainBytes)
	clear(plainBytes)
	return out, nil
}
