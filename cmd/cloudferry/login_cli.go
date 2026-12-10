package main

// "cloudferry login": through the running daemon when it has the pair, else
// here, holding the pair lock. Both do the account check (FR-44).

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

func cmdLogin(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("login")
	rest, code, done := parseArgs(fs, "login", loginSynopsis, args, 1, 1, stdout, stderr)
	if done {
		return code
	}
	s, code := loadSetup("login", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	p, err := s.pair(rest[0])
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry login: %v\n", err)
		return 1
	}
	if !p.OwnRemote {
		fmt.Fprintf(stderr, "cloudferry login: %s\n", advancedLoginRefusal(p))
		return 1
	}
	pr, ok := provider.Get(p.Provider)
	if !ok || pr.AuthFlow() == "" {
		fmt.Fprintf(stderr, "cloudferry login: pair %s uses the %q provider, which has no sign-in in CloudFerry\n", p.Name, p.Provider)
		return 1
	}
	ctx, cancel := signalContext()
	defer cancel()

	cl := &api.Client{SocketPath: api.SocketPath(s.env.Dirs.Runtime)}
	_, derr := cl.Pair(p.Name)
	daemon := derr == nil
	var local *localLogin
	if !daemon {
		if st, _ := readState(s.paths(p.Name).State); st.SignedOut {
			fmt.Fprintln(stderr, "cloudferry login: this pair is signed out; only the running cloudferry can sign it in again. Start it with `cloudferry run` or `cloudferry service install`")
			return 1
		}
		lock, err := lockPair(s.env.Dirs.Runtime, p.Name, "login")
		if err != nil {
			fmt.Fprintf(stderr, "cloudferry login: %v\n", err)
			return 1
		}
		defer lock.Release()
		if local, err = newLocalLogin(s, p, pr); err != nil {
			fmt.Fprintf(stderr, "cloudferry login: %v\n", err)
			return 1
		}
	}

	if pr.AuthFlow() == provider.AuthBrowser {
		if daemon {
			err = daemonBrowserLogin(ctx, cl, p.Name, stdout)
		} else {
			err = local.browser(ctx, stdout)
		}
	} else {
		in := bufio.NewReader(stdin)
		id, pw, ask, aerr := askAppleID(in, p.Name, stdout)
		switch {
		case aerr != nil:
			err = aerr
		case daemon:
			err = daemonAppleLogin(cl, p.Name, id, pw, ask)
		default:
			err = local.apple(ctx, id, pw, ask)
		}
	}
	if err != nil {
		var lf *loginFailure
		var ae *api.APIError
		if errors.As(err, &lf) || errors.As(err, &ae) {
			fmt.Fprintf(stderr, "cloudferry login: %v\n", err)
		} else {
			fmt.Fprintf(stderr, "cloudferry login: sign-in did not finish: %v\nNothing was synced or deleted.\n", err)
		}
		return 1
	}
	if daemon {
		fmt.Fprintf(stdout, "\nSigned in. Pair %s continues; with a different account each folder needs a new check first.\n", p.Name)
		return 0
	}
	local.done(stdout)
	return 0
}

// askAppleID reads the Apple ID and password and returns how to ask rclone's questions.
func askAppleID(in *bufio.Reader, pair string, stdout io.Writer) (id, pw string, ask func(loginQuestion) (string, error), err error) {
	fmt.Fprintf(stdout, "Signing in to iCloud for pair %s. Use your regular Apple ID password (app-specific passwords do not work).\n", pair)
	fmt.Fprint(stdout, "Apple ID: ")
	id, rerr := in.ReadString('\n')
	if id = strings.TrimSpace(id); rerr != nil && id == "" {
		return "", "", nil, errors.New("no Apple ID given")
	}
	if pw, err = readSecret("Password: "); err == nil && pw == "" {
		err = errors.New("empty password")
	}
	ask = func(q loginQuestion) (string, error) {
		if q.Error != "" {
			fmt.Fprintf(stdout, "\n%s\n", q.Error)
		}
		fmt.Fprintf(stdout, "\n%s\n", strings.TrimSpace(q.Help))
		var a string
		var err error
		if q.Secret {
			a, err = readSecret("> ")
		} else {
			fmt.Fprint(stdout, "> ")
			a, err = in.ReadString('\n')
			a = strings.TrimSpace(a)
			if err != nil && a == "" {
				return "", errors.New("no answer given")
			}
		}
		if a == "" {
			a = q.Default
		}
		return a, err
	}
	return id, pw, ask, err
}

