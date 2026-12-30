package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

// The browser sign-in (FR-43): rclone runs the OAuth flow and serves it on
// 127.0.0.1:53682; CloudFerry only passes the page address on and answers
// rclone's questions. No token is ever in an argument list or a log.

const (
	browserLoginTimeout = 10 * time.Minute
	maxBrowserQuestions = 8
)

// authURLRe is the only address ever taken from rclone's output.
var authURLRe = regexp.MustCompile(`^http://127\.0\.0\.1:53682/auth\?state=[A-Za-z0-9_-]+$`)

// errNotPutBack marks a failed sign-in after which the config may still hold the
// new one. The pair must stay held: with an unknown account nothing could tell.
var errNotPutBack = errors.New("the sign-in stays stopped")

// browserRequest describes one browser sign-in.
type browserRequest struct {
	Pair     string
	Provider provider.Provider
	// Opts needs Rclone, Config, Remote and Crypt.
	Opts loginOpts
	// Idle runs the rclone part while nothing syncs the pair (syncer.RunIdle);
	// nil runs it directly.
	Idle func(ctx context.Context, fn func() error) error
	// Check may refuse the new account: its error ends the sign-in and the
	// previous sign-in is put back. It runs inside Idle.
	Check func(browserResult) error
	// Finish records a successful sign-in. It runs after Idle, before the job
	// counts as done; its error is the job's error.
	Finish func(browserResult) error
}

// browserResult is the account (the provider's AccountKey value) before and
// after a sign-in; PrevAccount is "" if unknown.
type browserResult struct{ PrevAccount, Account string }

// browserJob is one running or finished browser sign-in.
type browserJob struct {
	Pair    string
	cancel  context.CancelCauseFunc
	urlSet  chan struct{} // closed when url is known
	urlSent atomic.Bool   // the app got the address
	done    chan struct{} // closed when res and err are final

	once sync.Once
	url  string
	res  browserResult
	err  error
}

func (j *browserJob) setURL(u string) {
	j.once.Do(func() { j.url = u; close(j.urlSet) })
}

// URL is the page to open, "" while rclone has not named it.
func (j *browserJob) URL() string {
	select {
	case <-j.urlSet:
		return j.url
	default:
		return ""
	}
}

// WaitURL waits until the page address is known, the job has ended or ctx is done.
func (j *browserJob) WaitURL(ctx context.Context) {
	select {
	case <-j.urlSet:
	case <-j.done:
	case <-ctx.Done():
	}
}

// Wait waits until the job has ended or ctx is done. finished is false while
// it still runs; err is the job's error (a *loginFailure for rclone's part).
func (j *browserJob) Wait(ctx context.Context) (res browserResult, finished bool, err error) {
	select {
	case <-j.done:
		return j.res, true, j.err
	case <-ctx.Done():
		return browserResult{}, false, nil
	}
}

func (j *browserJob) running() bool {
	select {
	case <-j.done:
		return false
	default:
		return true
	}
}

var errBrowserCancelled = errors.New("browser sign-in cancelled")

// Cancel stops the sign-in and waits until rclone has ended.
func (j *browserJob) Cancel() {
	j.cancel(errBrowserCancelled)
	<-j.done
}

// browserLogins holds the one browser sign-in of a process (rclone's port is
// fixed). The zero value is ready.
type browserLogins struct {
	timeout time.Duration // 0 means browserLoginTimeout

	mu  sync.Mutex
	job *browserJob
}

// Job is the pair's running or last finished sign-in, nil if it has none.
func (b *browserLogins) Job(pair string) *browserJob {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.job != nil && b.job.Pair == pair {
		return b.job
	}
	return nil
}

// running is the sign-in that has not ended, nil if there is none.
func (b *browserLogins) running() *browserJob {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.job != nil && b.job.running() {
		return b.job
	}
	return nil
}

// stop cancels the running sign-in and waits for it.
func (b *browserLogins) stop() {
	if j := b.running(); j != nil {
		j.Cancel()
	}
}

