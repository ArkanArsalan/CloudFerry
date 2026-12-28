package main

// The user's own Google key (FR-46, D-074). It lives in the section of the
// pair's remote in CloudFerry's own rclone config and counts from the next
// sign-in, so saving or removing it signs out first. The values go nowhere
// else: not into an argument list, a log, the state file or an answer.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

const (
	maxKeyLen = 512
	// configGenSuffix names the file beside the rclone config that changes
	// whenever the config is set aside (D-064).
	configGenSuffix = ".generation"
)

// configGeneration identifies the life of the config at path: "" until it is
// set aside for the first time.
func configGeneration(path string) (string, error) {
	b, err := os.ReadFile(path + configGenSuffix)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

// cleanOwnKey validates the two values; both empty means "remove". They are
// written line by line into the config, so a line break could add settings,
// and a leading quote would make rclone unable to read the file. Spaces around
// a value are dropped, as sectionValue drops them when reading. No error
// repeats a value.
func cleanOwnKey(req api.ProviderKeyRequest) (id, secret string, err error) {
	for _, v := range []string{req.ClientID, req.ClientSecret} { // before trimming
		if hasControl(v) || strings.ContainsAny(v, "\u2028\u2029") {
			return "", "", badRequest("the client ID and the client secret must not contain line breaks or other control characters")
		}
	}
	id, secret = strings.TrimSpace(req.ClientID), strings.TrimSpace(req.ClientSecret)
	for _, v := range []string{id, secret} {
		switch {
		case utf8.RuneCountInString(v) > maxKeyLen:
			return "", "", badRequest("the client ID and the client secret must each be at most %d characters", maxKeyLen)
		case strings.HasPrefix(v, "`") || strings.HasPrefix(v, `"""`):
			return "", "", badRequest("the client ID and the client secret must not start with a quote mark")
		}
	}
	if (id == "") != (secret == "") {
		return "", "", badRequest("give both the client ID and the client secret, or neither to remove your own key")
	}
	return id, secret, nil
}

// whileIdle runs fn while nothing syncs the pair.
func whileIdle(ctx context.Context, d *pairDaemon, fn func() error) error {
	var ferr error
	if err := d.s.RunIdle(ctx, func() error { ferr = fn(); return nil }); err != nil {
		return fmt.Errorf("%w: waited too long for a running sync: %v", api.ErrUnavailable, err)
	}
	return ferr
}

// SetProviderKey saves or removes the user's own Google key. Everything is
// checked first, then the pair is signed out, then the key is written: a
// failure in between leaves it signed out with the old key or none. The same
// key again (or removing when there is none) changes nothing.
func (b *daemonBackend) SetProviderKey(ctx context.Context, name string, req api.ProviderKeyRequest) (_ api.Pair, err error) {
	defer b.signInResult(name, &err)
	d, err := b.lookup(name)
	if err != nil {
		return api.Pair{}, err
	}
	if b.onb == nil {
		return api.Pair{}, fmt.Errorf("%w: this daemon cannot change the Google key", api.ErrUnavailable)
	}
	id, secret, err := cleanOwnKey(req)
	if err != nil {
		return api.Pair{}, err
	}
	b.onb.addMu.Lock() // the cloud cannot be switched meanwhile
	defer b.onb.addMu.Unlock()
	cur := d.pairSnap()
	if cur.Provider != "gdrive" {
		return api.Pair{}, badRequest("only a Google Drive pair takes a Google key")
	}
	if !d.changingCloud.CompareAndSwap(false, true) {
		return api.Pair{}, conflictErr("the cloud folder of pair %q is already being changed", name)
	}
	defer d.changingCloud.Store(false)
	if note := d.moveNote(); note != "" {
		return api.Pair{}, conflictErr("%s", note)
	}
	if d.hasWork() {
		return api.Pair{}, conflictErr("wait until the checks and first syncs are done or cancel them, then try again")
	}
	b.cancelBrowser(name)
	if err := b.browserBusy(); err != nil {
		return api.Pair{}, err
	}
	_, o, err := b.loginTarget(name)
	if err != nil {
		return api.Pair{}, err
	}
	var same bool
	err = whileIdle(ctx, d, func() (e error) { same, e = b.hasOwnKey(ctx, o, id, secret); return e })
	if err != nil {
		return api.Pair{}, err
	}
	if same {
		if err := d.recordOwnKey(id != ""); err != nil { // the state may have missed it
			return api.Pair{}, err
		}
		return b.pair(d), nil
	}
	if _, err := b.SignOut(ctx, name); err != nil {
		return api.Pair{}, err
	}
	if err := whileIdle(ctx, d, func() error { return b.writeOwnKey(ctx, d, o, id, secret) }); err != nil {
		return api.Pair{}, err
	}
	if id == "" {
		b.onb.log.Info("removed the own Google key", "pair", name)
	} else {
		b.onb.log.Info("set an own Google key", "pair", name)
	}
	b.publishState(d)
	return b.pair(d), nil
}

// hasOwnKey reports whether the config holds exactly this key already. It runs
// while the pair is idle. It never sets a config aside: with the config's key
// gone the answer is no, and the sign-out that follows does that and says so.
func (b *daemonBackend) hasOwnKey(ctx context.Context, o loginOpts, id, secret string) (same bool, err error) {
	b.onb.loginMu.Lock()
	defer b.onb.loginMu.Unlock()
	if lost, err := o.decryptConfig(ctx); lost {
		return false, nil
	} else if err != nil {
		return false, err
	}
	err = o.thenEncrypt(ctx, func() error {
		section, err := readSection(o.Config, o.Remote)
		same = sectionValue(section, "client_id") == id && sectionValue(section, "client_secret") == secret
		return err
	})
	return same, err
}

// writeOwnKey runs while the pair is idle and signed out. The state says "no
// own key" before the config changes, so it never claims a key that is not there.
func (b *daemonBackend) writeOwnKey(ctx context.Context, d *pairDaemon, o loginOpts, id, secret string) error {
	b.onb.loginMu.Lock()
	defer b.onb.loginMu.Unlock()
	if err := b.browserBusy(); err != nil {
		return err
	}
	if !d.isSignedOut() {
		return conflictErr("pair %q was signed in meanwhile; try again", d.pair.Name)
	}
	if err := d.recordOwnKey(false); err != nil {
		return err
	}
	setAside, err := o.writeKey(ctx, id, secret)
	if setAside {
		d.sw.mu.Lock()
		d.sw.signOutNote = signedOutSetAsideNote
		d.sw.mu.Unlock()
	}
	if err != nil {
		return fmt.Errorf("signed out, but the Google key could not be saved: %w", err)
	}
	if id == "" {
		return nil // recorded above
	}
	if err := d.recordOwnKey(true); err != nil {
		return fmt.Errorf("signed out and your Google key was saved, so signing in again uses it, but %w", err)
	}
	return nil
}

// writeKey writes the key into the remote's section, creating the section if
// needed; both values empty removes it. A config whose key is gone is set aside
// (D-064): a pair that was signed out already did not pass the sign-out, which
// would have said so.
func (o loginOpts) writeKey(ctx context.Context, id, secret string) (setAside bool, err error) {
	setAside, err = o.openConfigForEdit(ctx)
	if err != nil {
		return false, err
	}
	pr, _ := provider.Get("gdrive")
	return setAside, o.thenEncrypt(ctx, func() error {
		section, err := readSection(o.Config, o.Remote)
		if err != nil || (id == "" && section == nil) {
			return err
		}
		next := sectionKeys(section, false, "client_id", "client_secret")
		if id != "" {
			if sectionValue(next, "type") == "" {
				next = append([]string{"type = " + pr.BackendType()}, next...)
			}
			next = append(next, "client_id = "+id, "client_secret = "+secret)
		}
		return writeSection(o.Config, o.Remote, next)
	})
}

// recordOwnKey keeps own_key in the pair's state in step with the config.
func (d *pairDaemon) recordOwnKey(set bool) error {
	d.sw.mu.Lock()
	defer d.sw.mu.Unlock()
	gen := ""
	if set {
		var err error
		if gen, err = configGeneration(d.sw.rcloneConf); err != nil {
			return err
		}
	}
	d.sw.st.OwnKey, d.sw.st.OwnKeyGen = set, gen
	if err := d.sw.write(d.s.Status()); err != nil {
		return fmt.Errorf("cannot save the state of the Google key: %w", err)
	}
	return nil
}

// ownKeyShown is own_key: the state has one and its config was not set aside since.
func ownKeyShown(st pairState, conf string) bool {
	if !st.OwnKey {
		return false
	}
	gen, err := configGeneration(conf)
	return err == nil && gen == st.OwnKeyGen
}
