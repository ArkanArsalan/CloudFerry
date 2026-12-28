package main

// Switch the cloud of the home folder pair (FR-43). It signs out first and
// changes one config line; nothing is deleted on either side. The next sign-in
// is another account, so the sync records are moved aside then.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

// SwitchProvider makes the pair use another cloud.
func (b *daemonBackend) SwitchProvider(ctx context.Context, name, cloud string) (api.Pair, error) {
	d, err := b.lookup(name)
	if err != nil {
		return api.Pair{}, err
	}
	if b.onb == nil {
		return api.Pair{}, fmt.Errorf("%w: this daemon cannot change the cloud", api.ErrUnavailable)
	}
	if pr, ok := provider.Get(cloud); !ok || pr.AuthFlow() == "" {
		return api.Pair{}, badRequest("unknown provider %q (icloud, onedrive or gdrive)", cloud)
	}
	b.onb.addMu.Lock() // one writer of the config file
	defer b.onb.addMu.Unlock()
	cur := d.pairSnap()
	if cur.Provider == cloud {
		return b.pair(d), nil
	}
	if !cur.OwnRemote || !cur.HomeMode {
		return api.Pair{}, conflictErr("the cloud can only be changed for the pair that syncs your home folder with CloudFerry's own sign-in")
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
	cfgEditMu.Lock()
	defer cfgEditMu.Unlock()
	text, next, err := b.onb.a.editProvider(name, cloud)
	if err != nil {
		return api.Pair{}, err // refused before anything changed
	}
	if _, err := b.SignOut(ctx, name); err != nil {
		return api.Pair{}, err
	}
	d.sw.mu.Lock()
	if d.sw.st.previousAccount() == "" {
		d.sw.st.AccountID = unknownAccount // never "the same account" as what comes next
	}
	err = d.sw.write(d.s.Status())
	d.sw.mu.Unlock()
	if err != nil {
		return api.Pair{}, err
	}
	var serr error
	if err := d.s.RunIdle(ctx, func() error { serr = b.applyProvider(d, text, next); return nil }); err != nil {
		return api.Pair{}, fmt.Errorf("%w: waited too long for a running sync: %v", api.ErrUnavailable, err)
	}
	if serr != nil {
		return api.Pair{}, serr
	}
	b.onb.log.Info("switched the cloud", "pair", name, "provider", cloud)
	b.publishState(d)
	return b.pair(d), nil
}

// applyProvider writes the config and makes the running pair use it. The
// watcher keeps its ignore patterns until the next start (the filters decide
// what syncs).
func (b *daemonBackend) applyProvider(d *pairDaemon, text string, next *config.Config) error {
	a := b.onb.a
	var np config.Pair
	for _, p := range next.Pairs {
		if p.Name == d.pair.Name {
			np = p
		}
	}
	if err := writeFileAtomic(a.cfgPath, []byte(text)); err != nil {
		return fmt.Errorf("cannot write the config file %s: %w", a.cfgPath, err)
	}
	d.pmu.Lock()
	d.pair.Provider, d.pair.Remote, d.pair.ProviderIgnore = np.Provider, np.Remote, np.ProviderIgnore
	d.pmu.Unlock()
	a.setCloudMem(np)
	b.mu.Lock()
	b.cfg = next
	b.mu.Unlock()
	d.sw.mu.Lock()
	d.sw.provider, d.sw.authFail = np.Provider, nil
	d.sw.mu.Unlock()
	d.dirs.bump()
	p := d.pairSnap()
	if err := d.s.SetDest(dest(p)); err != nil {
		return err
	}
	pp := a.paths(p.Name)
	if err := os.Remove(pp.Filters); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return rclonecmd.WriteFilters(pp.Filters, p.IgnorePatterns())
}

// setCloudMem updates the cloud of the pair in the loaded configs.
func (a *app) setCloudMem(np config.Pair) {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	set := func(c *config.Config) *config.Config {
		if c == nil {
			return nil
		}
		next := *c
		next.Pairs = append([]config.Pair(nil), c.Pairs...)
		for i := range next.Pairs {
			if p := &next.Pairs[i]; p.Name == np.Name {
				p.Provider, p.Remote, p.ProviderIgnore = np.Provider, np.Remote, np.ProviderIgnore
			}
		}
		return &next
	}
	a.cfg, a.resolvedCfg = set(a.cfg), set(a.resolvedCfg)
}

// editProvider returns the config text and the parsed config with the provider
// of the pair changed; it must differ in that value (and what follows from it) only.
func (a *app) editProvider(name, cloud string) (string, *config.Config, error) {
	old, err := os.ReadFile(a.cfgPath)
	if err != nil {
		return "", nil, fmt.Errorf("cannot read the config file %s: %w", a.cfgPath, err)
	}
	oldCfg, err := config.ParseAllowEmpty(old, a.env)
	if err != nil {
		return "", nil, conflictErr("the config file %s has problems, fix it first: %v", a.cfgPath, err)
	}
	idx := -1
	for i, p := range oldCfg.Pairs {
		if p.Name == name {
			idx = i
		}
	}
	if idx < 0 {
		return "", nil, fmt.Errorf("there is no pair %q in %s", name, a.cfgPath)
	}
	text := setPairText(string(old), idx, "provider", cloud)
	next, err := config.Parse([]byte(text), a.env)
	if err != nil {
		return "", nil, conflictErr("the config file cannot take this change: %v", err)
	}
	unsafe := conflictErr("the config file could not be changed safely: edit provider by hand")
	if len(next.Pairs) != len(oldCfg.Pairs) || next.Pairs[idx].Provider != cloud {
		return "", nil, unsafe
	}
	for i := range next.Pairs {
		want := oldCfg.Pairs[i]
		if i == idx {
			got := next.Pairs[i]
			want.Provider, want.Remote, want.ProviderIgnore = got.Provider, got.Remote, got.ProviderIgnore
		}
		if fmt.Sprintf("%+v", next.Pairs[i]) != fmt.Sprintf("%+v", want) {
			return "", nil, unsafe
		}
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text, next, nil
}

// hasWork reports a check or first sync that is queued or running.
func (d *pairDaemon) hasWork() bool {
	if d.activeLabel() != "" {
		return true
	}
	d.checks.mu.Lock()
	defer d.checks.mu.Unlock()
	for _, j := range d.checks.jobs {
		if j.state == checkQueued || j.state == checkRunning {
			return true
		}
	}
	return false
}
