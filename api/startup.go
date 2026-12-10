package api

import "time"

// Startup is the "start at login" setting (FR-42): the saved choice, what
// systemd has, and whether the daemon runs as the service that applies it.
type Startup struct {
	StartAtLogin bool   `json:"start_at_login"`
	Enabled      bool   `json:"enabled"`
	Managed      bool   `json:"managed"`
	Note         string `json:"note"`
}

// StartupRequest is the body of PUT /v1/startup.
type StartupRequest struct {
	StartAtLogin bool `json:"start_at_login"`
}

// Startup returns the start-at-login setting.
func (c *Client) Startup() (Startup, error) {
	var s Startup
	err := c.Do("GET", "/v1/startup", &s)
	return s, err
}

// SetStartup saves and applies the start-at-login choice.
func (c *Client) SetStartup(on bool) (Startup, error) {
	var s Startup
	err := c.doBodyT(30*time.Second, "PUT", "/v1/startup", StartupRequest{StartAtLogin: on}, &s)
	return s, err
}
