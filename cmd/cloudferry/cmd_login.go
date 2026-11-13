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

	"github.com/bezon/cloudferry/internal/config"
	"github.com/bezon/cloudferry/internal/ipc"
)

const loginSynopsis = "cloudferry login [--config file] <pair>"

// maxLoginQuestions stops a loop in which rclone keeps asking.
const maxLoginQuestions = 5

// loginQuestion is one question rclone asked in its non-interactive protocol.
type loginQuestion struct {
	Name    string
	Help    string
	Error   string // shown together with the question (for example a wrong code)
	Secret  bool   // the answer must not be echoed
	Default string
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
	Exists   bool   // the remote is already in Config: `config update` instead of `config create`
	AppleID  string
	Password string // only ever handed to rclone as an argument
	// Ask shows one question and returns the answer.
	Ask func(loginQuestion) (string, error)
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
	cmd := exec.CommandContext(ctx, o.Rclone, append([]string{"--config", o.Config}, args...)...)
	cmd.Env = loginEnv(os.Environ())
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return loginStep{}, ctx.Err()
		}
		return loginStep{}, fmt.Errorf("rclone failed (%v): %s", err, clip(stderr.String(), 400))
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

// runLogin drives `rclone config create|update` through rclone's
// non-interactive protocol (--continue --state --result): the first call
// carries the Apple ID and the password (rclone obscures it); every question
// rclone then asks (the 2FA code) goes to the user and the answer is passed
// back with the state rclone gave. It stops on an error or when rclone's
// State is empty (done).
func runLogin(ctx context.Context, o loginOpts) error {
	var first []string
	if o.Exists {
		first = []string{"config", "update", o.Remote}
	} else {
		first = []string{"config", "create", o.Remote, "iclouddrive"}
	}
	first = append(first, "apple_id="+o.AppleID, "password="+o.Password, "--non-interactive", "--obscure")
	o.Password = "" // not needed any more; later calls use what rclone stored
	step, err := o.rcloneStep(ctx, first...)
	for n := 0; ; n++ {
		if err != nil {
			return err
		}
		if step.State == "" {
			if step.Error != "" {
				return errors.New(step.Error)
			}
			return nil
		}
		if step.Option == nil {
			return errors.New("rclone asked something CloudFerry does not understand (no question in its answer)")
		}
		if n >= maxLoginQuestions {
			return fmt.Errorf("rclone asked %d questions in a row; giving up", maxLoginQuestions)
		}
		q := loginQuestion{Name: step.Option.Name, Help: step.Option.Help, Error: step.Error, Secret: step.Option.IsPassword}
		if step.Option.Default != nil {
			q.Default = fmt.Sprint(step.Option.Default)
		}
		answer, aerr := o.Ask(q)
		if aerr != nil {
			return aerr
		}
		step, err = o.rcloneStep(ctx, "config", "update", o.Remote,
			"--continue", "--state", step.State, "--result", answer, "--non-interactive")
	}
}

// remoteExists reports whether the rclone config file has a [name] section.
func remoteExists(path, name string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) == "["+name+"]" {
			return true
		}
	}
	return false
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
	o := loginOpts{Rclone: rpath, Config: s.cfg.Daemon.RcloneConfig, Remote: p.Remote,
		Exists: remoteExists(s.cfg.Daemon.RcloneConfig, p.Remote), AppleID: id, Password: pw,
		Ask: func(q loginQuestion) (string, error) {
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
		}}
	pw = ""
	err = runLogin(ctx, o)
	if chErr := os.Chmod(o.Config, 0o600); chErr != nil && !errors.Is(chErr, os.ErrNotExist) && err == nil {
		err = chErr
	}
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry login: sign-in did not finish: %v\nNothing was synced or deleted.\n", err)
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
		cl := &ipc.Client{SocketPath: ipc.SocketPath(s.env.Dirs.Runtime)}
		if err := cl.Sync(p.Name); err == nil {
			fmt.Fprintf(stdout, "Asked the running CloudFerry to sync %s now.\n", p.Name)
		} else {
			fmt.Fprintf(stdout, "CloudFerry is not answering (%v). Restart it (\"cloudferry run\") or run \"cloudferry sync %s\"; a pair that was waiting for a sign-in is retried then.\n", err, p.Name)
		}
	}
	return 0
}
