package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

const keyringSynopsis = "cloudferry keyring status [--config file]"

// newSecrets is the credential store; tests replace it so they never touch
// the real Secret Service.
var newSecrets = func() platform.Secrets { return platform.Current().Secrets() }

// executablePath is replaced in tests.
var executablePath = os.Executable

// ownPassCmd is the --password-command that makes rclone read the config key
// through this binary's hidden `internal rclone-config-pass` command; the
// config path picks the key of that file (D-064).
func ownPassCmd(cfgFile string) (string, error) {
	exe, err := executablePath()
	if err != nil {
		return "", fmt.Errorf("cannot find the cloudferry executable for the rclone password command: %w", err)
	}
	return rclonecmd.PasswordCommand(exe, "internal", "rclone-config-pass", "--rclone-config", cfgFile), nil
}

// newCrypt builds the encryption helper for CloudFerry's own rclone config.
func newCrypt(rclonePath, cfgFile string) (*rclonecmd.ConfigCrypt, error) {
	pc, err := ownPassCmd(cfgFile)
	if err != nil {
		return nil, err
	}
	return &rclonecmd.ConfigCrypt{RclonePath: rclonePath, Config: cfgFile, PassCmd: pc, Store: newSecrets()}, nil
}

// ensureEncrypted runs at daemon start for the own config: it encrypts a plain
// config when the credential store works, and says what happened. It never
// fails the start: a plain 0600 config keeps working.
func (a *app) ensureEncrypted(ctx context.Context, warn func(msg string, args ...any)) {
	if !a.cfg.Daemon.OwnConfig || a.runner.PasswordCommand == "" {
		return
	}
	crypt := a.runner.Crypt(newSecrets())
	switch st, err := crypt.Ensure(ctx); st {
	case rclonecmd.Encrypted:
		// An encrypted config may still use the old shared key: copy it to this file's own name.
		if err := crypt.Migrate(ctx); err != nil {
			warn("could not copy the rclone config key to its own keyring entry; the old entry keeps working", "reason", err.Error())
		}
	case rclonecmd.NoKeyring:
		warn("the rclone config is not encrypted (no keyring): it stays a private 0600 file", "reason", errText(err))
	case rclonecmd.Failed:
		warn("could not encrypt the rclone config: it stays a private 0600 file", "reason", errText(err))
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// encryptionLine says in one line whether the own config is encrypted; "" in
// advanced mode (the user's own rclone config is never touched).
func encryptionLine(own bool, cfgFile string) string {
	if !own {
		return ""
	}
	enc, err := rclonecmd.ConfigIsEncrypted(cfgFile)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "rclone config: not created yet (it is made at the first sign-in)"
	case err != nil:
		return "rclone config: cannot be read: " + err.Error()
	case enc:
		return "rclone config: encrypted (key in the Secret Service)"
	}
	return "rclone config: not encrypted (no keyring); it is a private 0600 file"
}

// cmdKeyring is `cloudferry keyring status`. It never prints the key.
func cmdKeyring(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "status" {
		fmt.Fprintf(stderr, "cloudferry keyring: expected \"status\"\nUsage: %s\n", keyringSynopsis)
		return 2
	}
	fs, cfgFlag := cmdFlags("keyring status")
	_, code, done := parseArgs(fs, "keyring status", keyringSynopsis, args[1:], 0, 0, stdout, stderr)
	if done {
		return code
	}
	s, code := loadSetup("keyring status", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	if !s.cfg.Daemon.OwnConfig {
		fmt.Fprintln(stdout, "advanced mode: CloudFerry uses your own rclone config and never encrypts or changes it")
		return 0
	}
	fmt.Fprintln(stdout, encryptionLine(true, s.cfg.Daemon.RcloneConfig))
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	store := newSecrets()
	st := rclonecmd.CheckKey(ctx, store, rclonecmd.KeyNameFor(s.cfg.Daemon.RcloneConfig))
	if st == rclonecmd.KeyMissing { // an encrypted config of an older version still uses the shared name
		if _, err := store.Get(ctx, rclonecmd.KeyName); err == nil {
			st = rclonecmd.KeyOK
		}
	}
	switch st {
	case rclonecmd.KeyOK:
		fmt.Fprintln(stdout, "key: stored in the Secret Service and readable")
	case rclonecmd.KeyMissing:
		if enc, _ := rclonecmd.ConfigIsEncrypted(s.cfg.Daemon.RcloneConfig); enc {
			fmt.Fprintln(stdout, "key: missing although the keyring works; sign in again")
		} else {
			fmt.Fprintln(stdout, "key: none stored")
		}
	case rclonecmd.KeyLocked:
		fmt.Fprintln(stdout, "key: the Secret Service is not usable; unlock your keyring")
	default:
		fmt.Fprintln(stdout, "key: cannot check the Secret Service")
	}
	return 0
}

// cmdInternal holds hidden commands that rclone runs. They are not in the usage text.
func cmdInternal(args []string, stdout, stderr io.Writer) int {
	var cfgPath string
	switch {
	case len(args) == 1 && args[0] == "rclone-config-pass":
	case len(args) == 3 && args[0] == "rclone-config-pass" && args[1] == "--rclone-config":
		cfgPath = args[2] // old password commands have no flag and use the shared key name
	default:
		fmt.Fprintln(stderr, "cloudferry: unknown command \"internal\"")
		return 2
	}
	return rcloneConfigPass(newSecrets(), cfgPath, stdout, stderr)
}

// keyMissingMarker is the line rclonecmd's classifier looks for.
const keyMissingMarker = "cloudferry: rclone config key missing (keyring works)"

// rcloneConfigPass is rclone's --password-command: it prints the config key
// (and nothing else) on stdout. rclone starts it without a shell and reads
// stdout, so the key is in no argument list, file or environment variable.
// It reads the key of cfgPath first, then the old shared one (D-064).
func rcloneConfigPass(store platform.Secrets, cfgPath string, stdout, stderr io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	names := []string{rclonecmd.KeyName}
	if cfgPath != "" {
		names = []string{rclonecmd.KeyNameFor(cfgPath), rclonecmd.KeyName}
	}
	var err error
	for _, name := range names {
		var key string
		if key, err = store.Get(ctx, name); err == nil {
			fmt.Fprintln(stdout, key)
			return 0
		}
		if !errors.Is(err, platform.ErrSecretNotFound) {
			break
		}
	}
	if errors.Is(err, platform.ErrSecretNotFound) && allMissing(ctx, store, names) {
		fmt.Fprintln(stderr, keyMissingMarker)
		return 1
	}
	fmt.Fprintf(stderr, "cloudferry: cannot read the rclone config key: %v\n", err)
	return 1
}

// allMissing is true when the keyring works and none of the keys is in it.
func allMissing(ctx context.Context, store platform.Secrets, names []string) bool {
	for _, n := range names {
		if rclonecmd.CheckKey(ctx, store, n) != rclonecmd.KeyMissing {
			return false
		}
	}
	return true
}
