package main

// Signing in through the daemon API: the Apple ID flow, the browser flow and
// what every successful sign-in ends with (FR-43, FR-44).

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/history"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

const (
	browserState    = "browser"
	browserURLWait  = 20 * time.Second
	browserPollWait = 50 * time.Second
)

// LoginStart signs in with the Apple ID and password, or starts the browser
// sign-in. The password goes only to `rclone obscure -` on stdin and,
// obscured, into CloudFerry's own rclone config; it is not logged and not kept.
func (b *daemonBackend) LoginStart(ctx context.Context, name string, req api.LoginStartRequest) (api.LoginStep, error) {
	d, o, err := b.loginTarget(name)
	if err != nil {
		return api.LoginStep{}, err
	}
	pr, _ := provider.Get(d.pairSnap().Provider)
	id, pw := strings.TrimSpace(req.AppleID), req.Password
	req.Password = ""
	if pr.AuthFlow() == provider.AuthBrowser {
		if id != "" || pw != "" {
			return api.LoginStep{}, badRequest("pair %s signs in to %s in the browser; it takes no Apple ID or password", name, pr.Label())
		}
		return b.browserStart(ctx, d, o, pr)
	}
	if id == "" || pw == "" {
		return api.LoginStep{}, badRequest("the Apple ID and the password are required")
	}
	if hasControl(id) || hasControl(pw) {
		return api.LoginStep{}, badRequest("the Apple ID and the password must not contain control characters")
	}
	if err := b.browserBusy(); err != nil {
		return api.LoginStep{}, err
	}
	d.signingIn.Store(true)
	defer d.signingIn.Store(false)
	if err := b.beginAccount(ctx, d, o, accountID(pr.Name(), id)); err != nil {
		return api.LoginStep{}, b.signInError(d, err)
	}
	o.AppleID, o.Password, o.Scrub = id, pw, []string{pw}
	b.onb.loginMu.Lock() // never held while waiting for a pair to be idle
	res, err := o.begin(ctx)
	b.onb.loginMu.Unlock()
	return b.loginAnswer(ctx, d, o, res, err, pw)
}

// beginAccount runs before the config is changed for a sign-in whose account
// (now) is known. A sign-in with the same account changes nothing here; with
// another one the pair is held until the records are dealt with.
func (b *daemonBackend) beginAccount(ctx context.Context, d *pairDaemon, o loginOpts, now string) error {
	d.sw.mu.Lock()
	prev, linked := d.sw.st.previousAccount(), d.sw.st.Linked
	d.sw.mu.Unlock()
	if prev == "" {
		var err error
		b.onb.loginMu.Lock()
		prev, err = o.configAccount(ctx, d.pairSnap().Provider)
		b.onb.loginMu.Unlock()
		if err != nil {
			return err
		}
	}
	if refuseAccount(d.workDir, prev, now) {
		return badRequest("%s", wholeOtherAccount)
	}
	held := prev != now && hasRecords(d.workDir, linked)
	d.sw.mu.Lock()
	d.sw.st.LoginID = now
	if prev != "" {
		d.sw.st.AccountID = prev
	}
	if held {
		d.sw.st.hold(prev)
	}
	err := d.sw.write(d.s.Status())
	d.sw.mu.Unlock()
	if err != nil || !held {
		return err
	}
	d.s.Pause()
	if err := b.stopJobs(ctx, d); err != nil {
		return err
	}
	return d.s.RunIdle(ctx, func() error { return nil }) // a running sync ends with the old sign-in
}

// releaseHold lets the pair sync again after a sign-in that failed and left
// the config with the account want, and stores keep as the records' account.
// The caller holds loginMu.
func (b *daemonBackend) releaseHold(d *pairDaemon, o loginOpts, want, keep string) {
	d.sw.mu.Lock()
	held := d.sw.st.Unchecked
	d.sw.mu.Unlock()
	if !held {
		return
	}
	// Also at shutdown, when onb.ctx is already cancelled.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(b.onb.ctx), cleanupTimeout)
	defer cancel()
	now, err := o.configAccount(ctx, d.pairSnap().Provider)
	if err != nil || now != want {
		return // fail closed
	}
	d.sw.mu.Lock()
	d.sw.st.Unchecked, d.sw.st.AccountID = false, keep
	resume := !d.sw.st.Paused && !d.sw.st.SignedOut
	_ = d.sw.write(d.s.Status())
	d.sw.mu.Unlock()
	if resume {
		d.s.Resume()
	}
}

