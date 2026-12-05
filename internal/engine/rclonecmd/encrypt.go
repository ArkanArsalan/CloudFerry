package rclonecmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// KeyName is the credential-store name of the key of CloudFerry's own rclone
// config (FR-23c, D-035).
const KeyName = "rclone-config-key"

// KeyNameFor is the credential-store name of the key of one config file: one
// key per file, so another CloudFerry install never shares or clears it.
// scripts/uninstall.sh computes the same name with sha256sum.
func KeyNameFor(cfgPath string) string {
	if abs, err := filepath.Abs(cfgPath); err == nil {
		cfgPath = abs
	}
	sum := sha256.Sum256([]byte(filepath.Clean(cfgPath)))
	return KeyName + "-" + hex.EncodeToString(sum[:])[:16]
}

// KeyStatus is what CheckKey found.
type KeyStatus int

// Key states. Only KeyMissing allows the recovery (set the config aside).
const (
	KeyOK      KeyStatus = iota // the key is stored and readable
	KeyMissing                  // the keyring works and the key is not in it
	KeyLocked                   // the credential store is not usable (locked, no service)
	KeyError                    // anything else: unknown, so never treated as missing
)

const probeName = "keyring-probe"

// CheckKey says whether the key called name is missing from a working
// keyring. It is KeyMissing only if the lookup says "not found", a probe
// secret can be written and read back, and a second lookup still says "not
// found": a dismissed unlock prompt can look like "not found" otherwise.
func CheckKey(ctx context.Context, store platform.Secrets, name string) KeyStatus {
	if st, done := lookupStatus(ctx, store, name); done {
		return st
	}
	probe, err := newKey()
	if err != nil {
		return KeyError
	}
	if err := store.Set(ctx, probeName, probe); err != nil {
		return failStatus(err)
	}
	back, err := store.Get(ctx, probeName)
	if err != nil {
		return failStatus(err)
	}
	if back != probe {
		return KeyError
	}
	if st, done := lookupStatus(ctx, store, name); done {
		return st
	}
	return KeyMissing
}

// lookupStatus reads the key; done is false only when it is not found.
func lookupStatus(ctx context.Context, store platform.Secrets, name string) (st KeyStatus, done bool) {
	_, err := store.Get(ctx, name)
	switch {
	case err == nil:
		return KeyOK, true
	case errors.Is(err, platform.ErrSecretNotFound):
		return KeyMissing, false
	}
	return failStatus(err), true
}

func failStatus(err error) KeyStatus {
	if errors.Is(err, platform.ErrSecretsUnavailable) {
		return KeyLocked
	}
	return KeyError
}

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
// under KeyNameFor(Config); the key is never in argv, in a file or in the environment.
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
	name := KeyNameFor(c.Config)
	key, err := c.Store.Get(ctx, name)
	switch {
	case err == nil:
		// A key from an earlier run that stored it but did not finish.
	case errors.Is(err, platform.ErrSecretNotFound):
		if key, err = newKey(); err != nil {
			return Failed, err
		}
		if err := c.Store.Set(ctx, name, key); err != nil { // 1. store the key FIRST
			return stateOf(err), err
		}
	default:
		return stateOf(err), err
	}
	back, err := c.Store.Get(ctx, name) // the key must really be readable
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

// Migrate copies the old shared key (KeyName) to the per-config name when only
// the old one exists. It never deletes the old entry: another install may
// still use it. Call it for an encrypted config.
func (c ConfigCrypt) Migrate(ctx context.Context) error {
	name := KeyNameFor(c.Config)
	if _, err := c.Store.Get(ctx, name); !errors.Is(err, platform.ErrSecretNotFound) {
		return err // nil: already there
	}
	old, err := c.Store.Get(ctx, KeyName)
	if errors.Is(err, platform.ErrSecretNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := c.Store.Set(ctx, name, old); err != nil {
		return err
	}
	back, err := c.Store.Get(ctx, name)
	if err != nil {
		return err
	}
	if back != old {
		return errors.New("the credential store did not return the copied key")
	}
	return nil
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