// Start begins a sign-in in the background; parent is the daemon's lifetime,
// not a request's. The running sign-in of the same pair is returned as it is;
// one of another pair is a conflict.
func (b *browserLogins) Start(parent context.Context, req browserRequest) (*browserJob, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.job != nil && b.job.running() {
		if b.job.Pair == req.Pair {
			return b.job, nil
		}
		return nil, conflictErr("a sign-in for %s is still open in the browser; finish or cancel it first", b.job.Pair)
	}
	timeout := b.timeout
	if timeout == 0 {
		timeout = browserLoginTimeout
	}
	cctx, cancel := context.WithCancelCause(parent)
	j := &browserJob{Pair: req.Pair, cancel: cancel, urlSet: make(chan struct{}), done: make(chan struct{})}
	b.job = j
	go func() {
		ctx, stop := context.WithTimeout(cctx, timeout)
		defer func() { stop(); cancel(nil); close(j.done) }()
		j.res, j.err = req.run(ctx, j.setURL)
	}()
	return j, nil
}

func (req browserRequest) run(ctx context.Context, onURL func(string)) (res browserResult, err error) {
	idle := req.Idle
	if idle == nil {
		idle = func(_ context.Context, fn func() error) error { return fn() }
	}
	var serr error
	err = idle(ctx, func() error {
		res, serr = req.signIn(ctx, onURL)
		return serr
	})
	if serr != nil {
		err = serr
	}
	if err != nil {
		switch {
		case errors.Is(err, errNotPutBack): // the caller must still see it
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return res, browserFailure(req.Provider.Name(), codeBrowserTimeout, err.Error())
		case ctx.Err() != nil:
			return res, browserFailure(req.Provider.Name(), codeCancelled, err.Error())
		}
		return res, err
	}
	if req.Finish != nil {
		err = req.Finish(res)
	}
	return res, err
}

// signIn runs rclone's questions. On any failure the remote's section of the
// config is put back as it was, so a working sign-in is never lost. A Google
// account may stay unknown (""); every other sign-in must name its drive.
func (req browserRequest) signIn(ctx context.Context, onURL func(string)) (res browserResult, err error) {
	o := req.Opts
	var before []string
	if err := o.withPlainConfig(ctx, func() (e error) { before, e = readSection(o.Config, o.Remote); return e }); err != nil {
		return res, err
	}
	res.PrevAccount = sectionValue(before, req.Provider.AccountKey())
	google := req.Provider.Name() == "gdrive"
	id, secret := ownKeyOf(before)
	if google && id == "" {
		return res, googleKeyRequired()
	}
	defer func() {
		if err == nil {
			return
		}
		var lf *loginFailure
		if google && errors.As(err, &lf) { // rclone's text goes to the log and the history
			lf.Raw = scrubSecrets(lf.Raw, secret, id)
		}
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		if rerr := o.withPlainConfig(rctx, func() error { return writeSection(o.Config, o.Remote, before) }); rerr != nil {
			if google {
				err = req.notPutBack(ctx, err, rerr)
			} else {
				err = fmt.Errorf("%w (and the previous sign-in could not be put back: %v)", err, rerr)
			}
		}
	}()

	if google {
		if err := req.keepOwnKey(ctx, before); err != nil {
			return res, err
		}
	}
	if err := req.answerQuestions(ctx, onURL); err != nil {
		return res, err
	}
	if google {
		if err := req.finishGdrive(ctx); err != nil {
			return res, err
		}
	}
	err = o.withPlainConfig(ctx, func() error {
		now, err := readSection(o.Config, o.Remote)
		if err != nil {
			return err
		}
		res.Account = sectionValue(now, req.Provider.AccountKey())
		if (res.Account == "" && !google) || sectionValue(now, "token") == "" {
			return classifyBrowser(req.Provider.Name(), "the sign-in left no token or drive")
		}
		return nil
	})
	if err == nil && req.Check != nil {
		err = req.Check(res)
	}
	return res, err
}

