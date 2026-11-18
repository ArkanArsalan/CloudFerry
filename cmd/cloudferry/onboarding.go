package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/history"
)

// onboarder is what the daemon needs to set up a first folder while it runs
// (D-039): add a pair, sign in, link. It is the only writer of the config
// file and the only daemon code that links a pair.
type onboarder struct {
	a      *app
	log    *slog.Logger
	repair bool
	sink   *eventSink
	rules  *notifyRules
	ctx    context.Context   // the daemon's lifetime
	launch func(*pairDaemon) // starts the watcher and the syncer of a new pair

	addMu   sync.Mutex // one AddPair at a time
	loginMu sync.Mutex // one rclone sign-in call at a time
}

const advancedModeText = "this config file uses your own rclone remotes (advanced mode), so CloudFerry cannot change it for you: edit the config file by hand"

func conflictErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", api.ErrConflict, fmt.Sprintf(format, args...))
}

func hasControl(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}

// tomlString is s as a TOML basic string. s must have no control characters.
func tomlString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// writeFileAtomic writes data to path through a temp file in the same
// directory and a rename, mode 0600; the directory is created 0700.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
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

// AddPair adds a pair in own-config mode: the new config text is validated
// by config.Parse (the same rules as the CLI) and by the runtime safety check
// before anything is written; the pair starts unlinked, so nothing syncs.
func (b *daemonBackend) AddPair(ctx context.Context, req api.AddPairRequest) (api.Pair, error) {
	o := b.onb
	if o == nil {
		return api.Pair{}, fmt.Errorf("%w: this daemon cannot add folders", api.ErrUnavailable)
	}
	if req.HomeMode && req.Local != "" {
		return api.Pair{}, badRequest("local must be empty with home_mode: the local side is your home folder")
	}
	for _, f := range []struct{ name, v string }{{"name", req.Name}, {"local", req.Local}, {"remote_path", req.RemotePath}} {
		switch {
		case f.name == "local" && req.HomeMode && f.v == "":
		case strings.TrimSpace(f.v) == "":
			return api.Pair{}, badRequest("%s is required", f.name)
		case hasControl(f.v):
			return api.Pair{}, badRequest("%s must not contain control characters", f.name)
		}
	}
	if o.ctx.Err() != nil {
		return api.Pair{}, fmt.Errorf("%w: the daemon is stopping", api.ErrUnavailable)
	}
	o.addMu.Lock()
	defer o.addMu.Unlock()
	a := o.a

	// The file as it is now (the user may have edited it since the start).
	old, err := os.ReadFile(a.cfgPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return api.Pair{}, fmt.Errorf("cannot read the config file %s: %w", a.cfgPath, err)
	}
	oldCfg, err := config.ParseAllowEmpty(old, a.env)
	if err != nil {
		return api.Pair{}, conflictErr("the config file %s has problems, fix it first: %v", a.cfgPath, err)
	}
	if !oldCfg.Daemon.OwnConfig {
		return api.Pair{}, conflictErr("%s", advancedModeText)
	}
	for _, p := range oldCfg.Pairs {
		if !p.OwnRemote {
			return api.Pair{}, conflictErr("%s", advancedModeText)
		}
		if p.Name == req.Name {
			return api.Pair{}, conflictErr("there is already a folder named %q", req.Name)
		}
	}
	if b.find(req.Name) != nil {
		return api.Pair{}, conflictErr("there is already a folder named %q", req.Name)
	}
	// A name that was used before may have a link state of its own: it must
	// never be inherited by a new folder (invariant I1).
	pp := a.paths(req.Name)
	if st, err := readState(pp.State); err != nil || st.Linked {
		return api.Pair{}, conflictErr("the name %q was used before and still has sync state; choose another name", req.Name)
	}
	if es, err := os.ReadDir(pp.WorkDir); err == nil && len(es) > 0 {
		return api.Pair{}, conflictErr("the name %q was used before and still has sync state; choose another name", req.Name)
	}

	text := string(old)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if req.HomeMode { // D-048: the home folder is the local side; there is no local line
		text += fmt.Sprintf("\n[[pair]]\nname = %s\nhome_mode = true\nprovider = \"icloud\"\nremote_path = %s\n",
			tomlString(req.Name), tomlString(req.RemotePath))
	} else {
		text += fmt.Sprintf("\n[[pair]]\nname = %s\nlocal = %s\nprovider = \"icloud\"\nremote_path = %s\n",
			tomlString(req.Name), tomlString(req.Local), tomlString(req.RemotePath))
	}
	newCfg, err := config.Parse([]byte(text), a.env)
	if err != nil {
		var ve *config.ValidationError
		if errors.As(err, &ve) {
			return api.Pair{}, badRequest("%s", ve.Error())
		}
		return api.Pair{}, err
	}
	if len(newCfg.Pairs) != len(oldCfg.Pairs)+1 || newCfg.Pairs[len(newCfg.Pairs)-1].Name != req.Name {
		return api.Pair{}, badRequest("the folder could not be added as given")
	}
	np := newCfg.Pairs[len(newCfg.Pairs)-1]

	// Create the folder if needed, but only directly inside an existing one.
	created := false
	if _, err := os.Lstat(np.Local); errors.Is(err, fs.ErrNotExist) && !np.HomeMode {
		if fi, err := os.Stat(filepath.Dir(np.Local)); err != nil || !fi.IsDir() {
			return api.Pair{}, badRequest("the folder %s cannot be created because %s does not exist", np.Local, filepath.Dir(np.Local))
		}
		if err := os.Mkdir(np.Local, 0o755); err != nil {
			return api.Pair{}, badRequest("cannot create the folder %s: %v", np.Local, err)
		}
		created = true
	}
	undo := func() {
		if created {
			_ = os.Remove(np.Local) // only an empty folder goes
		}
		if np.HomeMode { // the state prepareDaemon made for the new home mode pair
			_ = os.Remove(pp.State)
			_ = os.Remove(filepath.Join(pp.WorkDir, "units", "state.json"))
			_ = os.Remove(filepath.Join(pp.WorkDir, "units"))
		}
	}
	resolvedLocal, problems := a.checkPair(np)
	if problems != nil {
		undo()
		return api.Pair{}, badRequest("refused: %s", strings.Join(problems, "; "))
	}
	d, err := a.prepareDaemon(np, o.log, o.repair, o.sink, o.rules)
	if err != nil {
		undo()
		var le *lockedError
		if errors.As(err, &le) {
			return api.Pair{}, conflictErr("%v", err)
		}
		return api.Pair{}, err
	}
	if err := writeFileAtomic(a.cfgPath, []byte(text)); err != nil {
		d.close()
		undo()
		return api.Pair{}, fmt.Errorf("cannot write the config file %s: %w", a.cfgPath, err)
	}
	a.addResolved(np, resolvedLocal)
	b.mu.Lock()
	b.ds = append(b.ds, d)
	b.cfg = newCfg
	b.mu.Unlock()
	o.launch(d)
	o.log.Info("folder added from the app", "pair", np.Name, "local", np.Local)
	return b.pair(d), nil
}

