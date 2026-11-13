package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Client talks to the daemon over its unix socket.
type Client struct{ SocketPath string }

func (c *Client) http() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", c.SocketPath)
			},
		},
	}
}

// do sends one request; a 2xx body is decoded into out (if not nil).
func (c *Client) do(method, path string, out any) error {
	req, err := http.NewRequest(method, "http://cloudferry"+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.http().Do(req)
	if err != nil {
		var oe *net.OpError
		if errors.As(err, &oe) && oe.Op == "dial" {
			return ErrNoDaemon
		}
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var e Error
		if json.Unmarshal(body, &e) != nil || e.Error.Code == "" {
			return fmt.Errorf("unexpected answer from the daemon: HTTP %d", resp.StatusCode)
		}
		return &APIError{HTTPStatus: resp.StatusCode, Code: e.Error.Code, Message: e.Error.Message}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("unreadable answer from the daemon: %w", err)
	}
	return nil
}

func pairPath(name, action string) string {
	p := "/v1/pairs/" + url.PathEscape(name)
	if action != "" {
		p += "/" + action
	}
	return p
}

// Health asks whether the daemon is up.
func (c *Client) Health() (Health, error) {
	var h Health
	err := c.do("GET", "/v1/health", &h)
	return h, err
}

// Status returns the daemon and all pairs.
func (c *Client) Status() (Status, error) {
	var s Status
	err := c.do("GET", "/v1/status", &s)
	return s, err
}

// Pair returns one pair.
func (c *Client) Pair(name string) (Pair, error) {
	var p Pair
	err := c.do("GET", pairPath(name, ""), &p)
	return p, err
}

// Sync asks for a sync of one pair now.
func (c *Client) Sync(name string) error { return c.do("POST", pairPath(name, "sync"), nil) }

// SyncAll asks for a sync of every pair now.
func (c *Client) SyncAll() error { return c.do("POST", "/v1/sync", nil) }

// Pause pauses a pair.
func (c *Client) Pause(name string) (Pair, error) {
	var p Pair
	err := c.do("POST", pairPath(name, "pause"), &p)
	return p, err
}

// Resume resumes a pair.
func (c *Client) Resume(name string) (Pair, error) {
	var p Pair
	err := c.do("POST", pairPath(name, "resume"), &p)
	return p, err
}

// ConfirmDeletes allows one forced sync after a delete-guard stop.
func (c *Client) ConfirmDeletes(name string) error {
	return c.do("POST", pairPath(name, "confirm-deletes"), nil)
}
