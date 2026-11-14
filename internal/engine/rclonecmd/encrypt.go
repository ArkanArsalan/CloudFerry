package rclonecmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// KeyName is the credential-store name of the key of CloudFerry's own rclone
// config (FR-23c, D-035).
const KeyName = "rclone-config-key"

// EncryptState is what EnsureEncrypted found or did.
type EncryptState string

// Encryption states. After NoConfig, NoKeyring and Failed the file is exactly
// as it was before the call (plain, 0600); nothing is ever lost.
const (
	Encrypted EncryptState = "encrypted"
	NoConfig  EncryptState = "no-config"  // no file yet, nothing to encrypt
	NoKeyring EncryptState = "no-keyring" // no usable credential store: config stays plain
	Failed    EncryptState = "failed"     // an error: config stays plain
)

// ConfigIsEncrypted reports whether the rclone config file at path is
// encrypted (it starts with rclone's "# Encrypted rclone configuration File"
// header and holds an RCLONE_ENCRYPT_V0 line). A missing file is not an
// error: it returns false and os.ErrNotExist.
func ConfigIsEncrypted(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	head, err := io.ReadAll(io.LimitReader(f, 256))
	if err != nil {
		return false, err
	}
	return bytes.Contains(head, []byte("RCLONE_ENCRYPT_V0:")), nil
}

// PasswordCommand builds the --password-command value: rclone splits it on
// spaces with CSV-style double quotes, runs it without a shell and reads the
// key from its stdout. exe is quoted so a path with spaces survives.
func PasswordCommand(exe string, args ...string) string {
	q := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
	parts := []string{q(exe)}
	for _, a := range args {
		parts = append(parts, q(a))
	}
	return strings.Join(parts, " ")
}

// ConfigCrypt encrypts and decrypts one rclone config file with rclone's own
// `config encryption` commands. PassCmd must print the key held in Store
// under KeyName; the key is never in argv, in a file or in the environment.
type ConfigCrypt struct {
	RclonePath string
	Config     string // absolute path of CloudFerry's own rclone config
	PassCmd    string // value of --password-command
	Store      platform.Secrets
}

var cryptMu sync.Mutex // one encrypt/decrypt at a time in this process

func (c ConfigCrypt) rclone(ctx context.Context, args ...string) error {
	full := append([]string{"--config", c.Config, "--password-command", c.PassCmd}, args...)
	cmd := exec.CommandContext(ctx, c.RclonePath, full...)
	cmd.Env = buildEnv(os.Environ())
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := strings.TrimSpace(errb.String())
		if len(msg) > 400 {
			msg = msg[len(msg)-400:]
		}
		return fmt.Errorf("rclone %s failed (%v): %s", strings.Join(args, " "), err, msg)
	}
	return nil
}

// Remove decrypts the config in place (`rclone config encryption remove`). The
// caller must re-encrypt with Ensure. It is only used to let CloudFerry edit
// its own config; a crash in between leaves a plain 0600 file, which Ensure
// encrypts again at the next start.
func (c ConfigCrypt) Remove(ctx context.Context) error {
	cryptMu.Lock()
	defer cryptMu.Unlock()
	return c.rclone(ctx, "config", "encryption", "remove")
}

// Ensure encrypts a plain config. The order is the safety rule: the key is
// stored first and read back; only then does rclone encrypt. If anything
// fails before or during that, the plain config is untouched and Ensure says
// so; a stored key without an encrypted config is harmless and is reused.
func (c ConfigCrypt) Ensure(ctx context.Context) (EncryptState, error) {
	cryptMu.Lock()
	defer cryptMu.Unlock()
	enc, err := ConfigIsEncrypted(c.Config)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return NoConfig, nil
	case err != nil:
		return Failed, err
	case enc:
		return Encrypted, nil
	}
	key, err := c.Store.Get(ctx, KeyName)
	switch {
	case err == nil:
		// A key from an earlier run that stored it but did not finish.
	case errors.Is(err, platform.ErrSecretNotFound):
		if key, err = newKey(); err != nil {
			return Failed, err
		}
		if err := c.Store.Set(ctx, KeyName, key); err != nil { // 1. store the key FIRST
			return stateOf(err), err
		}
	default:
		return stateOf(err), err
	}
	back, err := c.Store.Get(ctx, KeyName) // the key must really be readable
	if err != nil {
		return stateOf(err), err
	}
	if back != key {
		return Failed, errors.New("the credential store did not return the key that was just stored; the rclone config stays unencrypted")
	}
	if err := c.rclone(ctx, "config", "encryption", "set"); err != nil { // 2. then encrypt
		return Failed, err
	}
	if enc, err := ConfigIsEncrypted(c.Config); err != nil || !enc {
		return Failed, errors.New("rclone reported success but the config is not encrypted")
	}
	return Encrypted, nil
}

func stateOf(err error) EncryptState {
	if errors.Is(err, platform.ErrSecretsUnavailable) {
		return NoKeyring
	}
	return Failed
}

// newKey is 32 random bytes from crypto/rand, base64 encoded.
func newKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}
