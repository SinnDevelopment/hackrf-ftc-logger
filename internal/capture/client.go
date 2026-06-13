// Package capture is a client for the hackrf-logger capture API. The logger's
// capture model is domain-agnostic, so FTC specifics travel in request metadata
// rather than as first-class fields; this package shares no code with the logger.
package capture

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// FreqRange is an inclusive frequency band in Hz; used to focus a capture on the
// Wi-Fi channels of the teams in a match.
type FreqRange struct {
	LowHz  int64 `json:"lowHz"`
	HighHz int64 `json:"highHz"`
}

// Request is the body for creating a capture on the hackrf-logger API. The
// logger's capture model is domain-agnostic, so FTC specifics (match number,
// field, teams, channels) travel in Metadata rather than as first-class fields.
type Request struct {
	Label       string         `json:"label,omitempty"`
	Code        string         `json:"code,omitempty"`
	StartMs     *int64         `json:"startMs,omitempty"`
	EndMs       *int64         `json:"endMs,omitempty"`
	PreRollMs   int64          `json:"preRollMs,omitempty"`
	PostRollMs  int64          `json:"postRollMs,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
	FocusRanges []FreqRange    `json:"focusRanges,omitempty"`
}

// Client talks to the hackrf-logger capture API.
type Client struct {
	base  string
	token string
	hc    *http.Client
}

// NewClient builds a capture API client for the given logger base URL (e.g.
// "http://localhost:8080"). token, if non-empty, is sent as a bearer token.
func NewClient(base, token string) *Client {
	return &Client{
		base:  base,
		token: token,
		hc:    &http.Client{Timeout: 10 * time.Second},
	}
}

// Health verifies the logger is reachable.
func (c *Client) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/v1/health", nil)
	if err != nil {
		return err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health returned %s", resp.Status)
	}
	return nil
}

// CreateCapture creates a capture window and returns its id.
func (c *Client) CreateCapture(ctx context.Context, r Request) (int64, error) {
	body, err := json.Marshal(r)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/api/v1/captures", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.authorize(req)

	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusCreated {
		return 0, fmt.Errorf("create capture: %s: %s", resp.Status, bytes.TrimSpace(data))
	}
	var out struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return 0, fmt.Errorf("decode capture response: %w", err)
	}
	return out.ID, nil
}

// CloseCapture finalizes a capture, recording postRollMs of extra tail.
func (c *Client) CloseCapture(ctx context.Context, id, postRollMs int64) error {
	body, _ := json.Marshal(map[string]int64{"postRollMs": postRollMs})
	url := fmt.Sprintf("%s/api/v1/captures/%d/close", c.base, id)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c.authorize(req)

	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("close capture %d: %s: %s", id, resp.Status, bytes.TrimSpace(data))
	}
	return nil
}

func (c *Client) authorize(req *http.Request) {
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
}

// Get performs an authenticated GET against a logger path, returning the raw
// response for the review dashboard to proxy. The caller must close the body.
func (c *Client) Get(ctx context.Context, path, rawQuery string) (*http.Response, error) {
	u := c.base + path
	if rawQuery != "" {
		u += "?" + rawQuery
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	c.authorize(req)
	return c.hc.Do(req)
}

// Base returns the logger base URL (for display).
func (c *Client) Base() string { return c.base }
