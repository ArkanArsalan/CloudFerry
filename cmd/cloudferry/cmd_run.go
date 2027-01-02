package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/filestatus"
	"github.com/ArkanArsalan/CloudFerry/internal/history"
	"github.com/ArkanArsalan/CloudFerry/internal/ipc"
	"github.com/ArkanArsalan/CloudFerry/internal/journal"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

const runSynopsis = "cloudferry run [--config file]"

// cmdRun is the daemon in the foreground: SIGINT or SIGTERM stops it cleanly.
func cmdRun(args []string, stdout, stderr io.Writer) int {
	ctx, cancel := signalContext()
	defer cancel()
	ctx, stop := stopContext(ctx)
	defer stop()
	return runDaemon(ctx, args, stdout, stderr)
}

// stateWriter records one pair's status in its state file and logs state
// changes. File writes are limited to one per second unless the state
// changed.
type stateWriter struct {
	mu        sync.Mutex
	log       *slog.Logger
	path      string
	name      string
	st        pairState // linked flag and time are fixed while the daemon runs
	w         *watcher.Watcher
	lastWrite time.Time
	lastKey   string
	logged    map[string]bool
	watchFail string // set when the watcher stopped with an error
	// signOutNote is shown instead of signedOutReason after a sign-out that set the config aside (not persisted).
	signOutNote string
	// authFail is set when a cloud call outside a sync needs a new sign-in (not persisted).
	authFail *authFail

	rules    *notifyRules // nil: notifications are off
	provider string
	// rcloneConf is CloudFerry's own rclone config, for own_key.
	rcloneConf string
}

func (sw *stateWriter) onChange(st syncer.Status) {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	key := string(st.State) + "|" + st.Reason + "|" + st.Outcome
	changed := key != sw.lastKey
	if changed {
		sw.lastKey = key
		attrs := []any{"pair", sw.name, "state", string(st.State), "pending", st.Pending}
		if st.Reason != "" {
			attrs = append(attrs, "reason", st.Reason)
		}
		if st.Outcome != "" {
			attrs = append(attrs, "last_result", st.Outcome)
		}
		level := slog.LevelInfo
		if st.State == syncer.StateBlocked || st.State == syncer.StateAuthRequired {
			level = slog.LevelWarn
		}
		sw.log.Log(context.Background(), level, "pair state", attrs...)
	}
	sw.warnWatcher()
	sw.rules.onStatus(sw.name, st)
	if !sw.st.SignedOut {
		sw.rules.checkAuthAge(sw.name, sw.provider, sw.st.authOK(), st)
	}
	if changed || time.Since(sw.lastWrite) >= time.Second {
		sw.write(st)
	}
}

// warnWatcher logs each folder the watcher skipped or could not read, once.
func (sw *stateWriter) warnWatcher() {
	for _, f := range []struct {
		what  string
		items []string
	}{{"skipped folder (on another device or filesystem)", sw.w.Skipped()}, {"unreadable folder", sw.w.Unreadable()}} {
		for _, it := range f.items {
			if k := f.what + it; !sw.logged[k] {
				sw.logged[k] = true
				sw.log.Warn("watcher: "+f.what, "pair", sw.name, "folder", it)
			}
		}
	}
}

func (sw *stateWriter) write(st syncer.Status) error {
	sw.lastWrite = time.Now()
	if sw.watchFail != "" {
		st.Reason = sw.watchFail
	}
	sw.st.Status = &st
	sw.st.WatchSkipped, sw.st.WatchUnreadable, sw.st.WatchError = sw.w.Skipped(), sw.w.Unreadable(), sw.w.LastError()
	err := writeState(sw.path, sw.st)
	if err != nil {
		sw.log.Error("cannot write the state file", "pair", sw.name, "error", err.Error())
	}
	return err
}

// pairDaemon is everything one pair owns while the daemon runs.
type pairDaemon struct {
	pair config.Pair
	lock *pairLock
	j    *journal.Journal
	w    *watcher.Watcher
	s    *syncer.Syncer
	sw   *stateWriter

	trashRoot string // the pair's local trash (API: list and restore)
	ft        *filestatus.Tracker
	clashes   *nameClashes // start-up scan for NFC/NFD name clashes
	workDir   string       // the pair's state directory (folder switches)
	homes     *homeMounts  // switched-on home folders (D-046)
	hw        *homeWatch   // watchers of the home folders
	dirs      dirsCache    // the cloud top-level listing of a home mode pair (D-048)
	links     linkQueue    // first links of home folders, run in the background (linkjobs.go)
	checks    checkQueue   // checks before a first link, run in the background (checkjobs.go)
	jobs      cloudJobs    // transfers of the Cloud tab (cloudjobs.go)

	signingOut    atomic.Bool  // a sign-out is in progress (signout.go)
	changingCloud atomic.Bool  // a rename or switch of the iCloud folder is in progress (cloudfolder.go)
	signingIn     atomic.Bool  // a sign-in is running; Unchecked is then not shown as an error
	pmu           sync.RWMutex // guards pair.RemotePath, Provider, Remote and ProviderIgnore (use pairSnap)
}