// resetPair moves the records aside for another account. The caller holds the
// pair idle (RunIdle).
func (b *daemonBackend) resetPair(d *pairDaemon) (was []string, err error) {
	d.jobs.cancelAll() // queued transfers belong to the previous account
	was, relink, err := resetRecords(d.workDir)
	if err == nil && relink {
		d.sw.mu.Lock()
		linked := d.sw.st.Linked
		d.sw.st.Linked, d.sw.st.LinkedAt = false, time.Time{}
		d.sw.mu.Unlock()
		if linked {
			err = d.s.SetUnlinked()
		}
	}
	if err != nil {
		d.sw.mu.Lock()
		d.sw.st.Unchecked = true
		_ = d.sw.write(d.s.Status())
		d.sw.mu.Unlock()
		d.s.Pause()
		return was, fmt.Errorf("signed in, but the folders could not be reset for the new account, so syncing stays stopped: %w", err)
	}
	return was, nil
}

// recordSignIn writes the checked sign-in to the state file. It reports
// whether the pair was stopped by a sign-out or an unchecked account.
func (d *pairDaemon) recordSignIn(now string) (stopped bool) {
	d.sw.mu.Lock()
	defer d.sw.mu.Unlock()
	stopped = d.sw.st.SignedOut || d.sw.st.Unchecked
	d.sw.st.signedInAs(now)
	d.sw.signOutNote = ""
	_ = d.sw.write(d.s.Status()) // logs its own failure; the old file keeps the pair stopped
	return stopped
}

// resumeSignedIn runs after recordSignIn: it starts the pair again and queues
// a new check for every folder that was switched off for another account.
func (b *daemonBackend) resumeSignedIn(d *pairDaemon, was []string, reset, stopped bool) {
	if reset {
		d.dirs.bump()
		if d.homes != nil && d.hw != nil {
			d.homesChanged()
		}
	}
	d.sw.mu.Lock()
	paused, linked := d.sw.st.Paused, d.sw.st.Linked
	d.sw.mu.Unlock()
	if !paused {
		d.s.Resume()
	}
	name := d.pair.Name
	if d.pair.HomeMode {
		for _, key := range was {
			_, pr, m, _, err := b.foldersTarget(name)
			if err == nil {
				err = b.queueCheck(b.onb.ctx, d, pr, m, key, api.CheckRequest{})
			}
			if err != nil {
				b.onb.log.Warn("cannot queue the new check", "pair", name, "folder", key, "error", err.Error())
			}
		}
	}
	if stopped || len(was) > 0 {
		b.publishState(d)
	}
	if linked {
		_ = b.SyncNow(name) // paused: stays paused
	}
}

// completeSignIn is the account check of a finished Apple ID sign-in.
func (b *daemonBackend) completeSignIn(d *pairDaemon) error {
	d.sw.mu.Lock()
	prev, now := d.sw.st.previousAccount(), d.sw.st.LoginID
	d.sw.mu.Unlock()
	same := prev != "" && prev == now
	var was []string
	if !same {
		var rerr error
		if err := d.s.RunIdle(b.onb.ctx, func() error { was, rerr = b.resetPair(d); return nil }); err != nil {
			return err
		}
		if rerr != nil {
			return rerr
		}
	}
	b.resumeSignedIn(d, was, !same, d.recordSignIn(now))
	return nil
}

// loginFailed logs a failed sign-in and returns the API error for it.
func (b *daemonBackend) loginFailed(d *pairDaemon, err error, secret string) error {
	var lf *loginFailure
	if !errors.As(err, &lf) {
		raw := scrubSecrets(err.Error(), secret)
		lf = &loginFailure{Code: codeOther, Raw: raw,
			Msg: "Sign-in did not finish: " + strings.TrimRight(firstErrorLine(raw), ".") + ". Nothing was changed."}
	}
	raw := scrubSecrets(lf.Raw, secret)
	b.onb.log.Warn("sign-in failed", "pair", d.pair.Name, "code", lf.Code, "rclone", raw)
	if b.onb.sink != nil {
		b.onb.sink.store(history.Entry{Time: time.Now(), Pair: d.pair.Name, Kind: history.KindError, Op: "login", Message: clip(raw, 2000)})
	}
	status := map[string]int{codeBrowserTimeout: http.StatusInternalServerError, codeBrowserDenied: http.StatusBadRequest,
		codePortBusy: http.StatusConflict, codeCancelled: http.StatusConflict,
		codeGoogleKeyRequired: http.StatusBadRequest, codeGoogleKeyRefused: http.StatusBadRequest}[lf.Code]
	switch {
	case status != 0:
		return &api.APIError{HTTPStatus: status, Code: lf.Code, Message: lf.Msg}
	case lf.fixable():
		return badRequest("%s", lf.Msg)
	}
	return errors.New(lf.Msg)
}

