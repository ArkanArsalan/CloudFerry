//go:build installtest

// The "old version" that the install test installs is built with this tag, a
// release never (packaging/windows/build.ps1 -InstallTest). It takes its
// releases from a server on this computer and presses "Update" when the test
// creates a file.
package main

import (
	"context"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

// toTestServer sends every request to the server of the test.
type toTestServer string

func (host toTestServer) RoundTrip(r *http.Request) (*http.Response, error) {
	c := r.Clone(r.Context())
	c.URL.Scheme, c.URL.Host = "http", string(host)
	return http.DefaultTransport.RoundTrip(c)
}

func init() {
	server, trigger := os.Getenv("CF_INSTALLTEST_SERVER"), os.Getenv("CF_INSTALLTEST_TRIGGER")
	host, _, err := net.SplitHostPort(server)
	// Only this computer, whatever the environment says.
	if err != nil || !net.ParseIP(host).IsLoopback() || trigger == "" {
		return
	}
	releaseTransport = toTestServer(server)
	updaterReady = func(ctx context.Context, u follower) { go pressUpdate(ctx, u, trigger) }
}

func pressUpdate(ctx context.Context, u follower, trigger string) {
	for ctx.Err() == nil {
		time.Sleep(500 * time.Millisecond)
		if os.Remove(trigger) != nil {
			continue
		}
		s, err := u.Check(ctx)
		if err == nil {
			err = u.Start()
		}
		log.Printf("install test: update to %q: %v", s.Version, err)
	}
}