func (d *pairDaemon) close() {
	d.j.Close()
	d.lock.Release()
}

// prepareDaemon checks one pair and builds its parts; nothing runs yet. The
// error is plain English ready to log.
func (a *app) prepareDaemon(p config.Pair, log *slog.Logger, repair bool, sink *eventSink, rules *notifyRules) (*pairDaemon, error) {
	pp := a.paths(p.Name)
	lock, err := lockPair(a.env.Dirs.Runtime, p.Name, "run")
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*pairDaemon, error) { lock.Release(); return nil, err }

	local, problems := a.checkPair(p)
	if problems != nil {
		return fail(fmt.Errorf("refused: %s", strings.Join(problems, "; ")))
	}
	if p.HomeMode {
		if err := initHomeMode(pp); err != nil {
			return fail(err)
		}
	}
	st, err := readState(pp.State)
	if err != nil {
		return fail(err)
	}
	p, st = a.resolveCloudMove(p, st, log) // D-054: finish or roll back a rename a crash left behind
	if st.CloudMove != nil {
		st.Paused = true // never sync while a rename is unresolved
	}
	if err := pp.prepare(p, st.Linked); err != nil {
		return fail(err)
	}
	j, err := journal.Open(pp.Journal)
	if err != nil {
		return fail(fmt.Errorf("cannot open the change journal: %w", err))
	}
	if j.Damaged() {
		log.Warn("the change journal was damaged; the next sync will treat everything as changed", "pair", p.Name)
	}
	var w *watcher.Watcher
	if p.HomeMode { // D-048: only the top level of ~, never hidden entries; the folders switched on have their own watchers
		w, err = watcher.NewShallow(local, append(p.IgnorePatterns(), ".*"))
	} else {
		w, err = watcher.New(local, p.IgnorePatterns())
	}
	if err != nil {
		j.Close()
		return fail(fmt.Errorf("cannot watch the local folder: %w", err))
	}
	w.SkipMount = mountLookup()
	sw := &stateWriter{log: log, path: pp.State, name: p.Name, st: st, w: w, logged: map[string]bool{}, rules: rules, provider: p.Provider,
		rcloneConf: filepath.Join(a.env.Dirs.Config, config.OwnConfigName)}
	cfg := syncer.Config{AuthHelp: authHelp(p),
		Name: p.Name, Request: a.request(p, local, pp),
		Debounce: p.Debounce, MaxWait: p.MaxWait, PollInterval: p.PollInterval,
		Linked: st.Linked, Paused: st.Paused || st.SignedOut || st.Unchecked, OnChange: sw.onChange,
		DuplicateStop: duplicateStop(st.Status),
		OnPanic: func(where string, v any, stack []byte) {
			log.Error("internal error: a panic was recovered; the other folders keep running", "pair", p.Name, "where", where, "panic", fmt.Sprint(v), "stack", string(stack))
		},
	}
	homes := newHomeMounts(pp.WorkDir)
	ft := newTracker(p, local, pp, sink, homes)
	pd := &pairDaemon{pair: p, trashRoot: pp.Trash, w: w, sw: sw, ft: ft, workDir: pp.WorkDir, homes: homes}
	pd.checks.load(pp.WorkDir)
	var sinkEvent func(string, any)
	if sink != nil {
		sinkEvent = sink.handler(p.Name, func() api.Pair { return pairOf(pd) })
	}
	// setErrs shows rclone's last error paths plus the clashing names; with
	// keep it reuses the last rclone paths.
	var errMu sync.Mutex
	var lastErrs []string
	var clashes *nameClashes
	setErrs := func(errs []string, keep bool) {
		errMu.Lock()
		defer errMu.Unlock()
		if !keep {
			lastErrs = errs
		}
		ft.SetErrors(append(slices.Clone(lastErrs), clashes.Paths()...))
	}
	// Names that rclone cannot tell apart (NFC vs NFD) are reported, never renamed.
	clashes = newNameClashes(local, func(dir, name string) {
		msg := clashMessage(dir, name)
		log.Warn(msg, "pair", p.Name)
		if sinkEvent != nil {
			sinkEvent("error", msg) // an error event and a history entry
		}
		rules.onNameClash(p.Name, dir, name, msg)
	}, func([]string) { setErrs(nil, true) })
	cfg.OnResult = func(r engine.Result, err error) {
		if err != nil {
			return
		}
		if r.Outcome == engine.OK || r.Outcome == engine.PartlyBlocked || r.Outcome == engine.DuplicateNames {
			pd.clearAuthFail()
		}
		setErrs(r.ErrorPaths, false)
		for _, t := range r.Transfers {
			if t.Op == engine.OpConflict {
				ft.AddConflict(t.Path, t.Copy)
			}
		}
	}
	cfg.OnEvent = func(kind string, data any) {
		if st, ok := data.(syncer.Status); ok {
			ft.SetSyncing(st.State == syncer.StateSyncing)
		}
		if sinkEvent != nil {
			sinkEvent(kind, data)
		}
		rules.onEvent(p.Name, kind, data)
	}
	if repair {
		// The pair lock is held (above) while the syncer calls this.
		cfg.Repair = func(context.Context) error { return a.eng().RepairListings(pp.WorkDir) }
	}
	pd.clashes = clashes
	clashes.mounts = homes.Get
	// Home folders are watched like the pair folder; their events are journalled as "<name>/...".
	hw := newHomeWatch(homes, p.IgnorePatterns(), log, p.Name)
	hw.scan = func(ctx context.Context, name, dir string) {
		_ = runRecovered(func() error {
			clashes.ScanHome(ctx, name, dir, p.IgnorePatterns(), scanMaxDirs, scanMaxTime)
			return nil
		}, log, p.Name, "name-clash scan")
	}
	pd.hw = hw
	s, err := syncer.New(cfg, a.eng(), filestatus.Wrap(j, ft), clashes.tee(hw.wrap(w.Events())))
	if err != nil {
		j.Close()
		return fail(err)
	}
	if st.Paused {
		log.Info("pair is paused (resume it with \"cloudferry resume "+p.Name+"\")", "pair", p.Name)
	}
	if !st.Linked {
		log.Warn("pair is not linked yet: changes are recorded but nothing is synced until it is linked from the CloudFerry app or with \"cloudferry link "+p.Name+"\"", "pair", p.Name)
	}
	pd.lock, pd.j, pd.s = lock, j, s
	return pd, nil
}

