package engine

import (
	"encoding/base64"
	"errors"
	"net/url"

	"github.com/oneadto00/dropdrop/core/crypto"
)

var ErrInvalidQRURI = errors.New("invalid dropdrop QR URI")

type PickupToken struct {
	HostAddr    string
	Fingerprint string
	DropID      string
	QRKey       [crypto.KeySize]byte
}

// FormatPickupURI builds a self-contained URI for QR code extraction:
// dropdrop://v2/pickup?addr=<ip:port>&fp=<64hex>&id=<64hex>&k=<base64url32>
func FormatPickupURI(t PickupToken) string {
	q := url.Values{}
	q.Set("addr", t.HostAddr)
	q.Set("fp", t.Fingerprint)
	q.Set("id", t.DropID)
	q.Set("k", base64.RawURLEncoding.EncodeToString(t.QRKey[:]))
	u := url.URL{
		Scheme:   "dropdrop",
		Host:     "v2",
		Path:     "/pickup",
		RawQuery: q.Encode(),
	}
	return u.String()
}

// ParsePickupURI validates and extracts a PickupToken from a scanned QR code string.
func ParsePickupURI(raw string) (*PickupToken, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "dropdrop" || u.Host != "v2" || u.Path != "/pickup" {
		return nil, ErrInvalidQRURI
	}
	q := u.Query()
	addr := q.Get("addr")
	fp := q.Get("fp")
	id := q.Get("id")
	kRaw := q.Get("k")
	if addr == "" || len(fp) != 64 || len(id) != 64 || kRaw == "" {
		return nil, ErrInvalidQRURI
	}
	keyBytes, err := base64.RawURLEncoding.DecodeString(kRaw)
	if err != nil || len(keyBytes) != crypto.KeySize {
		return nil, ErrInvalidQRURI
	}
	var tok PickupToken
	tok.HostAddr = addr
	tok.Fingerprint = fp
	tok.DropID = id
	copy(tok.QRKey[:], keyBytes)
	crypto.Zero(keyBytes)
	return &tok, nil
}

// FormatHostJoinURI builds a manual/QR host-connection URI for AP-isolated networks:
// dropdrop://v2/join?addr=<ip:port>&fp=<64hex>
func FormatHostJoinURI(addr string, fingerprint string) string {
	q := url.Values{}
	q.Set("addr", addr)
	q.Set("fp", fingerprint)
	u := url.URL{
		Scheme:   "dropdrop",
		Host:     "v2",
		Path:     "/join",
		RawQuery: q.Encode(),
	}
	return u.String()
}

func ParseHostJoinURI(raw string) (addr string, fingerprint string, err error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "dropdrop" || u.Host != "v2" || u.Path != "/join" {
		return "", "", ErrInvalidQRURI
	}
	q := u.Query()
	addr = q.Get("addr")
	fingerprint = q.Get("fp")
	if addr == "" || len(fingerprint) != 64 {
		return "", "", ErrInvalidQRURI
	}
	return addr, fingerprint, nil
}
