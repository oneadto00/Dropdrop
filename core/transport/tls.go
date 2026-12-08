package transport

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"math/big"
	"net"
	"strings"
	"time"
)

var ErrFingerprintMismatch = errors.New("host TLS certificate fingerprint mismatch")

type EphemeralTLS struct {
	Certificate  tls.Certificate
	Fingerprint  string
	ServerConfig *tls.Config
}

// NewEphemeralHostTLS generates a pure in-memory Ed25519 self-signed X.509 certificate
// valid only for the current Host run (private key never touches disk) and enforces TLS 1.3.
func NewEphemeralHostTLS(bindIP string) (*EphemeralTLS, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	serialMax := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialMax)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName: "Dropdrop Ephemeral Host",
		},
		NotBefore:             now.Add(-1 * time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	if ip := net.ParseIP(bindIP); ip != nil {
		tmpl.IPAddresses = []net.IP{ip, net.ParseIP("127.0.0.1")}
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(der)
	fp := hex.EncodeToString(sum[:])

	cert := tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
	}
	serverCfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
	}
	return &EphemeralTLS{
		Certificate:  cert,
		Fingerprint:  fp,
		ServerConfig: serverCfg,
	}, nil
}

// NewPinnedClientTLS builds a TLS 1.3 client config that strictly pins the peer certificate's
// SHA-256 fingerprint without triggering any OS/browser CA trust prompts.
func NewPinnedClientTLS(expectedFingerprint string) (*tls.Config, error) {
	expected := strings.ToLower(strings.TrimSpace(expectedFingerprint))
	if len(expected) != 64 {
		return nil, ErrFingerprintMismatch
	}
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, // Verified deterministically via VerifyConnection pin below.
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return ErrFingerprintMismatch
			}
			sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
			actual := hex.EncodeToString(sum[:])
			if subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) != 1 {
				return ErrFingerprintMismatch
			}
			return nil
		},
	}, nil
}
