package transport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/oneadto00/dropdrop/core/clipboard"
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

func (c *Client) SubscribeClipboard(
	ctx context.Context,
	peerID string,
	deviceOS string,
	onReady func(),
	onEvent func(clipboard.HubEvent),
) error {
	q := url.Values{}
	q.Set("peerId", peerID)
	q.Set("os", deviceOS)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v2/clipboard/stream?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")

	// Dedicated transport without ResponseHeaderTimeout canceling long-lived SSE reads after headers.
	streamClient := &http.Client{Transport: c.transport}
	resp, err := streamClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("clipboard stream rejected with status %d", resp.StatusCode)
	}
	if onReady != nil {
		onReady()
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 16*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev clipboard.HubEvent
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
			continue
		}
		if onEvent != nil {
			onEvent(ev)
		}
	}
	return scanner.Err()
}

func (c *Client) SendClipboard(
	ctx context.Context,
	fromPeerID string,
	targetPeerID string,
	payload clipboard.MaskedPayload,
) error {
	body, err := json.Marshal(clipboardSendRequest{
		FromPeerID:   fromPeerID,
		TargetPeerID: targetPeerID,
		Payload:      payload,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v2/clipboard/send", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		return clipboard.ErrTargetOffline
	case http.StatusConflict:
		return clipboard.ErrSenderOffline
	case http.StatusTooManyRequests:
		return clipboard.ErrTargetBusy
	default:
		return clipboard.ErrInvalidPeer
	}
}

func (c *Client) Close() {
	c.transport.CloseIdleConnections()
}
