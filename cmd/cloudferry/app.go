package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

// setup is the loaded configuration plus the platform glue.
type setup struct {
	env     config.Env
	inner   func(string) ([]string, error)
	cfg     *config.Config
	cfgPath string
	// daemon is set by "cloudferry run": it starts without a sign-in file (the
	// app creates it) and, with LoadDaemon, without pairs.
	daemon bool
}

// app is a setup with rclone resolved; used by commands that run rclone.
type app struct {
	*setup
	runner       *rclonecmd.Runner
	rcloneConfig string // effective rclone config file (absolute)

	// resolvedCfg is like cfg, but with symlink-resolved Local paths. It is
	// replaced as a whole when the daemon adds a pair, never changed in place.
	cfgMu       sync.RWMutex
	resolvedCfg *config.Config

	// syncSem limits how many pairs run a sync at the same time (see gatedEngine).
	semOnce sync.Once
	syncSem chan struct{}

	// sink is the daemon's event sink (nil outside the daemon); failed first
	// links are logged and put in the history through it.
	sink *eventSink
}

// resolved returns the current resolvedCfg.
func (a *app) resolved() *config.Config {
	a.cfgMu.RLock()
	defer a.cfgMu.RUnlock()
	return a.resolvedCfg
}

// addResolved makes pair p (with its symlink-resolved folder) known to the
// overlap check of checkPair.
func (a *app) addResolved(p config.Pair, resolvedLocal string) {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	next := *a.resolvedCfg
	next.Pairs = append(append([]config.Pair(nil), next.Pairs...), p)
	next.Pairs[len(next.Pairs)-1].Local = resolvedLocal
	a.resolvedCfg = &next
}

// cmdFlags creates a command's FlagSet with the common --config flag.
func cmdFlags(name string) (*flag.FlagSet, *string) {
	fs := newFlagSet("cloudferry " + name)
	cfg := fs.String("config", "", "config file (default <config dir>/config.toml)")
	return fs, cfg
}

const missingConfigHelp = `
Open the CloudFerry app (cloudferry-app) to connect iCloud, OneDrive or Google Drive and choose the
folder (default "Fedora Link"), or run "cloudferry login".

To set it up by hand, create the config file with something like this:

  [[pair]]
  name        = "icloud"
  local       = "~/Fedora Link"
  provider    = "icloud"
  remote      = "icloud"
  remote_path = "Fedora Link"

(Advanced: "remote" can name an existing rclone remote instead.)
packaging/config.example.toml in the CloudFerry sources lists every option.
`

// loadSetup loads and validates the config file. On failure it prints a
// plain-English message and returns the exit code.
func loadSetup(cmd, cfgFlag string, stderr io.Writer) (*setup, int) {
	return loadSetupWith(cmd, cfgFlag, stderr, config.Load)
}

// loadSetupWith is loadSetup with the loader to use (config.LoadDaemon for "run").
func loadSetupWith(cmd, cfgFlag string, stderr io.Writer, load func(string, config.Env) (*config.Config, error)) (*setup, int) {
	env, inner, err := platformEnv()
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry %s: %v\n", cmd, err)
		return nil, 1
	}
	path := cfgFlag
	if path == "" {
		path = filepath.Join(env.Dirs.Config, "config.toml")
	}
	cfg, err := load(path, env)
	if err != nil {
		var ve *config.ValidationError
		switch {
		case errors.Is(err, fs.ErrNotExist):
			fmt.Fprintf(stderr, "cloudferry %s: there is no config file at %s\n%s", cmd, path, missingConfigHelp)
		case errors.As(err, &ve):
			fmt.Fprintf(stderr, "cloudferry %s: the config file has problems:\n%s\n", cmd, ve.Error())
		default:
			fmt.Fprintf(stderr, "cloudferry %s: cannot read the config file %s: %v\n", cmd, path, err)
		}
		return nil, 1
	}
	return &setup{env: env, inner: inner, cfg: cfg, cfgPath: path}, 0
}

// pair finds a configured pair by name.
func (s *setup) pair(name string) (config.Pair, error) {
	var names []string
	for _, p := range s.cfg.Pairs {
		if p.Name == name {
			return p, nil
		}
		names = append(names, p.Name)
	}
	return config.Pair{}, fmt.Errorf("there is no pair %q in %s (pairs: %s)", name, s.cfgPath, strings.Join(names, ", "))
}