func daemonAppleLogin(cl *api.Client, pair, id, pw string, ask func(loginQuestion) (string, error)) error {
	st, err := cl.LoginStart(pair, api.LoginStartRequest{AppleID: id, Password: pw})
	for n := 0; err == nil && !st.Done; n++ {
		if n >= maxLoginQuestions || st.Question == nil {
			return errors.New("the sign-in asked too many questions")
		}
		q := loginQuestion{Name: st.Question.Name, Help: st.Question.Help, Secret: st.Question.Secret, Default: st.Question.Default, Error: st.Error, ErrorCode: st.ErrorCode}
		var ans string
		if ans, err = ask(q); err == nil {
			st, err = cl.LoginContinue(pair, api.LoginContinueRequest{State: st.State, Answer: ans})
		}
	}
	return err
}

func printSignInPage(w io.Writer, url string) {
	fmt.Fprintf(w, "Open this page in a browser on this computer to sign in:\n\n  %s\n\nWaiting (Ctrl+C cancels)...\n", url)
}

// daemonBrowserLogin waits for the daemon's browser sign-in; Ctrl+C cancels it.
func daemonBrowserLogin(ctx context.Context, cl *api.Client, pair string, stdout io.Writer) error {
	errc := make(chan error, 1)
	go func() {
		st, err := cl.LoginStart(pair, api.LoginStartRequest{})
		for shown := ""; err == nil && !st.Done && ctx.Err() == nil; {
			if st.BrowserURL != "" && st.BrowserURL != shown {
				shown = st.BrowserURL
				printSignInPage(stdout, shown)
			}
			st, err = cl.LoginContinue(pair, api.LoginContinueRequest{State: browserState})
		}
		errc <- err
	}()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		_, _ = cl.LoginCancel(pair)
		return browserFailure(codeCancelled, "")
	}
}

// localLogin is a sign-in without a daemon; the caller holds the pair lock.
type localLogin struct {
	s     *setup
	p     config.Pair
	pr    provider.Provider
	pp    pairPaths
	o     loginOpts
	st    pairState
	notes []string
}

func newLocalLogin(s *setup, p config.Pair, pr provider.Provider) (*localLogin, error) {
	rpath, err := resolveRclone(s.cfg.Daemon.RclonePath)
	if err != nil {
		return nil, err
	}
	cfgFile := s.cfg.Daemon.RcloneConfig
	if err := os.MkdirAll(filepath.Dir(cfgFile), 0o700); err != nil {
		return nil, err
	}
	crypt, err := newCrypt(rpath, cfgFile)
	if err != nil {
		return nil, err
	}
	pp := s.paths(p.Name)
	st, err := readState(pp.State)
	if err != nil {
		return nil, err
	}
	return &localLogin{s: s, p: p, pr: pr, pp: pp, st: st,
		o: loginOpts{Rclone: rpath, Config: cfgFile, Remote: p.Remote, Crypt: crypt}}, nil
}

func (l *localLogin) previous(ctx context.Context) (string, error) {
	if prev := l.st.previousAccount(); prev != "" {
		return prev, nil
	}
	return l.o.configAccount(ctx, l.pr.Name())
}

// hold persists the mark that stops syncing if the account may change.
func (l *localLogin) hold(prev, now string) error {
	if prev != "" {
		l.st.AccountID = prev
	}
	if (now == "" || prev != now) && hasRecords(l.pp.WorkDir, l.st.Linked) {
		l.st.hold(prev)
	}
	return writeState(l.pp.State, l.st)
}