// loginAnswer turns a result of the Apple ID flow into the API answer.
func (b *daemonBackend) loginAnswer(ctx context.Context, d *pairDaemon, o loginOpts, res loginResult, err error, secret string) (api.LoginStep, error) {
	release := func() {
		b.onb.loginMu.Lock()
		defer b.onb.loginMu.Unlock()
		d.sw.mu.Lock()
		prev := d.sw.st.AccountID
		d.sw.mu.Unlock()
		b.releaseHold(d, o, prev, prev) // an unknown account stays held
	}
	if errors.Is(err, engine.ErrKeyLocked) {
		release()
		return api.LoginStep{}, b.signInError(d, err)
	}
	if chErr := os.Chmod(o.Config, 0o600); chErr != nil && !errors.Is(chErr, os.ErrNotExist) && err == nil {
		err = chErr
	}
	if err != nil {
		release()
		return api.LoginStep{}, b.loginFailed(d, err, secret)
	}
	if !res.Done {
		q := res.Question
		return api.LoginStep{State: res.State, Error: q.Error, ErrorCode: q.ErrorCode,
			Question: &api.LoginQuestion{Name: q.Name, Help: strings.TrimSpace(q.Help), Secret: q.Secret, Default: q.Default}}, nil
	}
	b.signInWorks(d) // before checks are queued, which may flag the pair again
	if err := b.completeSignIn(d); err != nil {
		return api.LoginStep{}, err
	}
	return api.LoginStep{Done: true}, nil
}

// LoginContinue answers rclone's question (the 2FA code), or waits for the
// browser sign-in.
func (b *daemonBackend) LoginContinue(ctx context.Context, name string, req api.LoginContinueRequest) (api.LoginStep, error) {
	d, o, err := b.loginTarget(name)
	if err != nil {
		return api.LoginStep{}, err
	}
	if pr, _ := provider.Get(d.pairSnap().Provider); pr.AuthFlow() == provider.AuthBrowser {
		job := b.logins.Job(name)
		if req.State != browserState || job == nil {
			return api.LoginStep{}, conflictErr("no browser sign-in is open for %s; start it again", name)
		}
		wctx, cancel := context.WithTimeout(ctx, browserPollWait)
		defer cancel()
		return b.browserAnswer(wctx, d, job)
	}
	if req.State == "" {
		return api.LoginStep{}, badRequest("state is required")
	}
	if err := b.browserBusy(); err != nil {
		return api.LoginStep{}, err
	}
	d.signingIn.Store(true)
	defer d.signingIn.Store(false)
	b.onb.loginMu.Lock()
	res, err := o.next(ctx, req.State, req.Answer)
	b.onb.loginMu.Unlock()
	return b.loginAnswer(ctx, d, o, res, err, "")
}

// browserBusy refuses a change of the own config while a browser sign-in runs.
func (b *daemonBackend) browserBusy() error {
	if j := b.logins.running(); j != nil {
		return conflictErr("a sign-in for %s is still open in the browser; finish or cancel it first", j.Pair)
	}
	return nil
}

func (b *daemonBackend) cancelBrowser(name string) {
	if j := b.logins.Job(name); j != nil && j.running() {
		j.Cancel()
	}
}

// LoginCancel stops the pair's browser sign-in; the previous sign-in stays.
func (b *daemonBackend) LoginCancel(_ context.Context, name string) (api.Pair, error) {
	d, err := b.lookup(name)
	if err != nil {
		return api.Pair{}, err
	}
	b.cancelBrowser(name)
	return b.pair(d), nil
}

func (b *daemonBackend) browserStart(ctx context.Context, d *pairDaemon, o loginOpts, pr provider.Provider) (api.LoginStep, error) {
	job, err := b.logins.Start(b.onb.ctx, b.browserRequest(d, o, pr))
	if err != nil {
		return api.LoginStep{}, err
	}
	wctx, cancel := context.WithTimeout(ctx, browserURLWait)
	defer cancel()
	job.WaitURL(wctx) // no page yet (a long sync is still ending): the next poll brings it
	now, stop := context.WithCancel(ctx)
	stop() // only look: a finished job answers, a running one is "waiting"
	return b.browserAnswer(now, d, job)
}

