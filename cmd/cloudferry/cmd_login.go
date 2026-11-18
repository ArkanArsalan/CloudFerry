package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
)

const loginSynopsis = "cloudferry login [--config file] <pair>"

// maxLoginQuestions stops a loop in which rclone keeps asking.
const maxLoginQuestions = 5

// loginQuestion is one question rclone asked in its non-interactive protocol.
type loginQuestion struct {
	Name      string
	Help      string
	Error     string // plain text shown together with the question (for example a wrong code)
	ErrorCode string // machine code of Error
	Secret    bool   // the answer must not be echoed
	Default   string
}

// loginStep is rclone's JSON answer to `config create/update --non-interactive`.
type loginStep struct {
	State  string
	Error  string
	Option *struct {
		Name       string
		Help       string
		Default    any
		IsPassword bool
	}
}

// loginOpts describes one login run against rclone.
type loginOpts struct {
	Rclone   string // absolute path to rclone
	Config   string // CloudFerry's own rclone config file
	Remote   string // cf-<pair>
	AppleID  string
	Password string // only ever handed to `rclone obscure -` on stdin
	// Ask shows one question and returns the answer.
	Ask func(loginQuestion) (string, error)
	// Crypt, when set, keeps the own config encrypted (FR-23c): rclone gets its
	// password command, and begin decrypts for the edit and encrypts again.
	Crypt *rclonecmd.ConfigCrypt
	// Scrub lists secrets (password, 2FA code) removed from any rclone text
	// that is kept or shown.
	Scrub []string
	// answering is set by next: a refusal then means a wrong 2FA code.
	answering bool
}

// loginEnv is the child environment: no RCLONE_* variable (one could point
// rclone at another config or carry a secret), only what rclone needs.
func loginEnv(parent []string) []string {
	var env []string
	for _, kv := range parent {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || strings.HasPrefix(strings.ToUpper(name), "RCLONE_") {
			continue
		}
		switch strings.ToUpper(name) {
		case "PATH", "HOME", "LANG", "TZ", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR":
			env = append(env, kv)
		default:
			if strings.HasPrefix(name, "XDG_") {
				env = append(env, kv)
			}
		}
	}
	return env
}

// rcloneStep runs rclone once with --config and the given arguments and
// parses its JSON answer. An empty answer with exit 0 counts as "done".
func (o loginOpts) rcloneStep(ctx context.Context, args ...string) (loginStep, error) {
	pre := []string{"--config", o.Config}
	if o.Crypt != nil {
		pre = append(pre, "--password-command", o.Crypt.PassCmd)
	}
	cmd := exec.CommandContext(ctx, o.Rclone, append(pre, args...)...)
	cmd.Env = loginEnv(os.Environ())
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return loginStep{}, ctx.Err()
		}
		raw := scrubSecrets(clip(stderr.String(), 4000), o.Scrub...)
		raw = fmt.Sprintf("rclone failed (%v): %s", err, raw)
		return loginStep{}, classifyLogin(raw, o.answering)
	}
	out := bytes.TrimSpace(stdout.Bytes())
	if len(out) == 0 {
		return loginStep{}, nil
	}
	var st loginStep
	if err := json.Unmarshal(out, &st); err != nil {
		return loginStep{}, fmt.Errorf("cannot understand rclone's answer: %v", err)
	}
	return st, nil
}

// obscure runs `rclone obscure -` with the plaintext on stdin (never in argv)
// and returns the obscured form from stdout.
func (o loginOpts) obscure(ctx context.Context, plain string) (string, error) {
	cmd := exec.CommandContext(ctx, o.Rclone, "obscure", "-")
	cmd.Env = loginEnv(os.Environ())
	cmd.Stdin = strings.NewReader(plain)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("rclone obscure failed (%v): %s", err, clip(stderr.String(), 400))
	}
	out := strings.TrimSpace(stdout.String())
	if out == "" {
		return "", errors.New("rclone obscure returned nothing")
	}
	return out, nil
}