// loginTarget finds the pair and checks it can sign in through the API.
func (b *daemonBackend) loginTarget(name string) (*pairDaemon, loginOpts, error) {
	d, err := b.lookup(name)
	if err != nil {
		return nil, loginOpts{}, err
	}
	if b.onb == nil {
		return nil, loginOpts{}, fmt.Errorf("%w: this daemon cannot sign in", api.ErrUnavailable)
	}
	if l := d.activeLabel(); l != "" { // D-049 f: a running check or first sync needs the sign-in as it is
		return nil, loginOpts{}, conflictErr("wait until %s is done or cancel it", l)
	}
	if !d.pair.OwnRemote {
		return nil, loginOpts{}, conflictErr("%s", advancedLoginRefusal(d.pair))
	}
	if d.pair.Provider != "icloud" {
		return nil, loginOpts{}, badRequest("pair %s uses the %q provider; sign-in only knows iCloud", name, d.pair.Provider)
	}
	a := b.onb.a
	cfgFile := a.setup.cfg.Daemon.RcloneConfig
	if err := os.MkdirAll(filepath.Dir(cfgFile), 0o700); err != nil {
		return nil, loginOpts{}, err
	}
	crypt, err := newCrypt(a.runner.RclonePath, cfgFile)
	if err != nil {
		return nil, loginOpts{}, err
	}
	return d, loginOpts{Rclone: a.runner.RclonePath, Config: cfgFile, Remote: d.pair.Remote, Crypt: crypt}, nil
}