// pairPaths are the per-pair files and directories (D-031).
type pairPaths struct{ Journal, WorkDir, Filters, Trash, State, Lock string }

func (s *setup) paths(name string) pairPaths {
	d := s.env.Dirs
	return pairPaths{
		Journal: filepath.Join(d.State, "journal", name+".jsonl"),
		WorkDir: filepath.Join(d.State, "engine", name),
		Filters: filepath.Join(d.State, "filters", name+".txt"),
		Trash:   filepath.Join(d.Data, "trash", name),
		State:   filepath.Join(d.State, "pairs", name+".json"),
		Lock:    lockPath(d.Runtime, name),
	}
}

// prepare creates the directories (0700) and writes the filters file. For a
// linked pair the file is never rewritten: bisync stores its hash at link
// time, so changed ignore rules are refused (D-034).
func (pp pairPaths) prepare(p config.Pair, linked bool) error {
	for _, d := range []string{filepath.Dir(pp.Journal), pp.WorkDir, filepath.Dir(pp.Filters), pp.Trash, filepath.Dir(pp.State)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	if linked {
		want, err := rclonecmd.FiltersContent(p.IgnorePatterns())
		if err != nil {
			return err
		}
		old, err := os.ReadFile(pp.Filters)
		want = engine.KeepShortcutRules(want, old)
		switch {
		case errors.Is(err, os.ErrNotExist):
			// nothing to protect; written below
		case err != nil:
			return err
		case bytes.Equal(old, want):
			return nil // as the link left it, with what the link added
		case !(p.HomeMode && otherProviderFilters(p, old)):
			return filtersChangedError(p.Name, old, want)
		}
	}
	return rclonecmd.WriteFilters(pp.Filters, p.IgnorePatterns())
}

// otherProviderFilters reports filters that differ only by the cloud: a switch
// of provider that a crash interrupted before they were written.
func otherProviderFilters(p config.Pair, old []byte) bool {
	for _, name := range provider.Names() {
		pr, _ := provider.Get(name)
		q := p
		q.ProviderIgnore = pr.ExtraIgnores()
		if b, err := rclonecmd.FiltersContent(q.IgnorePatterns()); err == nil && bytes.Equal(b, old) {
			return true
		}
	}
	return false
}

// filtersChangedError names the patterns added to and removed from the
// ignore list since the pair was linked.
func filtersChangedError(name string, old, want []byte) error {
	patterns := func(b []byte) map[string]bool {
		m := map[string]bool{}
		for _, l := range strings.Split(string(b), "\n") {
			if t, ok := strings.CutPrefix(l, "- "); ok && !strings.HasSuffix(t, "/**") {
				m[t] = true
			}
		}
		return m
	}
	o, n := patterns(old), patterns(want)
	var added, removed []string
	for k := range n {
		if !o[k] {
			added = append(added, k)
		}
	}
	for k := range o {
		if !n[k] {
			removed = append(removed, k)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	msg := fmt.Sprintf("the ignore rules for pair %s changed since it was linked; v0.1 cannot re-link yet: restore the previous ignore list in the config", name)
	if len(added) > 0 {
		msg += "; added: " + strings.Join(added, ", ")
	}
	if len(removed) > 0 {
		msg += "; removed: " + strings.Join(removed, ", ")
	}
	return errors.New(msg)
}

// resolveRclone turns daemon.rclone_path into an absolute path once.
func resolveRclone(p string) (string, error) {
	if strings.ContainsRune(p, filepath.Separator) {
		if !filepath.IsAbs(p) {
			return "", fmt.Errorf("daemon.rclone_path %q is a relative path; use an absolute path or just the program name", p)
		}
		return filepath.Clean(p), nil
	}
	if p == "rclone" {
		if b := bundledRclone(); b != "" {
			return b, nil
		}
	}
	lp, err := exec.LookPath(p)
	if err != nil {
		return "", fmt.Errorf("cannot find rclone (%q): reinstall CloudFerry from a release download, install rclone 1.69 or newer, or set daemon.rclone_path", p)
	}
	return filepath.Abs(lp)
}

// bundledRclone returns <prefix>/lib/cloudferry/rclone, the copy shipped next
// to <prefix>/bin/cloudferry, or "" when there is no executable regular file there.
func bundledRclone() string {
	exe, err := executablePath()
	if err != nil {
		return ""
	}
	// Resolve symlinks so a /usr/bin symlink finds the real install prefix.
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return ""
	}
	b := filepath.Join(filepath.Dir(exe), "..", "lib", "cloudferry", "rclone")
	fi, err := os.Stat(b)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode()&0o111 == 0 {
		return ""
	}
	return b
}

// newApp resolves rclone and its config file and prepares the safety check.
func (s *setup) newApp(ctx context.Context) (*app, error) {
	rpath, err := resolveRclone(s.cfg.Daemon.RclonePath)
	if err != nil {
		return nil, err
	}
	if s.cfg.Daemon.OwnConfig && !s.daemon {
		if _, err := os.Stat(s.cfg.Daemon.RcloneConfig); err != nil {
			return nil, fmt.Errorf("there is no CloudFerry sign-in yet (%s does not exist): run \"cloudferry login <pair>\" first", s.cfg.Daemon.RcloneConfig)
		}
	}
	r := &rclonecmd.Runner{RclonePath: rpath, RcloneConfig: s.cfg.Daemon.RcloneConfig, InnerMounts: s.inner, Shortcuts: shortcutFolders}
	if s.cfg.Daemon.OwnConfig { // own-config mode only: advanced mode never gets the flag (D-035)
		if r.PasswordCommand, err = ownPassCmd(s.cfg.Daemon.RcloneConfig); err != nil {
			return nil, err
		}
	}
	rc, err := r.ConfigFile(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot ask rclone for its config file: %w", err)
	}
	r.RcloneConfig = rc // explicit from now on

	// The config file may be reached through a symlink: compare resolved.
	rcCheck := rc
	if real, err := filepath.EvalSymlinks(filepath.Dir(rc)); err == nil {
		rcCheck = filepath.Join(real, filepath.Base(rc))
	}
	resolved := *s.cfg
	resolved.Daemon.RcloneConfig = rcCheck
	resolved.Pairs = append([]config.Pair(nil), s.cfg.Pairs...)
	for i, p := range resolved.Pairs {
		if real, err := filepath.EvalSymlinks(p.Local); err == nil {
			resolved.Pairs[i].Local = real
		}
	}
	a := &app{setup: s, runner: r, rcloneConfig: rcCheck, resolvedCfg: &resolved}
	r.DuplicatePlace, r.FoldsCapitals = a.duplicatePlace, a.foldsCapitals
	return a, nil
}

// checkPair is the runtime safety check (T-0.1.3 C3/C4/b1/b6): at link, at
// run start and before a one-shot sync. It resolves the local folder's
// symlinks (it must exist and be a directory), re-runs config.CheckLocal on
// the resolved path against the other pairs' resolved paths, refuses a
// folder containing the rclone config file and a mount point inside it.
// The returned path is what every later step must use. Any problem refuses
// the pair; the reasons are plain English.
func (a *app) checkPair(p config.Pair) (resolved string, problems []string) {
	if p.HomeMode {
		return a.checkHomePair(p)
	}
	real, err := filepath.EvalSymlinks(p.Local)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", []string{fmt.Sprintf("the local folder %s does not exist: create it first (for example \"mkdir -p %s\")", p.Local, p.Local)}
		}
		return "", []string{fmt.Sprintf("cannot resolve the local folder %s: %v", p.Local, err)}
	}
	if fi, err := os.Stat(real); err != nil || !fi.IsDir() {
		return "", []string{fmt.Sprintf("the local path %s is not a folder", real)}
	}
	problems = a.localProblems(real, p.Name, func(found []string) ([]string, error) {
		st, err := readState(a.paths(p.Name).State)
		if err != nil {
			return nil, err
		}
		return linkLeavesOut(st.Linked, a.paths(p.Name).Filters, found)
	}, engine.RemedyPair)
	problems = append(problems, a.homeFolderOverlaps(real, p.Name)...) // not in localProblems: checkHome uses that for the home folders themselves
	if len(problems) > 0 {
		return "", problems
	}
	return real, nil
}