// upsertRemote sets type, apple_id and password in section [name] of the
// rclone config file at path (created 0600 if missing), line-based, touching
// no other section. Other keys of the section (trust_token, cookies) are kept
// only if the apple_id is unchanged. The write is atomic (temp file + rename).
func upsertRemote(path, name, remoteType, appleID, obscured string) error {
	var lines []string
	if b, err := os.ReadFile(path); err == nil {
		lines = strings.Split(strings.TrimRight(string(b), "\n"), "\n")
		if len(lines) == 1 && lines[0] == "" {
			lines = nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	start, end := -1, len(lines)
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if start < 0 {
			if t == "["+name+"]" {
				start = i
			}
		} else if strings.HasPrefix(t, "[") {
			end = i
			break
		}
	}
	keyOf := func(l string) string {
		k, _, _ := strings.Cut(l, "=")
		return strings.TrimSpace(k)
	}
	set := []string{"type = " + remoteType, "apple_id = " + appleID, "password = " + obscured}
	var section []string
	if start >= 0 {
		oldID := ""
		for _, l := range lines[start+1 : end] {
			if keyOf(l) == "apple_id" {
				_, v, _ := strings.Cut(l, "=")
				oldID = strings.TrimSpace(v)
			}
		}
		keep := oldID == appleID
		for _, l := range lines[start+1 : end] {
			switch k := keyOf(l); {
			case k == "type" || k == "apple_id" || k == "password":
			case strings.TrimSpace(l) == "":
			case keep:
				section = append(section, l)
			}
		}
	}
	section = append(set, section...)
	var out []string
	if start >= 0 {
		out = append(out, lines[:start+1]...)
		out = append(out, section...)
		if end < len(lines) {
			out = append(out, "")
		}
		out = append(out, lines[end:]...)
	} else {
		out = append(out, lines...)
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, "["+name+"]")
		out = append(out, section...)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".rclone-conf-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(strings.Join(out, "\n") + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// loginResult is where the sign-in stands: done, or waiting for the answer to Question.
type loginResult struct {
	Done     bool
	State    string // rclone's state token to continue with
	Question *loginQuestion
}

// interpret turns one rclone answer into a loginResult or an error.
func interpret(step loginStep, answering bool, scrub ...string) (loginResult, error) {
	if step.State == "" {
		if step.Error != "" {
			f := classifyLogin(scrubSecrets(step.Error, scrub...), answering)
			if f.Code == codeOther {
				f.Code = codeBadPassword // rclone itself turned it down: the user can fix it
				f.Msg = codeMsgs[codeBadPassword]
				if answering {
					f.Code, f.Msg = codeBadCode, codeMsgs[codeBadCode]
				}
			}
			return loginResult{}, f
		}
		return loginResult{Done: true}, nil
	}
	if step.Option == nil {
		return loginResult{}, errors.New("rclone asked something CloudFerry does not understand (no question in its answer)")
	}
	q := loginQuestion{Name: step.Option.Name, Help: step.Option.Help, Secret: step.Option.IsPassword}
	if step.Error != "" {
		f := classifyLogin(scrubSecrets(step.Error, scrub...), true)
		q.Error, q.ErrorCode = f.Msg, f.Code
	}
	if step.Option.Default != nil {
		q.Default = fmt.Sprint(step.Option.Default)
	}
	return loginResult{State: step.State, Question: &q}, nil
}

// begin starts a sign-in without any secret in a process argument list (argv
// is readable by other local users through /proc):
//  1. `rclone obscure -` gets the password on stdin.
//  2. CloudFerry writes [cf-<pair>] (type, apple_id, obscured password) into
//     its own rclone config file itself.
//  3. `rclone config update <remote> apple_id=<id> --non-interactive` starts
//     rclone's state machine (the Apple ID is not a secret).
//
// o.Password is cleared; nothing keeps the password after begin returns.
func (o loginOpts) begin(ctx context.Context) (loginResult, error) {
	obscured, err := o.obscure(ctx, o.Password)
	o.Password = "" // plaintext not needed any more
	if err != nil {
		return loginResult{}, err
	}
	if err := o.editConfig(ctx, obscured); err != nil {
		return loginResult{}, err
	}
	obscured = ""
	step, err := o.rcloneStep(ctx, "config", "update", o.Remote, "apple_id="+o.AppleID, "--non-interactive")
	if err != nil {
		return loginResult{}, err
	}
	return interpret(step, false, o.Scrub...)
}

// editConfig writes the remote into the own config. An encrypted config is
// decrypted for the edit and encrypted again right after, even if the edit
// failed (Ensure reuses the stored key). A crash in between leaves a plain
// 0600 file, never a lost one; the daemon encrypts it again at its next start.
// If the config cannot be encrypted (no keyring) the sign-in goes on with the
// plain file.
func (o loginOpts) editConfig(ctx context.Context, obscured string) error {
	if o.Crypt != nil {
		if enc, _ := rclonecmd.ConfigIsEncrypted(o.Config); enc {
			if err := o.Crypt.Remove(ctx); err != nil {
				return fmt.Errorf("cannot open CloudFerry's encrypted rclone config (is the keyring unlocked?): %w", err)
			}
		}
	}
	err := upsertRemote(o.Config, o.Remote, "iclouddrive", o.AppleID, obscured)
	if o.Crypt != nil {
		_, _ = o.Crypt.Ensure(ctx) // best effort: "not encrypted" is shown by status
	}
	if err != nil {
		return fmt.Errorf("cannot write the rclone config: %w", err)
	}
	return nil
}

// next answers rclone's question (the 2FA code, a short-lived one-time code
// in --result; that exposure is accepted) and returns where the sign-in stands.
func (o loginOpts) next(ctx context.Context, state, answer string) (loginResult, error) {
	o.answering = true
	o.Scrub = append(append([]string(nil), o.Scrub...), answer)
	step, err := o.rcloneStep(ctx, "config", "update", o.Remote,
		"--continue", "--state", state, "--result", answer, "--non-interactive")
	if err != nil {
		return loginResult{}, err
	}
	return interpret(step, true, o.Scrub...)
}

// runLogin is the terminal sign-in: begin, then every question goes to o.Ask
// and back through next.
//
// UNVERIFIED against a real account: that step 3 with a pre-written password
// triggers the 2FA question. See docs/spikes/icloud-login.md.
func runLogin(ctx context.Context, o loginOpts) error {
	res, err := o.begin(ctx)
	for n := 0; ; n++ {
		if err != nil {
			return err
		}
		if res.Done {
			return nil
		}
		if n >= maxLoginQuestions {
			return fmt.Errorf("rclone asked %d questions in a row; giving up", maxLoginQuestions)
		}
		answer, aerr := o.Ask(*res.Question)
		if aerr != nil {
			return aerr
		}
		res, err = o.next(ctx, res.State, answer)
	}
}

// advancedLoginRefusal is the message for a pair that uses the user's own rclone remote.
func advancedLoginRefusal(p config.Pair) string {
	return fmt.Sprintf("pair %s uses your own rclone remote %s; renew it with `rclone config reconnect %s:`", p.Name, p.Remote, p.Remote)
}

// readSecret reads a line from the terminal without echo: it turns echo off
// with stty on /dev/tty and restores it with defer.
func readSecret(prompt string) (string, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", fmt.Errorf("cannot read a password without a terminal: %w", err)
	}
	defer tty.Close()
	fmt.Fprint(tty, prompt)
	off := exec.Command("stty", "-echo")
	off.Stdin = tty
	if err := off.Run(); err != nil {
		return "", fmt.Errorf("cannot turn off echo (stty): %w", err)
	}
	defer func() {
		on := exec.Command("stty", "echo")
		on.Stdin = tty
		_ = on.Run()
		fmt.Fprintln(tty)
	}()
	line, err := bufio.NewReader(tty).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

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
	if p.Provider != "icloud" {
		fmt.Fprintf(stderr, "cloudferry login: pair %s uses the %q provider; login only knows iCloud\n", p.Name, p.Provider)
		return 1
	}
	rpath, err := resolveRclone(s.cfg.Daemon.RclonePath)
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry login: %v\n", err)
		return 1
	}
	if err := os.MkdirAll(filepath.Dir(s.cfg.Daemon.RcloneConfig), 0o700); err != nil {
		fmt.Fprintf(stderr, "cloudferry login: %v\n", err)
		return 1
	}
	ctx, cancel := signalContext()
	defer cancel()

	in := bufio.NewReader(stdin)
	fmt.Fprintf(stdout, "Signing in to iCloud for pair %s. Use your regular Apple ID password (app-specific passwords do not work).\n", p.Name)
	fmt.Fprint(stdout, "Apple ID: ")
	id, err := in.ReadString('\n')
	if id = strings.TrimSpace(id); err != nil && id == "" {
		fmt.Fprintln(stderr, "\ncloudferry login: no Apple ID given")
		return 1
	}
	pw, err := readSecret("Password: ")
	if err != nil || pw == "" {
		if err == nil {
			err = errors.New("empty password")
		}
		fmt.Fprintf(stderr, "cloudferry login: %v\n", err)
		return 1
	}
	ask := func(q loginQuestion) (string, error) {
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
	if st, _ := readState(s.paths(p.Name).State); st.SignedOut {
		return loginSignedOut(s, p.Name, id, pw, ask, stdout, stderr) // the daemon resumes the pair (D-053)
	}
	crypt, err := newCrypt(rpath, s.cfg.Daemon.RcloneConfig)
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry login: %v\n", err)
		return 1
	}
	o := loginOpts{Rclone: rpath, Config: s.cfg.Daemon.RcloneConfig, Remote: p.Remote, Crypt: crypt,
		AppleID: id, Password: pw, Scrub: []string{pw}, Ask: ask}
	pw = ""
	err = runLogin(ctx, o)
	if chErr := os.Chmod(o.Config, 0o600); chErr != nil && !errors.Is(chErr, os.ErrNotExist) && err == nil {
		err = chErr
	}
	if err != nil {
		var lf *loginFailure
		if errors.As(err, &lf) {
			fmt.Fprintf(stderr, "cloudferry login: %s\n", lf.Msg)
		} else {
			fmt.Fprintf(stderr, "cloudferry login: sign-in did not finish: %v\nNothing was synced or deleted.\n", err)
		}
		return 1
	}

	pp := s.paths(p.Name)
	st, err := readState(pp.State)
	if err == nil {
		st.AuthOKAt = time.Now()
		err = writeState(pp.State, st)
	}
	if err != nil {
		fmt.Fprintf(stderr, "warning: signed in, but the state file could not be updated: %v\n", err)
	}
	fmt.Fprintf(stdout, "\nSigned in. The sign-in is stored in %s (mode 0600, not encrypted yet).\n", o.Config)
	switch {
	case !st.Linked:
		fmt.Fprintf(stdout, "Next step: run \"cloudferry link %s\".\n", p.Name)
	default:
		cl := &api.Client{SocketPath: api.SocketPath(s.env.Dirs.Runtime)}
		if err := cl.Sync(p.Name); err == nil {
			fmt.Fprintf(stdout, "Asked the running CloudFerry to sync %s now.\n", p.Name)
		} else {
			fmt.Fprintf(stdout, "CloudFerry is not answering (%v). Restart it (\"cloudferry run\") or run \"cloudferry sync %s\"; a pair that was waiting for a sign-in is retried then.\n", err, p.Name)
		}
	}
	return 0
}
