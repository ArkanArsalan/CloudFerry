package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/ArkanArsalan/CloudFerry/api"
)

const signoutSynopsis = "cloudferry signout [--config file] <pair>"

// cmdSignOut asks the running daemon to remove the saved iCloud sign-in of a
// pair (D-053). The daemon pauses the pair and waits for what runs first.
// Nothing is deleted: files, folder choices, trash and history stay.
func cmdSignOut(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("signout")
	rest, code, done := parseArgs(fs, "signout", signoutSynopsis, args, 1, 1, stdout, stderr)
	if done {
		return code
	}
	s, code := loadSetup("signout", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	p, err := s.pair(rest[0])
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry signout: %v\n", err)
		return 1
	}
	cl := &api.Client{SocketPath: api.SocketPath(s.env.Dirs.Runtime)}
	pr, err := cl.SignOut(p.Name)
	if err != nil {
		if errors.Is(err, api.ErrNoDaemon) {
			fmt.Fprintln(stderr, "cloudferry signout: cloudferry is not running; start it with `cloudferry run` or `cloudferry service install`")
		} else {
			fmt.Fprintf(stderr, "cloudferry signout: %v\n", err)
		}
		return 1
	}
	if pr.Reason == signedOutSetAsideNote {
		fmt.Fprintf(stdout, "%s\nSign in again with \"cloudferry login %s\".\n", signedOutSetAsideNote, p.Name)
		return 0
	}
	fmt.Fprintf(stdout, "Signed out of %s for pair %s. Syncing is stopped; your files and folders stay on this computer and in %s.\nSign in again with \"cloudferry login %s\".\n", cloudName(p.Provider), p.Name, cloudName(p.Provider), p.Name)
	return 0
}