// checkHomePair is checkPair for a home mode pair (D-048): its local folder
// must still be the user's home folder, a plain folder, and pass the home
// folder rules of config.CheckHomeLocal. Mount points inside it are not looked
// at: only the files directly in it and the switched-on folders (each checked
// by checkHome) are ever read.
func (a *app) checkHomePair(p config.Pair) (string, []string) {
	real, err := filepath.EvalSymlinks(p.Local)
	if err != nil {
		return "", []string{fmt.Sprintf("cannot resolve your home folder %s: %v", p.Local, err)}
	}
	realHome, err := filepath.EvalSymlinks(a.env.Dirs.Home)
	if err != nil || realHome != real {
		return "", []string{fmt.Sprintf("the local side of a home mode pair must be your home folder %s, not %s", a.env.Dirs.Home, real)}
	}
	if fi, err := os.Stat(real); err != nil || !fi.IsDir() {
		return "", []string{fmt.Sprintf("the local path %s is not a folder", real)}
	}
	var problems []string
	for _, e := range config.CheckHomeLocal(real, a.env, a.resolved()) {
		problems = append(problems, e.Error())
	}
	if len(problems) > 0 {
		return "", problems
	}
	return real, nil
}

// localProblems are the safety problems of a resolved local folder: the
// config rules (overlap with CloudFerry's dirs and with every pair except
// self), the rclone config file inside it and a mount point inside it. leftOut
// is what of the shortcuts of Windows found in the folder its link leaves out,
// and remedy how the folder gets a new first link; both are used only when
// there is something inside.
func (a *app) localProblems(real, self string, leftOut func(found []string) ([]string, error), remedy string) (problems []string) {
	for _, e := range config.CheckLocal(real, a.env, a.resolved(), self) {
		problems = append(problems, e.Error())
	}
	if rel, err := filepath.Rel(real, a.rcloneConfig); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		problems = append(problems, fmt.Sprintf("the local folder %s contains the rclone config file %s (it holds your cloud credentials)", real, a.rcloneConfig))
	}
	if a.inner == nil {
		return problems
	}
	mounts, err := a.inner(real)
	if err != nil {
		return append(problems, fmt.Sprintf("cannot read the mount table: %v", err))
	}
	mounts, later, err := leaveOutShortcuts(mounts, real, leftOut)
	if err != nil {
		return append(problems, fmt.Sprintf("cannot check the shortcuts in the local folder: %v", err))
	}
	if len(later) > 0 {
		problems = append(problems, engine.LaterShortcuts(later, remedy))
	}
	if len(mounts) > 0 {
		problems = append(problems, fmt.Sprintf("a mount point lies inside the local folder (%s): if it went away, its files would look deleted", strings.Join(mounts, ", ")))
	}
	return problems
}