// loginAnswer turns a login result into the API answer; on done it records the
// sign-in time and asks a linked pair to sync.
func (b *daemonBackend) loginAnswer(d *pairDaemon, o loginOpts, res loginResult, err error, secret string) (api.LoginStep, error) {
	if chErr := os.Chmod(o.Config, 0o600); chErr != nil && !errors.Is(chErr, os.ErrNotExist) && err == nil {
		err = chErr
	}
	if err != nil {
		var lf *loginFailure
		if !errors.As(err, &lf) {
			raw := scrubSecrets(err.Error(), secret)
			lf = &loginFailure{Code: codeOther, Raw: raw,
				Msg: "Sign-in did not finish: " + strings.TrimRight(firstErrorLine(raw), ".") + ". Nothing was changed."}
		}
		raw := scrubSecrets(lf.Raw, secret)
		b.onb.log.Warn("sign-in failed", "pair", d.pair.Name, "code", lf.Code, "rclone", raw)
		if b.onb.sink != nil {
			b.onb.sink.store(history.Entry{Time: time.Now(), Pair: d.pair.Name, Kind: history.KindError, Op: "login", Message: clip(raw, 2000)})
		}
		if lf.fixable() {
			return api.LoginStep{}, badRequest("%s", lf.Msg)
		}
		return api.LoginStep{}, errors.New(lf.Msg)
	}
	if !res.Done {
		q := res.Question
		return api.LoginStep{State: res.State, Error: q.Error, ErrorCode: q.ErrorCode,
			Question: &api.LoginQuestion{Name: q.Name, Help: strings.TrimSpace(q.Help), Secret: q.Secret, Default: q.Default}}, nil
	}
	if d.isSignedOut() { // D-053: same Apple ID resumes, another one needs new checks
		if err := b.finishSignIn(d); err != nil {
			return api.LoginStep{}, err
		}
	}
	d.sw.mu.Lock()
	d.sw.st.AuthOKAt = time.Now()
	linked := d.sw.st.Linked
	_ = d.sw.write(d.s.Status()) // logs its own failure
	d.sw.mu.Unlock()
	if linked {
		_ = b.SyncNow(d.pair.Name) // paused: stays paused
	}
	return api.LoginStep{Done: true}, nil
}

// LoginStart signs in with the Apple ID and password. The password goes only
// to `rclone obscure -` on stdin and, obscured, into CloudFerry's own rclone
// config; it is not logged and not kept.
func (b *daemonBackend) LoginStart(ctx context.Context, name string, req api.LoginStartRequest) (api.LoginStep, error) {
	d, o, err := b.loginTarget(name)
	if err != nil {
		return api.LoginStep{}, err
	}
	id, pw := strings.TrimSpace(req.AppleID), req.Password
	req.Password = ""
	if id == "" || pw == "" {
		return api.LoginStep{}, badRequest("the Apple ID and the password are required")
	}
	if hasControl(id) || hasControl(pw) {
		return api.LoginStep{}, badRequest("the Apple ID and the password must not contain control characters")
	}
	if err := b.noteLoginID(d, id); err != nil {
		return api.LoginStep{}, err
	}
	o.AppleID, o.Password, o.Scrub = id, pw, []string{pw}
	b.onb.loginMu.Lock()
	defer b.onb.loginMu.Unlock()
	res, err := o.begin(ctx)
	return b.loginAnswer(d, o, res, err, pw)
}