// duplicateStop is the reason of a same-name stop in the saved status, "" if
// the last finished run was not one.
func duplicateStop(st *syncer.Status) string {
	// A stop that is rechecked needs no user's sync: the first run looks again.
	if st == nil || st.Outcome != engine.DuplicateNames.String() || st.Recheck {
		return ""
	}
	if st.Reason == "" { // saved while a retry was running
		return describeOutcome(engine.DuplicateNames, st.Name, 0)
	}
	return st.Reason
}

// runDaemon runs until ctx is cancelled. Exit 0 after a clean stop; 1 if
// every pair was refused.
func runDaemon(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("run")
	if _, code, done := parseArgs(fs, "run", runSynopsis, args, 0, 0, stdout, stderr); done {
		return code
	}
	if err := mayRun(); err != nil {
		fmt.Fprintf(stderr, "cloudferry run: %v\n", err)
		return 1
	}
	// Before the config is read: "service stop" finds the daemon from here on.
	// Without the folders loadSetupWith says why.
	if env, _, err := platformEnv(); err == nil {
		release, err := markDaemon(env.Dirs.Runtime)
		if err != nil {
			fmt.Fprintf(stderr, "cloudferry run: %v\n", err)
			return 1
		}
		defer release()
	}
	s, code := loadSetupWith("run", *cfgFlag, stderr, config.LoadDaemon)
	if s == nil {
		return code
	}
	s.daemon = true
	a, err := s.newApp(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry run: %v\n", err)
		return 1
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	a.ensureEncrypted(ctx, func(msg string, kv ...any) { log.Warn(msg, kv...) })

	ignoreSyncSignal() // never let a stray "sync now" kill us between steps
	usr1, stopUsr1 := notifySync()
	defer stopUsr1()

	repair, version := a.repairSupported(ctx)
	if !repair {
		log.Warn("automatic repair after an interrupted sync is off: this rclone version is not covered by its tests; such a pair will be blocked", "rclone_version", version)
	}
	// The history is a convenience: if it cannot be opened the daemon still syncs.
	hist, err := history.Open(filepath.Join(s.env.Dirs.State, "history.db"), log)
	if err != nil {
		log.Error("the history store cannot be opened; syncing continues without a history", "error", err.Error())
		hist = nil
	} else {
		defer hist.Close()
	}
	hub := ipc.NewHub()
	sink := newEventSink(hub, hist, log)
	a.sink = sink
	var rules *notifyRules
	if s.cfg.Daemon.Notifications {
		rules = newNotifyRules(asyncNotifier{platform.Current().Notifier(), log}, time.Now)
		rules.ownConfig = s.cfg.Daemon.OwnConfig
	}
	var ds []*pairDaemon
	for _, p := range s.cfg.Pairs {
		d, err := a.prepareDaemon(p, log, repair, sink, rules)
		if err != nil {
			log.Error("pair skipped", "pair", p.Name, "problem", err.Error())
			continue
		}
		ds = append(ds, d)
	}
	if len(ds) == 0 && len(s.cfg.Pairs) > 0 {
		fmt.Fprintln(stderr, "cloudferry run: no pair can run (see the messages above)")
		return 1
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sink.start(ctx)
	// The API comes up before any syncer runs. Another daemon on the socket
	// (or an unusable socket) is fatal: one daemon per user.
	ipc.Version = version
	ln, err := ipc.Listen(api.SocketPath(s.env.Dirs.Runtime))
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry run: %v\n", err)
		for _, d := range ds {
			d.close()
		}
		return 1
	}
	var wg sync.WaitGroup
	be := &daemonBackend{ds: ds, hub: hub, hist: hist, sink: sink, check: a.checkPair, homeCheck: a.checkHome, cfg: s.cfg, path: s.cfgPath}
	be.startup = newStartupSwitch(s.env.Dirs.State, log)
	be.partsDir = filepath.Join(s.env.Dirs.State, "cloudparts")
	// Not the cache: copies with changes that are not uploaded must survive a cleaner.
	be.openDir = filepath.Join(s.env.Dirs.Data, "open")
	removeLeftoverParts(be.partsDir)
	removeUploadSnapshots(be.openDir)
	var watchersLeft atomic.Int32
	watchersLeft.Store(int32(len(ds)))
	var allGone atomic.Bool
	const gone = "local folder %s for pair %s is gone or cannot be watched: syncing for this pair is unreliable; fix the folder and restart \"cloudferry run\""
	// launch starts one pair's watcher and syncer. A pair added while the daemon
	// runs calls it from an API handler; the server goroutine keeps wg above zero until then.
	launch := func(d *pairDaemon) {
		go be.seedConflicts(d)
		d.hw.begin(ctx)
		wg.Add(4)
		go func() {
			defer wg.Done()
			<-ctx.Done()
			d.links.wait() // a running first link is stopped with the context; rclone gets SIGTERM
			d.checks.wait()
			d.jobs.wait()
		}()
		go func() {
			defer wg.Done()
			// Background and bounded: never delays the watcher or a sync.
			_ = runRecovered(func() error {
				maxDirs := scanMaxDirs
				if d.pair.HomeMode {
					maxDirs = 1 // only the top level of ~
				}
				d.clashes.Scan(ctx, d.pairSnap().IgnorePatterns(), maxDirs, scanMaxTime)
				return nil
			}, log, d.pair.Name, "name-clash scan")
		}()
		go func() {
			defer wg.Done()
			err := runRecovered(func() error { return d.w.Run(ctx) }, log, d.pair.Name, "watcher")
			if err != nil && ctx.Err() == nil {
				msg := fmt.Sprintf(gone, d.pair.Local, d.pair.Name)
				log.Error(msg, "error", err.Error())
				d.sw.mu.Lock()
				d.sw.watchFail = msg
				d.sw.write(d.s.Status())
				d.sw.mu.Unlock()
				if watchersLeft.Add(-1) == 0 {
					allGone.Store(true)
					fmt.Fprintln(stderr, "cloudferry run: "+msg)
					cancel()
				}
			}
		}()
		go func() {
			defer wg.Done()
			// The syncer records its own panics; this is the last line of defence.
			_ = runRecovered(func() error { return d.s.Run(ctx) }, log, d.pair.Name, "syncer")
		}()
	}
	be.onb = &onboarder{a: a, log: log, repair: repair, sink: sink, rules: rules, ctx: ctx,
		launch: func(d *pairDaemon) { watchersLeft.Add(1); launch(d) }}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := ipc.ServeListener(ctx, ln, be); err != nil {
			log.Error("the API server stopped", "error", err.Error())
		}
	}()
	// The API is up: make systemd match the saved start-at-login choice (FR-42).
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := be.startup.applySaved(); err != nil {
			log.Warn("cannot set start at login", "error", err.Error())
		}
	}()
	for _, d := range ds {
		launch(d)
	}
	if menu := folderMenu(); menu != nil {
		keeper := &menuKeeper{menu: menu, log: log,
			read: func(p config.Pair) ([]platform.SyncedFolder, error) { return pairFolders(s, p) },
			pairs: func() (pairs []config.Pair) {
				for _, d := range be.list() {
					pairs = append(pairs, d.pairSnap())
				}
				return pairs
			}}
		wg.Add(1)
		go func() { defer wg.Done(); keeper.run(ctx) }()
	}
	wg.Add(1)
	go func() { defer wg.Done(); purgeTrashes(ctx, a, be.list, log) }()
	wg.Add(1)
	go func() { defer wg.Done(); be.pruneOpenCache(ctx) }()
	if hist != nil {
		wg.Add(1)
		go func() { defer wg.Done(); pruneHistory(ctx, hist, log) }()
	}
	log.Info("CloudFerry is running", "pairs", len(ds))
	if len(ds) == 0 {
		log.Info("no folders configured yet: add one from the app or the config file")
	}

	// SIGUSR1 = "sync now" on all pairs; a ticker keeps the state files fresh.
	wg.Add(1)
	go func() {
		defer wg.Done()
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-usr1:
				log.Info("sync requested")
				for _, d := range be.list() {
					d.s.SyncNow()
				}
			case <-tick.C:
				for _, d := range be.list() {
					d.sw.onChange(d.s.Status())
				}
			}
		}
	}()

	<-ctx.Done()
	log.Info("stopping: waiting for running syncs to stop")
	be.logins.stop() // rclone gets SIGTERM and the previous sign-in is put back
	wg.Wait()        // syncers return once rclone has stopped (the runner's timeout)
	sink.wait()
	for _, d := range be.list() {
		d.sw.mu.Lock()
		d.sw.write(d.s.Status()) // last status, always
		d.sw.mu.Unlock()
		d.close()
	}
	log.Info("stopped")
	if allGone.Load() {
		return 1
	}
	return 0
}