// leaveOutShortcuts takes out of mounts the shortcuts of Windows that lie in
// real and that the link of the folder leaves out, and also, as later, those
// that are there but not left out.
func leaveOutShortcuts(mounts []string, real string, leftOut func(found []string) ([]string, error)) (stop, later []string, err error) {
	if len(mounts) == 0 || shortcutFolders == nil {
		return mounts, nil, nil
	}
	found, err := shortcutFolders(real)
	if err != nil {
		return nil, nil, err
	}
	ruled, err := leftOut(found)
	if err != nil {
		return nil, nil, err
	}
	stop = engine.WithoutShortcuts(mounts, real, found, ruled)
	later = engine.ShortcutsAmong(stop, real, found)
	return slices.DeleteFunc(stop, func(m string) bool { return slices.Contains(later, m) }), later, nil
}

// linkLeavesOut is what of found a link leaves out: all of it before the first
// link, which lists them in its filters file, and then what that file lists.
func linkLeavesOut(linked bool, filters string, found []string) ([]string, error) {
	if !linked {
		return found, nil
	}
	b, err := os.ReadFile(filters)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return engine.ShortcutRuleNames(b), err
}

// within reports whether path p is dir or lies inside it.
func within(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// homeFolderOverlaps refuses an ordinary pair whose local folder is equal to,
// inside or around a home folder that a home mode pair has switched on (D-048):
// both pairs would sync the same files.
func (a *app) homeFolderOverlaps(real, self string) (problems []string) {
	cfg := a.resolved()
	if cfg == nil {
		return nil
	}
	for _, o := range cfg.Pairs {
		if !o.HomeMode || o.Name == self {
			continue
		}
		st, err := (units.Store{Dir: a.paths(o.Name).WorkDir}).Load()
		if err != nil {
			continue
		}
		for _, u := range st.Units {
			if !u.On || u.Home == "" {
				continue
			}
			if within(u.Home, real) || within(real, u.Home) {
				problems = append(problems, fmt.Sprintf("%s overlaps the home folder %s that pair %q syncs: switch that folder off first", real, u.Home, o.Name))
			}
		}
	}
	return problems
}

// checkHome is the path check of a home folder (D-046), run at switch-on and
// before every run of its unit: ~/<name> must be a plain, visible, direct
// child of the home folder (no symlink), pass the pair's local-folder checks
// (no mount point or mount inside, no overlap with CloudFerry's dirs or any
// pair's local folder) and not overlap another home folder unit. It returns
// the resolved path.
func (a *app) checkHome(pairWorkDir, name string) (string, error) {
	if name == "" { // the files directly in the home folder (home mode root unit)
		for _, pr := range a.resolved().Pairs { // includes pairs added while the daemon runs
			if a.paths(pr.Name).WorkDir == pairWorkDir && pr.HomeMode {
				real, probs := a.checkHomePair(pr)
				if len(probs) > 0 {
					return "", fmt.Errorf("%s", strings.Join(probs, "; "))
				}
				return real, nil
			}
		}
		return "", errors.New("the files in the home folder can only be synced by a home mode pair")
	}
	if name == "" || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/\\\x00") {
		return "", fmt.Errorf("%q is not a visible folder directly in your home folder", name)
	}
	home := a.env.Dirs.Home
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return "", fmt.Errorf("cannot resolve your home folder: %v", err)
	}
	p := filepath.Join(home, name)
	if isMountPoint(p) { // from the mount table: a mounted drive is not touched
		return "", fmt.Errorf("%s is a mounted drive or network folder; CloudFerry does not sync it", p)
	}
	fi, err := os.Lstat(p)
	switch {
	case err != nil:
		return "", fmt.Errorf("cannot use %s: %v", p, err)
	case fi.Mode()&os.ModeSymlink != 0:
		return "", fmt.Errorf("%s is a symbolic link: only plain folders can be switched on", p)
	case !fi.IsDir():
		return "", fmt.Errorf("%s is not a folder", p)
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", fmt.Errorf("cannot resolve %s: %v", p, err)
	}
	if filepath.Dir(real) != realHome || filepath.Base(real) != name {
		return "", fmt.Errorf("%s is not a direct child of your home folder %s", real, realHome)
	}
	if probs := a.localProblems(real, "", func(found []string) ([]string, error) {
		st, err := units.Store{Dir: pairWorkDir}.Load()
		if err != nil {
			return nil, err
		}
		linked := slices.ContainsFunc(st.Units, func(u units.Unit) bool { return u.Folder == name && u.Linked })
		// The pair's work dir is named after the pair (see paths).
		return linkLeavesOut(linked, units.FiltersFile(a.paths(filepath.Base(pairWorkDir)).Filters, name), found)
	}, engine.RemedyFolder); len(probs) > 0 {
		return "", fmt.Errorf("%s is refused: %s", real, strings.Join(probs, "; "))
	}
	self := ""
	for _, pr := range a.cfg.Pairs {
		pp := a.paths(pr.Name)
		if pp.WorkDir == pairWorkDir {
			self = pr.Name
		}
	}
	for _, pr := range a.cfg.Pairs {
		st, err := units.Store{Dir: a.paths(pr.Name).WorkDir}.Load()
		if err != nil {
			continue
		}
		for _, u := range st.Units {
			if u.Home == "" || !u.On || (pr.Name == self && u.Folder == name) {
				continue
			}
			if pathsOverlap(real, u.Home) {
				return "", fmt.Errorf("%s overlaps the home folder %s that pair %q already syncs", real, u.Home, pr.Name)
			}
		}
	}
	return real, nil
}