// LoginContinue answers rclone's question (the 2FA code).
func (b *daemonBackend) LoginContinue(ctx context.Context, name string, req api.LoginContinueRequest) (api.LoginStep, error) {
	d, o, err := b.loginTarget(name)
	if err != nil {
		return api.LoginStep{}, err
	}
	if req.State == "" {
		return api.LoginStep{}, badRequest("state is required")
	}
	b.onb.loginMu.Lock()
	defer b.onb.loginMu.Unlock()
	res, err := o.next(ctx, req.State, req.Answer)
	return b.loginAnswer(d, o, res, err, "")
}

// linkTarget checks the pair and builds the engine's link request.
func (b *daemonBackend) linkTarget(name string) (*pairDaemon, engine.LinkRequest, error) {
	d, err := b.lookup(name)
	if err != nil {
		return nil, engine.LinkRequest{}, err
	}
	if b.onb == nil || b.check == nil {
		return nil, engine.LinkRequest{}, fmt.Errorf("%w: this daemon cannot link", api.ErrUnavailable)
	}
	if d.pair.HomeMode {
		return nil, engine.LinkRequest{}, conflictErr("%s", homeModeLinkMsg(name))
	}
	if d.isLinked() {
		return nil, engine.LinkRequest{}, conflictErr("pair %q is already linked", name)
	}
	local, problems := b.check(d.pairSnap())
	if problems != nil {
		return nil, engine.LinkRequest{}, conflictErr("pair %q is refused: %s", name, strings.Join(problems, "; "))
	}
	pp := b.onb.a.paths(name)
	return d, engine.LinkRequest{Local: local, Dest: dest(d.pairSnap()), WorkDir: pp.WorkDir, TrashRoot: pp.Trash, FiltersFile: pp.Filters, KeepBoth: keepBoth(d.pairSnap())}, nil
}

func (d *pairDaemon) isLinked() bool {
	d.sw.mu.Lock()
	defer d.sw.mu.Unlock()
	return d.sw.st.Linked
}

// LinkPreview shows what a first link would do. It runs while no sync can
// start for the pair and changes nothing except the marker file on both sides.
func (b *daemonBackend) LinkPreview(ctx context.Context, name string) (api.LinkPreview, error) {
	d, lreq, err := b.linkTarget(name)
	if err != nil {
		return api.LinkPreview{}, err
	}
	var pv engine.Preview
	var perr error
	if err := d.s.RunIdle(ctx, func() error {
		pv, perr = b.onb.a.eng().PreviewLink(ctx, lreq)
		return nil
	}); err != nil {
		return api.LinkPreview{}, fmt.Errorf("%w: waited too long for a running sync: %v", api.ErrUnavailable, err)
	}
	if perr != nil {
		if errors.Is(perr, engine.ErrAlreadyLinked) {
			return api.LinkPreview{}, conflictErr("this pair already has sync state, so it was linked before; CloudFerry cannot link a pair a second time")
		}
		return api.LinkPreview{}, fmt.Errorf("could not preview the link: %v. Nothing was uploaded, downloaded, renamed or deleted", perr)
	}
	return apiPreview(d.pair, lreq.Local, pv), nil
}

func capList(l []string) []string {
	if len(l) > api.LinkListMax {
		l = l[:api.LinkListMax]
	}
	return append([]string{}, l...)
}