// notPutBack is the failure of a Google sign-in (cause) after which the
// previous sign-in could not be restored (rerr). It keeps the cause's code and
// its message for the user, except that something did change. It is
// errNotPutBack.
func (req browserRequest) notPutBack(ctx context.Context, cause, rerr error) error {
	code, msg, raw := codeOther, "The sign-in did not finish.", cause.Error()
	var lf *loginFailure
	switch {
	case errors.As(cause, &lf):
		code, msg, raw = lf.Code, strings.ReplaceAll(lf.Msg, " Nothing was changed.", ""), lf.Raw
	case errors.Is(ctx.Err(), context.DeadlineExceeded): // arrives as a plain context error
		code = codeBrowserTimeout
	case ctx.Err() != nil:
		code = codeCancelled
	}
	reason := scrubTokens(rerr.Error())
	slog.Warn("cannot put the previous sign-in back", "pair", req.Pair, "error", reason)
	return &loginFailure{Code: code, notPutBack: true, Raw: scrubTokens(raw) + "; the previous sign-in could not be put back: " + reason,
		Msg: msg + " Your previous sign-in could not be restored. Syncing stays stopped. Sign in again."}
}

// answerQuestions starts rclone's configuration and answers until it is done.
// A Google section is updated: "create" would drop the user's own key.
func (req browserRequest) answerQuestions(ctx context.Context, onURL func(string)) error {
	o := req.Opts
	start := []string{"config", "create", o.Remote, req.Provider.BackendType()}
	if req.Provider.Name() == "gdrive" {
		start = append([]string{"config", "update", o.Remote}, driveSettings...)
	}
	start = append(start, "--non-interactive")
	st, err := o.browserStep(ctx, req.Provider.Name(), onURL, start...)
	for n := 0; err == nil && (st.State != "" || st.Error != ""); n++ {
		if st.Error != "" || st.Option == nil || n >= maxBrowserQuestions {
			return classifyStep(req.Provider.Name(), "rclone did not finish: "+st.Error)
		}
		var answer string
		var extra []string
		switch st.Option.Name {
		case "config_is_local":
			answer = "true"
			extra = []string{"config_auth_no_browser=true"} // the app or the user opens the page
		case "config_type":
			answer = req.Provider.BackendType() // the user's own drive, no SharePoint
		case "config_driveid":
			if st.Option.Default != nil {
				answer = fmt.Sprint(st.Option.Default)
			}
		case "config_drive_ok":
			answer = "true"
		case "config_shared_client_id": // rclone's own Google key, never used (D-077)
			return &loginFailure{Code: codeOther, Raw: "asked for the shared key although the section has a client_id",
				Msg: "The sign-in would not have used your own Google key, so CloudFerry stopped it. Nothing was changed."}
		case "config_change_team_drive":
			answer = "false" // My Drive only
		}
		if answer == "" {
			return classifyBrowser(req.Provider.Name(), "rclone asked an unexpected question: "+st.Option.Name)
		}
		args := []string{"config", "update", o.Remote, "--continue", "--state", st.State, "--result", answer, "--non-interactive"}
		st, err = o.browserStep(ctx, req.Provider.Name(), onURL, append(args, extra...)...)
	}
	return err
}

// cleanupTimeout bounds the work that must still happen after a cancel.
const cleanupTimeout = 30 * time.Second

// withPlainConfig runs fn with the own config decrypted and encrypts it again,
// as editConfig does.
func (o loginOpts) withPlainConfig(ctx context.Context, fn func() error) error {
	if _, err := o.openConfigForEdit(ctx); err != nil {
		return err
	}
	return o.thenEncrypt(ctx, fn)
}

// thenEncrypt runs fn on the config that was opened for an edit and encrypts it
// again, also when fn fails.
func (o loginOpts) thenEncrypt(ctx context.Context, fn func() error) error {
	err := fn()
	if cerr := os.Chmod(o.Config, 0o600); cerr != nil && !errors.Is(cerr, os.ErrNotExist) && err == nil {
		err = cerr
	}
	if o.Crypt != nil {
		ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout) // also when cancelled
		defer cancel()
		_, _ = o.Crypt.Ensure(ectx) // best effort: "not encrypted" is shown by status
	}
	return err
}

