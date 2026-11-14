package linux

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// secretToolTimeout bounds one secret-tool call: a locked keyring may wait
// for an unlock prompt, which must never hang the sync engine.
const secretToolTimeout = 30 * time.Second

// SecretTool is platform.Secrets on top of libsecret's `secret-tool`. The
// secret value goes to it on stdin only, never in argv.
type SecretTool struct {
	// Run executes secret-tool with args and stdin. nil uses the real binary.
	Run func(ctx context.Context, stdin string, args ...string) (stdout, stderr string, exit int, err error)
}

var _ platform.Secrets = (*SecretTool)(nil)

// NewSecretTool returns the real implementation.
func NewSecretTool() *SecretTool { return &SecretTool{} }

func realSecretTool(ctx context.Context, stdin string, args ...string) (string, string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, secretToolTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "secret-tool", args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out.String(), errb.String(), ee.ExitCode(), nil
	}
	return out.String(), errb.String(), 0, err
}

func (s *SecretTool) run(ctx context.Context, stdin string, args ...string) (string, string, int, error) {
	run := s.Run
	if run == nil {
		run = realSecretTool
	}
	out, errOut, exit, err := run(ctx, stdin, args...)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", "", 0, fmt.Errorf("%w: secret-tool is not installed (package libsecret-tools or libsecret)", platform.ErrSecretsUnavailable)
		}
		if ctx.Err() != nil {
			return "", "", 0, fmt.Errorf("%w: secret-tool did not answer in time (locked keyring?)", platform.ErrSecretsUnavailable)
		}
		return "", "", 0, err
	}
	return out, errOut, exit, nil
}

func attrs(name string) []string {
	return []string{"application", "cloudferry", "kind", name}
}

// failure turns a non-zero exit with text on stderr into an error. Any
// message from secret-tool means the store could not be used (no bus, no
// service, locked, prompt dismissed), which is "unavailable", not a bad secret.
func failure(what string, exit int, stderr string) error {
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		return fmt.Errorf("secret-tool %s failed (exit %d)", what, exit)
	}
	return fmt.Errorf("%w: %s", platform.ErrSecretsUnavailable, msg)
}

// Get implements platform.Secrets. secret-tool lookup exits 1 with no output
// when there is no such secret; any text on stderr means the store is unusable.
func (s *SecretTool) Get(ctx context.Context, name string) (string, error) {
	out, errOut, exit, err := s.run(ctx, "", append([]string{"lookup"}, attrs(name)...)...)
	if err != nil {
		return "", err
	}
	if exit != 0 {
		if strings.TrimSpace(errOut) == "" && exit == 1 {
			return "", platform.ErrSecretNotFound
		}
		return "", failure("lookup", exit, errOut)
	}
	v := strings.TrimRight(out, "\r\n")
	if v == "" {
		return "", platform.ErrSecretNotFound
	}
	return v, nil
}

// Set implements platform.Secrets; the value is sent on stdin.
func (s *SecretTool) Set(ctx context.Context, name, value string) error {
	if value == "" {
		return errors.New("refusing to store an empty secret")
	}
	args := append([]string{"store", "--label=CloudFerry " + name}, attrs(name)...)
	_, errOut, exit, err := s.run(ctx, value, args...)
	if err != nil {
		return err
	}
	if exit != 0 {
		return failure("store", exit, errOut)
	}
	return nil
}

// Delete implements platform.Secrets.
func (s *SecretTool) Delete(ctx context.Context, name string) error {
	_, errOut, exit, err := s.run(ctx, "", append([]string{"clear"}, attrs(name)...)...)
	if err != nil {
		return err
	}
	if exit != 0 && strings.TrimSpace(errOut) != "" {
		return failure("clear", exit, errOut)
	}
	return nil
}