func (b *daemonBackend) browserAnswer(ctx context.Context, d *pairDaemon, job *browserJob) (api.LoginStep, error) {
	if job.running() {
		var urlSet <-chan struct{} // nil once an answer carried the address
		if !job.urlSent.Load() {
			urlSet = job.urlSet
		}
		select {
		case <-job.done:
		case <-urlSet:
			return job.waiting(), nil
		case <-ctx.Done():
			return job.waiting(), nil
		}
	}
	if err := job.err; err != nil {
		if authFailureOf(err) != nil {
			return api.LoginStep{}, b.signInError(d, err)
		}
		return api.LoginStep{}, b.loginFailed(d, err, "")
	}
	return api.LoginStep{Done: true}, nil
}

// waiting is the answer while the browser sign-in runs.
func (j *browserJob) waiting() api.LoginStep {
	u := j.URL()
	if u != "" {
		j.urlSent.Store(true)
	}
	return api.LoginStep{State: browserState, Waiting: true, BrowserURL: u}
}

// browserRequest is the daemon's browser sign-in. Everything that decides
// whether the pair may sync happens inside Idle, so there is no gap in which a
// sync could use the new account with the old records.
func (b *daemonBackend) browserRequest(d *pairDaemon, o loginOpts, pr provider.Provider) browserRequest {
	var was []string
	var reset, stopped bool
	return browserRequest{Pair: d.pair.Name, Provider: pr, Opts: o,
		Idle: func(ctx context.Context, fn func() error) error {
			// A sign-in without the own Google key cancels no check or first sync
			// (holdForBrowser refuses it when there is none to cancel).
			if pr.Name() == "gdrive" && len(d.jobKeys()) > 0 {
				if err := whileIdle(ctx, d, func() error {
					b.onb.loginMu.Lock()
					defer b.onb.loginMu.Unlock()
					return o.requireGoogleKey(ctx, pr)
				}); err != nil {
					return err
				}
			}
			if err := b.stopJobs(ctx, d); err != nil {
				return err
			}
			var ferr error
			err := d.s.RunIdle(ctx, func() error {
				b.onb.loginMu.Lock()
				defer b.onb.loginMu.Unlock()
				d.signingIn.Store(true)
				defer d.signingIn.Store(false)
				var release func()
				if release, ferr = b.holdForBrowser(ctx, d, o, pr); ferr == nil {
					if ferr = fn(); ferr != nil && !errors.Is(ferr, errNotPutBack) {
						release()
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
			return ferr
		},
		Check: func(r browserResult) error {
			now := accountID(pr.Name(), r.Account)
			d.sw.mu.Lock()
			prev := d.sw.st.previousAccount()
			d.sw.mu.Unlock()
			if prev == "" {
				prev = accountID(pr.Name(), r.PrevAccount)
			}
			if refuseAccount(d.workDir, prev, now) {
				return &loginFailure{Code: codeAccount, Msg: wholeOtherAccount + ". Nothing was changed."}
			}
			if reset = prev == "" || prev != now; reset {
				var err error
				if was, err = b.resetPair(d); err != nil {
					return err
				}
			}
			stopped = d.recordSignIn(now)
			return nil
		},
		Finish: func(browserResult) error {
			b.signInWorks(d)
			b.resumeSignedIn(d, was, reset, stopped)
			return nil
		}}
}

// holdForBrowser marks the pair before rclone changes the config, so a crash
// cannot leave a new account syncing with the old records. release undoes the
// hold after a failed sign-in. A Google pair without an own key is refused
// here, before anything is changed.
func (b *daemonBackend) holdForBrowser(ctx context.Context, d *pairDaemon, o loginOpts, pr provider.Provider) (release func(), err error) {
	d.sw.mu.Lock()
	before := d.sw.st
	d.sw.mu.Unlock()
	prev := before.previousAccount()
	if err := o.requireGoogleKey(ctx, pr); err != nil {
		return nil, err
	}
	// Read first, also with a known account: a config that cannot be opened
	// (locked keyring) fails here and must not leave the pair held.
	cur, err := o.configAccount(ctx, pr.Name())
	if err != nil {
		return nil, err
	}
	if prev == "" {
		prev = cur
	}
	if !hasRecords(d.workDir, before.Linked) {
		return func() {}, nil
	}
	d.sw.mu.Lock()
	defer d.sw.mu.Unlock()
	d.sw.st.hold(prev)
	want, keep := releaseTarget(d.sw.st, before, cur)
	return func() { b.releaseHold(d, o, want, keep) }, d.sw.write(d.s.Status())
}
