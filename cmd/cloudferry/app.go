package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/bezon/cloudferry/internal/config"
	"github.com/bezon/cloudferry/internal/engine/rclonecmd"
)

// setup is the loaded configuration plus the platform glue.
type setup struct {
	env     config.Env
	inner   func(string) ([]string, error)
	cfg     *config.Config
	cfgPath string
}

// app is a setup with rclone resolved; used by commands that run rclone.
type app struct {
	*setup
	runner       *rclonecmd.Runner
	rcloneConfig string         // effective rclone config file (absolute)
	resolvedCfg  *config.Config // like cfg, but with symlink-resolved Local paths
}

// cmdFlags creates a command's FlagSet with the common --config flag.
func cmdFlags(name string) (*flag.FlagSet, *string) {
	fs := newFlagSet("cloudferry " + name)
	cfg := fs.String("config", "", "config file (default <config dir>/config.toml)")
	return fs, cfg
}

const missingConfigHelp = `
Create it with something like this:

  [[pair]]
  name        = "icloud"
  local       = "~/CloudFerry"
  provider    = "icloud"
  remote      = "icloud"
  remote_path = "CloudFerry"

(The rclone remote "icloud:" must already exist: see "rclone config".)
packaging/config.example.toml in the CloudFerry sources lists every option.
`

// loadSetup loads and validates the config file. On failure it prints a
// plain-English message and returns the exit code.
func loadSetup(cmd, cfgFlag string, stderr io.Writer) (*setup, int) {
	env, inner, err := platformEnv()
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry %s: %v\n", cmd, err)
		return nil, 1
	}
	path := cfgFlag
	if path == "" {
		path = filepath.Join(env.Dirs.Config, "config.toml")
	}
	cfg, err := config.Load(path, env)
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

// prepare creates the directories (0700) and writes the filters file.
func (pp pairPaths) prepare(p config.Pair) error {
	for _, d := range []string{filepath.Dir(pp.Journal), pp.WorkDir, filepath.Dir(pp.Filters), pp.Trash, filepath.Dir(pp.State)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return rclonecmd.WriteFilters(pp.Filters, p.IgnorePatterns())
}

// resolveRclone turns daemon.rclone_path into an absolute path once.
func resolveRclone(p string) (string, error) {
	if strings.ContainsRune(p, filepath.Separator) {
		if !filepath.IsAbs(p) {
			return "", fmt.Errorf("daemon.rclone_path %q is a relative path; use an absolute path or just the program name", p)
		}
		return filepath.Clean(p), nil
	}
	lp, err := exec.LookPath(p)
	if err != nil {
		return "", fmt.Errorf("cannot find rclone (%q): install it (for example \"sudo dnf install rclone\") or set daemon.rclone_path", p)
	}
	return filepath.Abs(lp)
}

// newApp resolves rclone and its config file and prepares the safety check.
func (s *setup) newApp(ctx context.Context) (*app, error) {
	rpath, err := resolveRclone(s.cfg.Daemon.RclonePath)
	if err != nil {
		return nil, err
	}
	r := &rclonecmd.Runner{RclonePath: rpath, RcloneConfig: s.cfg.Daemon.RcloneConfig, InnerMounts: s.inner}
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
	return &app{setup: s, runner: r, rcloneConfig: rcCheck, resolvedCfg: &resolved}, nil
}

// checkPair is the runtime safety check (T-0.1.3 C3/C4/b1/b6): at link, at
// run start and before a one-shot sync. It resolves the local folder's
// symlinks (it must exist and be a directory), re-runs config.CheckLocal on
// the resolved path against the other pairs' resolved paths, refuses a
// folder containing the rclone config file and a mount point inside it.
// The returned path is what every later step must use. Any problem refuses
// the pair; the reasons are plain English.
func (a *app) checkPair(p config.Pair) (resolved string, problems []string) {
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
	for _, e := range config.CheckLocal(real, a.env, a.resolvedCfg, p.Name) {
		problems = append(problems, e.Error())
	}
	if rel, err := filepath.Rel(real, a.rcloneConfig); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		problems = append(problems, fmt.Sprintf("the local folder %s contains the rclone config file %s (it holds your cloud credentials)", real, a.rcloneConfig))
	}
	if a.inner != nil {
		mounts, err := a.inner(real)
		if err != nil {
			problems = append(problems, fmt.Sprintf("cannot read the mount table: %v", err))
		} else if len(mounts) > 0 {
			problems = append(problems, fmt.Sprintf("a mount point lies inside the local folder (%s): if it went away, its files would look deleted", strings.Join(mounts, ", ")))
		}
	}
	if len(problems) > 0 {
		return "", problems
	}
	return real, nil
}

// refuse prints why a pair cannot be used.
func refuse(w io.Writer, pair string, reasons []string) {
	fmt.Fprintf(w, "pair %q is refused:\n", pair)
	for _, r := range reasons {
		fmt.Fprintf(w, "  - %s\n", r)
	}
}

func dest(p config.Pair) string { return p.Remote + ":" + p.RemotePath }

func (a *app) request(p config.Pair, local string, pp pairPaths) rclonecmd.Request {
	return rclonecmd.Request{Local: local, Dest: dest(p), WorkDir: pp.WorkDir, TrashRoot: pp.Trash,
		FiltersFile: pp.Filters, MaxDeletePercent: p.MaxDeletePercent}
}

// describeOutcome explains a bisync outcome in plain English.
func describeOutcome(o rclonecmd.Outcome, pair string, maxDelete int) string {
	switch o {
	case rclonecmd.OK:
		return "synced"
	case rclonecmd.Retryable:
		return "the sync hit a temporary problem; nothing was lost, it can simply be tried again"
	case rclonecmd.Offline:
		return "the cloud could not be reached (no network?); nothing was changed"
	case rclonecmd.AuthRequired:
		return "the cloud service wants you to sign in again; fix the rclone remote (\"rclone config reconnect <remote>:\") and sync again"
	case rclonecmd.DeleteGuard:
		return fmt.Sprintf("blocked: this sync would delete more than %d%% of the files. Nothing was deleted. If the deletions are intended, run \"cloudferry sync --confirm-deletes %s\"", maxDelete, pair)
	case rclonecmd.LockHeld:
		return "rclone's own lock is held (another sync is running, or an earlier one crashed); it can be tried again later"
	case rclonecmd.AccessCheckFailed:
		return "the safety marker file .cloudferry-marker is missing on one side. The folder may be unmounted or emptied. Nothing was changed"
	case rclonecmd.NotLinked:
		return fmt.Sprintf("the pair has no sync state yet: run \"cloudferry link %s\"", pair)
	case rclonecmd.NeedsRepair, rclonecmd.NeedsRelink:
		return "the sync state is damaged and needs repair; nothing was changed. Stop here and ask for help rather than deleting anything"
	}
	return "the sync failed; nothing was deleted"
}