func apiPreview(p config.Pair, local string, pv engine.Preview) api.LinkPreview {
	out := api.LinkPreview{Local: local, Remote: dest(p),
		Uploads: capList(pv.OnlyLocal), UploadCount: len(pv.OnlyLocal),
		Downloads: capList(pv.OnlyRemote), DownloadCount: len(pv.OnlyRemote),
		Renames: []api.LinkRename{}, RenameCount: len(pv.Differ),
		Replaced: []api.LinkReplace{}, ReplacedCount: len(pv.Replaced),
		Identical: pv.Same, CreatedRemote: pv.CreatedRemote, SizeOnly: pv.SizeOnly, Token: pv.Token}
	for i, path := range pv.Differ {
		if i == api.LinkListMax {
			break
		}
		out.Renames = append(out.Renames, api.LinkRename{Path: path, LocalBecomes: pv.LocalRenames[path]})
	}
	for i, rp := range pv.Replaced {
		if i == api.LinkListMax {
			break
		}
		out.Replaced = append(out.Replaced, api.LinkReplace{Path: rp.Path, Newer: rp.Newer})
	}
	return out
}

// LinkApply is the only daemon path that links a pair (invariant I1). The
// engine re-runs the preview and refuses unless the token still matches what
// the user saw. Everything runs while no sync can start for the pair. On
// success the state file says linked and the running syncer switches to
// linked in place, which starts its first sync.
func (b *daemonBackend) LinkApply(ctx context.Context, name, token string) (api.Pair, error) {
	d, lreq, err := b.linkTarget(name)
	if err != nil {
		return api.Pair{}, err
	}
	var res engine.Result
	var aerr error
	applied := false
	if err := d.s.RunIdle(ctx, func() error {
		if d.isLinked() { // a second click that waited for the first
			aerr = engine.ErrAlreadyLinked
			return nil
		}
		// The daemon's context, not the request's: a window that closes must not stop a link half-way.
		res, aerr = b.onb.a.eng().ApplyLink(b.onb.ctx, lreq, engine.Preview{Token: token})
		if aerr != nil || res.Outcome != engine.OK {
			return nil
		}
		applied = true
		return d.markLinked()
	}); err != nil {
		if applied {
			// ApplyLink worked but the state file could not be written.
			return api.Pair{}, fmt.Errorf("the link worked but its state could not be saved: %v. Restart CloudFerry and check the folder before linking again", err)
		}
		return api.Pair{}, fmt.Errorf("%w: waited too long for a running sync: %v", api.ErrUnavailable, err)
	}
	switch {
	case errors.Is(aerr, engine.ErrPreviewStale):
		return api.Pair{}, conflictErr("the folders changed since the preview, or the preview was not the last one; look at the preview again. Nothing was changed")
	case errors.Is(aerr, engine.ErrAlreadyLinked):
		return api.Pair{}, conflictErr("pair %q is already linked or has sync state from before; CloudFerry cannot link it a second time", name)
	case aerr != nil || res.Outcome != engine.OK:
		msg := "the link failed"
		if aerr != nil {
			msg += ": " + aerr.Error()
		} else {
			msg += ": " + describeOutcome(res.Outcome, name, d.pair.MaxDeletePercent)
			if res.Message != "" {
				msg += " (rclone said: " + res.Message + ")"
			}
		}
		if len(res.LocalRenamed) > 0 {
			msg += ". These local files were already renamed (they are intact under their new names): " + strings.Join(res.LocalRenamed, ", ")
		}
		if res.LinkStateKept != "" {
			msg += ". The incomplete link state was kept in " + res.LinkStateKept + "; trying again is safe"
		}
		return api.Pair{}, errors.New(msg + ". No file was deleted")
	}
	b.noteReplaced(name, "", res)
	return b.pair(d), nil
}

// markLinked records the first link in the state file and switches the
// running syncer to linked. If the file cannot be written nothing changes.
func (d *pairDaemon) markLinked() error {
	now := time.Now()
	d.sw.mu.Lock()
	defer d.sw.mu.Unlock()
	old := d.sw.st
	d.sw.st.Linked, d.sw.st.LinkedAt, d.sw.st.AuthOKAt = true, now, now
	if err := d.sw.write(d.s.Status()); err != nil {
		d.sw.st = old
		return err
	}
	d.s.SetLinked()
	return nil
}