// urlWriter keeps rclone's stderr and reports the sign-in address in it.
type urlWriter struct {
	buf     bytes.Buffer
	scanned int
	onURL   func(string)
}

func (w *urlWriter) Write(p []byte) (int, error) {
	w.buf.Write(p)
	for {
		rest := w.buf.Bytes()[w.scanned:]
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			return len(p), nil
		}
		for _, f := range strings.Fields(string(rest[:i])) {
			if authURLRe.MatchString(f) {
				w.onURL(f)
			}
		}
		w.scanned += i + 1
	}
}

// browserStep is rcloneStep with stderr read while rclone runs, and the gentle
// stop of the sync runs.
func (o loginOpts) browserStep(ctx context.Context, cloud string, onURL func(string), args ...string) (loginStep, error) {
	pre := []string{"--config", o.Config}
	if o.Crypt != nil {
		pre = append(pre, "--password-command", o.Crypt.PassCmd)
	}
	cmd := exec.CommandContext(ctx, o.Rclone, append(pre, args...)...)
	cmd.Env = loginEnv(os.Environ())
	cmd.Cancel = func() error {
		if err := rclonecmd.Stop(cmd.Process); err != nil {
			return cmd.Process.Kill() // it cannot be asked
		}
		return nil
	}
	cmd.WaitDelay = 5 * time.Second
	var stdout bytes.Buffer
	stderr := &urlWriter{onURL: onURL}
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	err := rclonecmd.StartStoppable(cmd)
	if err == nil {
		err = cmd.Wait()
	}
	if err != nil {
		if ctx.Err() != nil {
			return loginStep{}, ctx.Err()
		}
		return loginStep{}, classifyStep(cloud, fmt.Sprintf("rclone failed (%v): %s", err, clip(stderr.buf.String(), 4000)))
	}
	var st loginStep
	out := bytes.TrimSpace(stdout.Bytes())
	if len(out) == 0 {
		return st, nil
	}
	if err := json.Unmarshal(out, &st); err != nil {
		return loginStep{}, classifyBrowser(cloud, "cannot understand rclone's answer: "+err.Error())
	}
	return st, nil
}

// sectionBounds finds section [name] in lines: the header's index (-1 if
// absent) and the index of the next header.
func sectionBounds(lines []string, name string) (start, end int) {
	start = -1
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if start < 0 {
			if t == "["+name+"]" {
				start = i
			}
		} else if strings.HasPrefix(t, "[") {
			return start, i
		}
	}
	return start, len(lines)
}

func configLines(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if s := strings.TrimRight(string(b), "\n"); s != "" {
		return strings.Split(s, "\n"), nil
	}
	return nil, nil
}

// readSection returns the key lines of section [name]; nil if there is none.
func readSection(path, name string) ([]string, error) {
	lines, err := configLines(path)
	start, end := sectionBounds(lines, name)
	if err != nil || start < 0 {
		return nil, err
	}
	out := []string{}
	for _, l := range lines[start+1 : end] {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out, nil
}

// writeSection replaces section [name] with these key lines, or removes it if
// section is nil. Other sections stay as they are.
func writeSection(path, name string, section []string) error {
	lines, err := configLines(path)
	if err != nil {
		return err
	}
	start, end := sectionBounds(lines, name)
	if start < 0 {
		if section == nil {
			return nil
		}
		start, end = len(lines), len(lines)
	}
	out := append([]string{}, lines[:start]...)
	if section != nil {
		out = append(append(append(out, "["+name+"]"), section...), "")
	}
	out = append(out, lines[end:]...)
	return writeFileAtomic(path, []byte(strings.Join(out, "\n")+"\n"))
}

func sectionValue(section []string, key string) string {
	for _, l := range section {
		if k, v, ok := strings.Cut(l, "="); ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
