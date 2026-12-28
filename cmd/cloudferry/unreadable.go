package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
)

// Recovery when the keyring key of the own rclone config is gone (D-064, #4).
// The unreadable config is renamed, never deleted; purgeUnreadableConfigs
// removes only those copies, 30 days later.

const (
	unreadableInfix     = ".unreadable-"
	unreadableTimeFmt   = "20060102T150405Z"
	unreadableRetention = 30 * 24 * time.Hour
	// signedOutSetAsideNote is what the user is told after a sign-out that had to set the config aside.
	signedOutSetAsideNote = "Your saved sign-in could not be opened, so it was put aside. You are signed out."
)

// setAsideUnreadable renames path to <path>.unreadable-<UTC time> in the same
// directory and returns the new path. It fails if that name exists.
func setAsideUnreadable(path string) (string, error) {
	to := path + unreadableInfix + time.Now().UTC().Format(unreadableTimeFmt)
	if _, err := os.Lstat(to); err == nil {
		return "", fmt.Errorf("%s already exists", to)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	// First, so that no state still counts on what was in the old config.
	if err := writeFileAtomic(path+configGenSuffix, []byte(filepath.Base(to))); err != nil {
		return "", err
	}
	if err := os.Rename(path, to); err != nil {
		return "", err
	}
	return to, nil
}

// openConfigForEdit decrypts the encrypted own config for an edit. If that
// fails because the key is really missing (CheckKey on a working keyring) the
// config is set aside and setAside is true: the caller goes on with no config.
// In every other failure it returns today's error and the file is untouched.
func (o loginOpts) openConfigForEdit(ctx context.Context) (setAside bool, err error) {
	lost, err := o.decryptConfig(ctx)
	if !lost {
		return false, err
	}
	to, serr := setAsideUnreadable(o.Config)
	if serr != nil {
		return false, fmt.Errorf("%w; it could not be put aside either: %v", err, serr)
	}
	slog.Warn("the key of the rclone config is missing from the keyring: the config was put aside", "to", to)
	return true, nil
}

// decryptConfig decrypts the own config if it is encrypted. lost means that
// cannot work any more because its key is really missing; err says why the
// config stayed as it was, which it does in every failure.
func (o loginOpts) decryptConfig(ctx context.Context) (lost bool, err error) {
	if o.Crypt == nil {
		return false, nil
	}
	if enc, _ := rclonecmd.ConfigIsEncrypted(o.Config); !enc {
		return false, nil
	}
	rerr := o.Crypt.Remove(ctx)
	if rerr == nil {
		return false, nil
	}
	rerr = fmt.Errorf("cannot open CloudFerry's encrypted rclone config (is the keyring unlocked?): %w", rerr)
	if rclonecmd.CheckKey(ctx, o.Crypt.Store, rclonecmd.KeyNameFor(o.Config)) == rclonecmd.KeyLocked {
		return false, &engine.AuthError{Outcome: engine.KeyUnavailable, Msg: rerr.Error()}
	}
	return allMissing(ctx, o.Crypt.Store, []string{rclonecmd.KeyNameFor(o.Config), rclonecmd.KeyName}), rerr
}

// purgeUnreadableConfigs removes set-aside configs in dir whose name
// timestamp is more than 30 days before now. Only regular files named exactly
// rclone.conf.unreadable-<timestamp> are touched.
func purgeUnreadableConfigs(dir string, now time.Time, log *slog.Logger) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Warn("cannot look for set-aside rclone configs", "error", err.Error())
		}
		return
	}
	prefix := "rclone.conf" + unreadableInfix
	for _, e := range entries {
		ts, ok := strings.CutPrefix(e.Name(), prefix)
		if !ok || !e.Type().IsRegular() {
			continue
		}
		t, err := time.Parse(unreadableTimeFmt, ts)
		if err != nil || now.Sub(t) <= unreadableRetention {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			log.Warn("cannot remove an old set-aside rclone config", "file", e.Name(), "error", err.Error())
			continue
		}
		log.Info("removed a set-aside rclone config older than 30 days", "file", e.Name())
	}
}