// pathsOverlap reports whether a and b are equal or one is inside the other.
func pathsOverlap(a, b string) bool {
	in := func(p, base string) bool {
		rel, err := filepath.Rel(base, p)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return in(a, b) || in(b, a)
}

// refuse prints why a pair cannot be used.
func refuse(w io.Writer, pair string, reasons []string) {
	fmt.Fprintf(w, "pair %q is refused:\n", pair)
	for _, r := range reasons {
		fmt.Fprintf(w, "  - %s\n", r)
	}
}

// authHelp is what to tell the user when a pair needs a new sign-in: for a
// pair in CloudFerry's own rclone config, the login command; otherwise the
// provider's text.
func authHelp(p config.Pair) string {
	if p.OwnRemote {
		return fmt.Sprintf("Open CloudFerry and choose \"Sign in again\" (or run \"cloudferry login %s\").", p.Name)
	}
	if pr, ok := provider.Get(p.Provider); ok {
		return pr.AuthHelp()
	}
	return ""
}

// failureText is what to say about a run that did not end OK, and what rclone
// said about it. The reason of a DuplicateNames stop or of a held file is
// CloudFerry's own message: it stands alone, without its last period so that
// more can follow.
func failureText(res engine.Result, pair string, maxDelete int) (what, rcloneSaid string) {
	if (res.Outcome == engine.DuplicateNames || res.InUse) && res.Message != "" {
		return strings.TrimSuffix(res.Message, "."), ""
	}
	return describeOutcome(res.Outcome, pair, maxDelete), res.Message
}

// providerOf is the provider of the pair that dest is of, "" if none is known.
func (a *app) providerOf(dest string) string {
	cfg := a.resolved()
	if cfg == nil {
		cfg = a.cfg
	}
	remote, _, _ := strings.Cut(dest, ":")
	for _, p := range cfg.Pairs {
		if p.Remote == remote {
			return p.Provider
		}
	}
	return ""
}

// duplicatePlace names the cloud folder of dest for the message about two
// items with one name (rclonecmd.Runner.DuplicatePlace): "" for a pair on a
// cloud that does not allow them. Any other dest stops on a duplicate.
func (a *app) duplicatePlace(dest string) string {
	switch name := a.providerOf(dest); name {
	case "icloud", "onedrive":
		// Where capitals do not tell names apart, rclone's duplicate lines
		// count on these clouds too (D-080 b).
		if pr, ok := provider.Get(name); ok && engine.CaseBlind {
			return pr.Label() + " folder"
		}
		return ""
	case "gdrive":
		return "Google Drive folder"
	}
	return "cloud folder"
}

// foldsCapitals reports whether the cloud of dest takes two names that differ
// only in capitals for one (rclonecmd.Runner.FoldsCapitals).
func (a *app) foldsCapitals(dest string) bool {
	name := a.providerOf(dest)
	return name == "icloud" || name == "onedrive"
}

// eng is the engine every pair is synced through: the rclone runner wrapped
// by the sync-units engine, which passes whole-pair mode through unchanged.
func (a *app) eng() engine.Engine {
	a.semOnce.Do(func() { a.syncSem = make(chan struct{}, maxConcurrentSyncs) })
	u := units.New(a.runner)
	u.HomeCheck, u.Lister, u.HomeDir = a.checkHome, a.runner, a.env.Dirs.Home
	if a.sink != nil {
		u.OnLinkFailed = func(workDir, folder string, le *units.LinkError) {
			a.sink.reportLinkFailure(filepath.Base(workDir), folder, le) // the work dir is named after the pair
		}
	}
	return homeGuard{gatedEngine{u, a.syncSem}, a}
}

// homeGuard makes the whole-pair engine calls fail closed for a home mode pair
// (D-048): unless its units state exists and says home mode, nothing may run,
// because a whole-mode run would sync every file of ~ (.ssh and all).
type homeGuard struct {
	engine.Engine
	a *app
}

// check refuses a whole-pair call for the home mode pair whose work dir it is.
func (g homeGuard) check(workDir string) error {
	cfg := g.a.resolved()
	if cfg == nil {
		cfg = g.a.cfg
	}
	for _, pr := range cfg.Pairs { // D-053: a signed-out pair never runs (fail closed)
		if pp := g.a.paths(pr.Name); pp.WorkDir == workDir {
			st, err := readState(pp.State)
			if err != nil || st.SignedOut || st.Unchecked {
				return fmt.Errorf("%w: pair %q is signed out of %s (or its state cannot be read); sign in first", engine.ErrCannotRun, pr.Name, cloudName(pr.Provider))
			}
			if st.CloudMove != nil { // D-054: never sync while a rename is unresolved
				return fmt.Errorf("%w: pair %q has an unfinished %s folder rename; restart CloudFerry to finish it", engine.ErrCannotRun, pr.Name, cloudName(pr.Provider))
			}
		}
	}
	for _, pr := range cfg.Pairs {
		if !pr.HomeMode || g.a.paths(pr.Name).WorkDir != workDir {
			continue
		}
		st, err := (units.Store{Dir: workDir}).Load()
		if err != nil {
			return fmt.Errorf("%w: %v", engine.ErrCannotRun, err)
		}
		if st.Mode != units.ModeUnits || !st.HomeMode {
			return fmt.Errorf("%w: pair %q syncs your home folder but is not set up for home mode yet; start CloudFerry (cloudferry run) and switch folders on with \"cloudferry folders home on %s <folder>\"", engine.ErrCannotRun, pr.Name, pr.Name)
		}
	}
	return nil
}

func (g homeGuard) Sync(ctx context.Context, req engine.Request) (engine.Result, error) {
	if err := g.check(req.WorkDir); err != nil {
		return engine.Result{}, err
	}
	return g.Engine.Sync(ctx, req)
}

func (g homeGuard) PreviewLink(ctx context.Context, req engine.LinkRequest) (engine.Preview, error) {
	if err := g.check(req.WorkDir); err != nil {
		return engine.Preview{}, err
	}
	return g.Engine.PreviewLink(ctx, req)
}

func (g homeGuard) ApplyLink(ctx context.Context, req engine.LinkRequest, p engine.Preview) (engine.Result, error) {
	if err := g.check(req.WorkDir); err != nil {
		return engine.Result{}, err
	}
	return g.Engine.ApplyLink(ctx, req, p)
}

func dest(p config.Pair) string { return p.Remote + ":" + p.RemotePath }

func (a *app) request(p config.Pair, local string, pp pairPaths) engine.Request {
	return engine.Request{Local: local, Dest: dest(p), WorkDir: pp.WorkDir, TrashRoot: pp.Trash,
		FiltersFile: pp.Filters, MaxDeletePercent: p.MaxDeletePercent, KeepBoth: keepBoth(p)}
}

// keepBoth reports whether the pair keeps both versions of a file changed on
// both sides (config conflicts = "keep-both", D-051) instead of the newer one.
func keepBoth(p config.Pair) bool { return p.Conflicts == config.ConflictsKeepBoth }

// describeOutcome explains a bisync outcome in plain English.
func describeOutcome(o engine.Outcome, pair string, maxDelete int) string {
	switch o {
	case engine.OK:
		return "synced"
	case engine.Retryable:
		return "the sync hit a temporary problem; nothing was lost, it can simply be tried again"
	case engine.Offline:
		return "the cloud could not be reached (no network?); nothing was changed"
	case engine.AuthRequired:
		return "the cloud service wants you to sign in again; fix the rclone remote (\"rclone config reconnect <remote>:\") and sync again"
	case engine.KeyUnavailable:
		return rclonecmd.KeyUnavailableMessage
	case engine.KeyMissing:
		return rclonecmd.KeyMissingMessage
	case engine.DeleteGuard:
		return fmt.Sprintf("blocked: this sync would delete more than %d%% of the files. Nothing was deleted. If the deletions are intended, run \"cloudferry sync --confirm-deletes %s\"", maxDelete, pair)
	case engine.PartlyBlocked:
		return "some folders need you (stopped by the delete guard, missing, or two files with one name); the other folders were synced"
	case engine.DuplicateNames:
		return "two items in one folder have the same name. Rename one, then sync or check this folder again. Until then it stays stopped"
	case engine.LockHeld:
		return "rclone's own lock is held (another sync is running, or an earlier one crashed); it can be tried again later"
	case engine.AccessCheckFailed:
		return "the safety marker file .cloudferry-marker is missing on one side. The folder may be unmounted or emptied. Nothing was changed"
	case engine.NotLinked:
		return fmt.Sprintf("the pair has no sync state yet: run \"cloudferry link %s\"", pair)
	case engine.NeedsRepair, engine.NeedsRelink:
		return "the sync state is damaged and needs repair; nothing was changed. Stop here and ask for help rather than deleting anything"
	}
	return "the sync failed; nothing was deleted"
}
