package transport

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/oneadto00/dropdrop/core/spool"
)

type HostInfo struct {
	Protocol    int    `json:"protocol"`
	HostID      string `json:"hostId"`
	HostOS      string `json:"hostOS"`
	Fingerprint string `json:"fingerprint"`
}

type uploadResponse struct {
	ExpiresAtUnixMs int64 `json:"expiresAtUnixMs"`
}

type errorResponse struct {
	Error string `json:"error"`
}

type ServerConfig struct {
	BindAddr string // e.g. "192.168.1.10:0" or "127.0.0.1:0"
	HostID   string
	HostOS   string
	Spool    *spool.Spool
}

type Server struct {
	cfg     ServerConfig
	hostTLS *EphemeralTLS
	ln      net.Listener
	httpSrv *http.Server
	once    sync.Once
}

func StartServer(cfg ServerConfig) (*Server, error) {
	if cfg.Spool == nil || cfg.HostID == "" {
		return nil, errors.New("invalid transport server config")
	}
	bindAddr := cfg.BindAddr
	if bindAddr == "" {
		bindAddr = "127.0.0.1:0"
	}
	hostPart, _, err := net.SplitHostPort(bindAddr)
	if err != nil {
		return nil, err
	}
	hostTLS, err := NewEphemeralHostTLS(hostPart)
	if err != nil {
		return nil, err
	}

	rawLn, err := net.Listen("tcp4", bindAddr)
	if err != nil {
		return nil, err
	}
	tlsLn := tls.NewListener(rawLn, hostTLS.ServerConfig)

	s := &Server{
		cfg:     cfg,
		hostTLS: hostTLS,
		ln:      tlsLn,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v2/info", s.handleInfo)
	mux.HandleFunc("PUT /v2/drops/{dropID}", s.handleUploadDrop)
	mux.HandleFunc("POST /v2/drops/{dropID}/claim", s.handleClaimDrop)

	s.httpSrv = &http.Server{
		Handler:           noCacheMiddleware(mux),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          log.New(io.Discard, "", 0),
	}

	go func() {
		_ = s.httpSrv.Serve(tlsLn)
	}()
	return s, nil
}

func noCacheMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store, no-cache, must-revalidate")
		h.Set("Pragma", "no-cache")
		h.Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) Addr() string {
	return s.ln.Addr().String()
}

func (s *Server) Port() int {
	if tcpAddr, ok := s.ln.Addr().(*net.TCPAddr); ok {
		return tcpAddr.Port
	}
	return 0
}

func (s *Server) Fingerprint() string {
	return s.hostTLS.Fingerprint
}

func (s *Server) handleInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, HostInfo{
		Protocol:    2,
		HostID:      s.cfg.HostID,
		HostOS:      s.cfg.HostOS,
		Fingerprint: s.hostTLS.Fingerprint,
	})
}

func (s *Server) handleUploadDrop(w http.ResponseWriter, r *http.Request) {
	defer func() { _ = r.Body.Close() }()
	dropID := r.PathValue("dropID")
	exp, err := s.cfg.Spool.Put(r.Context(), dropID, r.Body)
	if err != nil {
		switch {
		case errors.Is(err, spool.ErrInvalidDropID):
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "INVALID_DROP_ID"})
		case errors.Is(err, spool.ErrDropCollision):
			writeJSON(w, http.StatusConflict, errorResponse{Error: "DROP_COLLISION"})
		case errors.Is(err, spool.ErrSpoolFull):
			writeJSON(w, http.StatusInsufficientStorage, errorResponse{Error: "SPOOL_FULL"})
		case errors.Is(err, spool.ErrSpoolClosed):
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "HOST_STOPPING"})
		default:
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "UPLOAD_FAILED"})
		}
		return
	}
	writeJSON(w, http.StatusCreated, uploadResponse{
		ExpiresAtUnixMs: exp.UnixMilli(),
	})
}

type lazyStreamWriter struct {
	w       http.ResponseWriter
	started bool
}

func (l *lazyStreamWriter) Write(p []byte) (int, error) {
	if !l.started {
		l.started = true
		l.w.Header().Set("Content-Type", "application/octet-stream")
		l.w.WriteHeader(http.StatusOK)
	}
	return l.w.Write(p)
}

func (s *Server) handleClaimDrop(w http.ResponseWriter, r *http.Request) {
	dropID := r.PathValue("dropID")
	clientIP, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		clientIP = r.RemoteAddr
	}

	lw := &lazyStreamWriter{w: w}
	err = s.cfg.Spool.ClaimAndStream(r.Context(), clientIP, dropID, lw)
	if err != nil && !lw.started {
		if errors.Is(err, spool.ErrRateLimited) {
			writeJSON(w, http.StatusTooManyRequests, errorResponse{Error: "RATE_LIMITED"})
			return
		}
		// Uniform opaque response: zero metadata leakage on whether drop ever existed or already burned.
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "DROP_UNAVAILABLE"})
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (s *Server) Close() error {
	var err error
	s.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.httpSrv.Shutdown(ctx)
		err = s.httpSrv.Close()
	})
	return err
}
