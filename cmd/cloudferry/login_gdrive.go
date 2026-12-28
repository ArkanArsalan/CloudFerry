package main

// What only a Google Drive sign-in needs (FR-46): keeping the user's own key,
// the settings of the remote and the account identity (D-068).

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

// driveRootRe is the line rclone itself logs when it looks up the My Drive
// root. Only the first match counts: rclone logs the line before it lists
// anything. Matching the whole line is not enough on its own, because a file
// name with a line break in it could imitate one later in the output.
var driveRootRe = regexp.MustCompile(`(?m)^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d DEBUG : Google drive root '': ` +
	`'root_folder_id = ([A-Za-z0-9_-]+)' - save this in the config to speed up startup\r?$`)

// driveSettings are what every Google Drive remote of CloudFerry has: Google
// documents and shortcuts stay out (a shortcut can lead into other people's
// folders) and deletes go to the bin. rclone gets them with its first call, so
// a section with a token never lacks them.
var driveSettings = []string{"skip_gdocs=true", "use_trash=true", "skip_shortcuts=true"}

// ownKeyOf is the user's own Google key in a section, "" and "" unless both
// values are there.
func ownKeyOf(section []string) (id, secret string) {
	id, secret = sectionValue(section, "client_id"), sectionValue(section, "client_secret")
	if id == "" || secret == "" {
		return "", ""
	}
	return id, secret
}

// ownKey reads the user's own Google key from the config. It never sets a config
// aside: with the config's key gone the Google key is gone with it (D-064). A
// plain config is only read; an encrypted one is opened for the read, so no sync
// of the pair may run then.
func (o loginOpts) ownKey(ctx context.Context) (id, secret string, err error) {
	read := func() error {
		section, err := readSection(o.Config, o.Remote)
		id, secret = ownKeyOf(section)
		return err
	}
	if enc, _ := rclonecmd.ConfigIsEncrypted(o.Config); !enc {
		err = read()
		return id, secret, err
	}
	lost, err := o.decryptConfig(ctx)
	if lost {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	err = o.thenEncrypt(ctx, read)
	return id, secret, err
}

// requireGoogleKey refuses a Google sign-in without the user's own key (D-077).
func (o loginOpts) requireGoogleKey(ctx context.Context, pr provider.Provider) error {
	if pr.Name() != "gdrive" {
		return nil
	}
	id, _, err := o.ownKey(ctx)
	if err == nil && id == "" {
		return googleKeyRequired()
	}
	return err
}

// keepOwnKey cuts the remote's section down to the user's own Google key before
// the sign-in: no token or root folder of an earlier account may stay.
func (req browserRequest) keepOwnKey(ctx context.Context, before []string) error {
	o := req.Opts
	section := append([]string{"type = " + req.Provider.BackendType()}, sectionKeys(before, true, "client_id", "client_secret")...)
	return o.withPlainConfig(ctx, func() error { return writeSection(o.Config, o.Remote, section) })
}

// finishGdrive runs after a successful Google sign-in: it writes the settings of
// the remote and records the account, the ID of the My Drive root folder. rclone
// logs that ID only while the remote does not name one (and would keep working
// on a named one), so an old ID is removed first. Without the line the account
// stays unknown.
func (req browserRequest) finishGdrive(ctx context.Context) error {
	o, key := req.Opts, req.Provider.AccountKey()
	var token string
	err := o.withPlainConfig(ctx, func() error {
		section, err := readSection(o.Config, o.Remote)
		if err != nil {
			return err
		}
		token = sectionValue(section, "token")
		section = sectionKeys(section, false, key)
		for _, setting := range driveSettings {
			k, v, _ := strings.Cut(setting, "=")
			section = append(sectionKeys(section, false, k), k+" = "+v)
		}
		return writeSection(o.Config, o.Remote, section)
	})
	if err != nil || token == "" {
		return err // signIn refuses a sign-in without a token
	}
	id, err := o.driveRootID(ctx, req.Provider.Name())
	if err != nil || id == "" {
		return err
	}
	return o.withPlainConfig(ctx, func() error {
		section, err := readSection(o.Config, o.Remote) // again: the listing may have refreshed the token
		if err != nil {
			return err
		}
		return writeSection(o.Config, o.Remote, append(section, key+" = "+id))
	})
}

// driveRootID lists the root once with debug logging and takes only the root
// folder's ID from it, "" if rclone did not name one. The output holds file
// names and request details: it is never logged or kept, also not in a failure.
func (o loginOpts) driveRootID(ctx context.Context, cloud string) (string, error) {
	args := []string{"--config", o.Config}
	if o.Crypt != nil {
		args = append(args, "--password-command", o.Crypt.PassCmd)
	}
	cmd := exec.CommandContext(ctx, o.Rclone, append(args, "lsf", "--max-depth", "1", "-vv", o.Remote+":")...)
	cmd.Env = loginEnv(os.Environ())
	cmd.WaitDelay = 5 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		lf := classifyBrowser(cloud, stderr.String())
		lf.Raw = fmt.Sprintf("listing the root of the drive failed (%v)", err)
		return "", lf
	}
	m := driveRootRe.FindStringSubmatch(stderr.String()) // the first one: rclone logs it before it lists
	if m == nil || m[1] == "root" {                      // "root" is rclone's stand-in when it may not ask; every account has it
		return "", nil
	}
	return m[1], nil
}

// sectionKeys returns the lines of a section whose key is (keep) or is not one
// of keys.
func sectionKeys(section []string, keep bool, keys ...string) []string {
	out := []string{}
	for _, l := range section {
		k, _, _ := strings.Cut(l, "=")
		if slices.Contains(keys, strings.TrimSpace(k)) == keep {
			out = append(out, l)
		}
	}
	return out
}