// release is releaseHold without a daemon.
func (l *localLogin) release(ctx context.Context, want, keep string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	if now, err := l.o.configAccount(ctx, l.pr.Name()); err == nil && now == want && l.st.Unchecked {
		l.st.Unchecked, l.st.AccountID = false, keep
		_ = writeState(l.pp.State, l.st)
	}
}

// checked deals with the records of another account and records the sign-in.
func (l *localLogin) checked(prev, now string) error {
	if prev == "" || prev != now {
		was, relink, err := resetRecords(l.pp.WorkDir)
		if err != nil {
			return fmt.Errorf("signed in, but the folders could not be reset for the new account, so syncing stays stopped: %w", err)
		}
		if relink && l.st.Linked {
			l.st.Linked = false
			l.notes = append(l.notes, fmt.Sprintf("This is a new sign-in, so run \"cloudferry link %s\" to set the pair up again.", l.p.Name))
		}
		if len(was) > 0 {
			l.notes = append(l.notes, "This is another account, so the folders were switched off. Start CloudFerry and switch them on again.")
		}
	}
	l.st.signedInAs(now)
	return writeState(l.pp.State, l.st)
}

func (l *localLogin) apple(ctx context.Context, id, pw string, ask func(loginQuestion) (string, error)) error {
	prev, err := l.previous(ctx)
	if err != nil {
		return err
	}
	now := accountID(l.pr.Name(), id)
	if refuseAccount(l.pp.WorkDir, prev, now) {
		return &loginFailure{Code: codeAccount, Msg: wholeOtherAccount + ". Nothing was changed."}
	}
	if err := l.hold(prev, now); err != nil {
		return err
	}
	o := l.o
	o.AppleID, o.Password, o.Scrub, o.Ask = id, pw, []string{pw}, ask
	err = runLogin(ctx, o)
	if chErr := os.Chmod(o.Config, 0o600); chErr != nil && !errors.Is(chErr, os.ErrNotExist) && err == nil {
		err = chErr
	}
	if err != nil {
		l.release(ctx, l.st.AccountID, l.st.AccountID) // an unknown account stays held
		return err
	}
	return l.checked(prev, now)
}

func (l *localLogin) browser(ctx context.Context, stdout io.Writer) error {
	// Read first: a locked keyring must not leave the pair held.
	cur, err := l.o.configAccount(ctx, l.pr.Name())
	if err != nil {
		return err
	}
	before := l.st
	prev := before.previousAccount()
	if prev == "" {
		prev = cur
	}
	if err := l.hold(prev, ""); err != nil {
		return err
	}
	var logins browserLogins
	job, err := logins.Start(ctx, browserRequest{Pair: l.p.Name, Provider: l.pr, Opts: l.o,
		Check: func(r browserResult) error {
			was := prev
			if was == "" {
				was = accountID(l.pr.Name(), r.PrevAccount)
			}
			now := accountID(l.pr.Name(), r.Account)
			if refuseAccount(l.pp.WorkDir, was, now) {
				return &loginFailure{Code: codeAccount, Msg: wholeOtherAccount + ". Nothing was changed."}
			}
			return l.checked(was, now)
		}})
	if err != nil {
		return err
	}
	want, keep := releaseTarget(l.st, before, cur)
	job.WaitURL(context.Background()) // ends with the job, which ctx cancels
	if u := job.URL(); u != "" {
		printSignInPage(stdout, u)
	}
	_, _, err = job.Wait(context.Background())
	if err != nil {
		l.release(ctx, want, keep)
	}
	return err
}

func (l *localLogin) done(stdout io.Writer) {
	fmt.Fprintf(stdout, "\nSigned in. The sign-in is stored in %s (mode 0600, not encrypted yet).\n", l.o.Config)
	for _, n := range l.notes {
		fmt.Fprintln(stdout, n)
	}
	switch {
	case !l.st.Linked:
		fmt.Fprintf(stdout, "Next step: run \"cloudferry link %s\".\n", l.p.Name)
	default:
		fmt.Fprintf(stdout, "CloudFerry is not running. Start it (\"cloudferry run\") or run \"cloudferry sync %s\".\n", l.p.Name)
	}
}
