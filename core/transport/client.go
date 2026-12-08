package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/oneadto00/dropdrop/core/spool"
)

type Client struct {
	baseURL     string
	fingerprint string
	httpClient  *http.Client
	transport   *http.Transport
}

func NewClient(addr string, expectedFingerprint string) (*Client, error) {
	tlsCfg, err := NewPinnedClientTLS(expectedFingerprint)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{
		TLSClientConfig:       tlsCfg,
		DisableCompression:    true,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       30 * time.Second,
	}
	return &Client{
		baseURL:     "https://" + addr,
		fingerprint: expectedFingerprint,
		transport:   tr,
		httpClient:  &http.Client{Transport: tr},
	}, nil
}

func (c *Client) Fingerprint() string {
	return c.fingerprint
}

func (c *Client) Ping(ctx context.Context) (*HostInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v2/info", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected host status %d", resp.StatusCode)
	}
	var info HostInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, err
	}
	if info.Protocol != 2 || info.Fingerprint != c.fingerprint {
		return nil, ErrFingerprintMismatch
	}
	return &info, nil
}

func (c *Client) UploadDrop(ctx context.Context, dropID string, ciphertext io.Reader) (time.Time, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.baseURL+"/v2/drops/"+dropID, ciphertext)
	if err != nil {
		return time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusCreated:
		var out uploadResponse
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return time.Time{}, err
		}
		return time.UnixMilli(out.ExpiresAtUnixMs), nil
	case http.StatusConflict:
		return time.Time{}, spool.ErrDropCollision
	case http.StatusInsufficientStorage:
		return time.Time{}, spool.ErrSpoolFull
	default:
		return time.Time{}, errors.New("upload rejected by host")
	}
}

func (c *Client) ClaimDrop(ctx context.Context, dropID string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v2/drops/"+dropID+"/claim", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}

	switch resp.StatusCode {
	case http.StatusOK:
		return resp.Body, nil
	case http.StatusTooManyRequests:
		_ = resp.Body.Close()
		return nil, spool.ErrRateLimited
	default:
		_ = resp.Body.Close()
		return nil, spool.ErrDropUnavailable
	}
}

func (c *Client) Close() {
	c.transport.CloseIdleConnections()
}
