package bridge

import "github.com/ArkanArsalan/CloudFerry/api"

// GetStartup returns the "start at login" setting.
func (s *Service) GetStartup() (api.Startup, error) { return s.client.Startup() }

// SetStartup switches starting the background service at login on or off.
func (s *Service) SetStartup(on bool) (api.Startup, error) { return s.client.SetStartup(on) }