// runRecovered runs f; a panic is logged with its stack and returned as an
// error, so one pair's goroutine can never end the daemon.
func runRecovered(f func() error, log *slog.Logger, pair, what string) (err error) {
	defer func() {
		if v := recover(); v != nil {
			log.Error("internal error: a panic was recovered", "pair", pair, "where", what, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
			err = fmt.Errorf("internal error in the %s: %v", what, v)
		}
	}()
	return f()
}

// pruneHistory removes history older than the retention time now and then
// every day until ctx ends.
func pruneHistory(ctx context.Context, h *history.DB, log *slog.Logger) {
	prune := func() {
		n, err := h.Prune(time.Now().Add(-history.Retention))
		if err != nil {
			log.Warn("cannot prune the history", "error", err.Error())
		} else if n > 0 {
			log.Info("history pruned: entries older than the retention time were removed", "entries", n)
		}
	}
	prune()
	tick := time.NewTicker(24 * time.Hour)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			prune()
		}
	}
}

// repairSupported asks rclone for its version and says whether automatic
// listing repair (D-026) is allowed for it. version is "" if it is unknown.
func (a *app) repairSupported(ctx context.Context) (ok bool, version string) {
	v, err := a.runner.Version(ctx)
	if err != nil {
		return false, ""
	}
	return rclonecmd.RepairSupported(v), v
}

// initHomeMode prepares the state of a home mode pair (D-048) when it starts:
// folder mode from the start with nothing switched on, and a pair that counts
// as linked (each folder and the files in ~ get their own safe first link when
// the user switches them on). A pair that was linked as a whole pair before, or
// is a normal folder mode pair, is refused: it must never inherit that state.
func initHomeMode(pp pairPaths) error {
	store := units.Store{Dir: pp.WorkDir}
	us, err := store.Load()
	if err != nil {
		return err
	}
	ps, err := readState(pp.State)
	if err != nil {
		return err
	}
	switch {
	case us.Mode == units.ModeUnits && !us.HomeMode:
		return errors.New("this name already syncs folder by folder as a normal pair; choose another name for the home mode pair")
	case us.Mode != units.ModeUnits && ps.Linked:
		return errors.New("this name was linked as a normal pair before; choose another name for the home mode pair")
	case us.Mode != units.ModeUnits:
		if err := store.Save(units.State{Mode: units.ModeUnits, HomeMode: true, Root: units.Unit{ID: units.RootID}}); err != nil {
			return err
		}
	}
	if !ps.Linked {
		ps.Linked, ps.LinkedAt = true, time.Now()
		return writeState(pp.State, ps)
	}
	return nil
}
