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
	fmt.Fprintf(stdout, "Signed out of iCloud for pair %s. Syncing is stopped; your files and folders stay on this computer and in iCloud.\nSign in again with \"cloudferry login %s\".\n", p.Name, p.Name)
	return 0
}

// loginSignedOut signs a signed-out pair in again through the daemon, which
// resumes it (same Apple ID) or marks its folders for a new check (another one).
func loginSignedOut(s *setup, pair, id, pw string, ask func(loginQuestion) (string, error), stdout, stderr io.Writer) int {
	cl := &api.Client{SocketPath: api.SocketPath(s.env.Dirs.Runtime)}
	st, err := cl.LoginStart(pair, api.LoginStartRequest{AppleID: id, Password: pw})
	for n := 0; err == nil && !st.Done; n++ {
		if n >= maxLoginQuestions || st.Question == nil {
			err = errors.New("the sign-in asked too many questions")
			break
		}
		q := loginQuestion{Name: st.Question.Name, Help: st.Question.Help, Secret: st.Question.Secret, Default: st.Question.Default, Error: st.Error, ErrorCode: st.ErrorCode}
		var ans string
		if ans, err = ask(q); err == nil {
			st, err = cl.LoginContinue(pair, api.LoginContinueRequest{State: st.State, Answer: ans})
		}
	}
	if err != nil {
		if errors.Is(err, api.ErrNoDaemon) {
			fmt.Fprintln(stderr, "cloudferry login: this pair is signed out; only the running cloudferry can sign it in again. Start it with `cloudferry run` or `cloudferry service install`")
		} else {
			fmt.Fprintf(stderr, "cloudferry login: %v\n", err)
		}
		return 1
	}
	fmt.Fprintf(stdout, "\nSigned in. Pair %s continues; with a different Apple ID each folder needs a new check first.\n", pair)
	return 0
}
