package config

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"
)

// Dirs are the CloudFerry directories, supplied by the platform layer.
type Dirs struct {
	Home    string
	Config  string
	State   string
	Data    string
	Runtime string
}

// Env is everything validation needs from the outside world. Every field is
// required; Parse refuses an incomplete Env.
type Env struct {
	Dirs      Dirs
	Providers []string // known provider names
	// CheckSyncDir returns nil if a path may be used as a sync folder, else
	// an error that says why (mount point, FUSE or network filesystem). It is
	// supplied by the platform layer; config must not import it.
	CheckSyncDir func(path string) error
	// ProviderIgnores are the names a provider cannot store (optional).
	ProviderIgnores map[string][]string
	// RemoteSuffixes maps a provider to the suffix of its own-config remote,
	// "cf-<pair>.<suffix>", so the sync listings of two clouds never mix.
	// Providers without one use "cf-<pair>" (optional).
	RemoteSuffixes map[string]string
	// OwnSignIn maps a provider that works only with CloudFerry's own sign-in,
	// and so takes no remote, to the name of that sign-in (optional).
	OwnSignIn map[string]string
}

// validate reports a programming error: an Env that is not fully set up.
func (e Env) validate() error {
	for _, d := range []struct{ name, dir string }{
		{"Home", e.Dirs.Home}, {"Config", e.Dirs.Config}, {"State", e.Dirs.State},
		{"Data", e.Dirs.Data}, {"Runtime", e.Dirs.Runtime},
	} {
		if d.dir == "" {
			return fmt.Errorf("config: internal error: env.Dirs.%s is not set", d.name)
		}
		if !filepath.IsAbs(d.dir) {
			return fmt.Errorf("config: internal error: env.Dirs.%s is not an absolute path: %q", d.name, d.dir)
		}
	}
	if e.CheckSyncDir == nil {
		return errors.New("config: internal error: env.CheckSyncDir is not set")
	}
	if len(e.Providers) == 0 {
		return errors.New("config: internal error: env.Providers is empty")
	}
	return nil
}

// ValidationError lists the problems found in a config file, one per entry.
type ValidationError struct {
	Path string // config file; may be empty
	Errs []error
}

func (e *ValidationError) Error() string {
	lines := make([]string, len(e.Errs))
	for i, err := range e.Errs {
		if e.Path != "" {
			lines[i] = e.Path + ": " + err.Error()
		} else {
			lines[i] = err.Error()
		}
	}
	return strings.Join(lines, "\n")
}

// Unwrap returns the individual problems.
func (e *ValidationError) Unwrap() []error { return e.Errs }

// OwnConfigName is the file name of CloudFerry's own rclone config, in the config dir.
const OwnConfigName = "rclone.conf"

const ownRemotePrefix = "cf-"

// Daemon holds daemon-wide settings.
type Daemon struct {
	RclonePath   string // default "rclone"
	RcloneConfig string // "" lets rclone use its own default config; in own-config mode, <config dir>/rclone.conf
	// OwnConfig is true when CloudFerry uses its own rclone config
	// (<config dir>/rclone.conf, D-035): daemon.rclone_config is not set and
	// the pairs have no remote. RcloneConfig is then that file.
	OwnConfig     bool
	Notifications bool // desktop notifications (FR-21); default true
	// AutoStart: a clean first-sync check starts the first sync by itself (D-052); default true.
	AutoStart bool
}

// Pair is one validated sync pair with all defaults applied.
type Pair struct {
	Name     string
	Local    string // absolute, cleaned
	Provider string
	Remote   string // rclone remote name, without colon; "cf-<name>" in own-config mode
	// OwnRemote is true when Remote was not configured: the remote lives in
	// CloudFerry's own rclone config and is created by "cloudferry login".
	OwnRemote        bool
	RemotePath       string // relative, slash-separated, cleaned; "" only with AllowDriveRoot
	AllowDriveRoot   bool
	Debounce         time.Duration
	MaxWait          time.Duration
	PollInterval     time.Duration
	MaxDeletePercent int
	// TrashForever keeps trashed files indefinitely. TrashRetention is 0
	// then. Code must call TrashExpired and never compare TrashRetention
	// itself, because a zero retention here means "forever", not "now".
	TrashForever   bool
	TrashRetention time.Duration
	ExtraIgnore    []string // patterns from the config file
	ProviderIgnore []string // patterns the provider needs
	// HomeMode (D-048): the local side is the user's home folder itself, and
	// Local is that folder. Only switched-on top-level folders and the visible
	// files directly in it sync; nothing else in it is ever read.
	HomeMode bool
	// Conflicts is what happens when a file changed on both sides (D-051):
	// ConflictsNewest (default) keeps the newer version in place and moves the
	// older one to the trash; ConflictsKeepBoth keeps both side by side.
	Conflicts string
}

// Values of Pair.Conflicts.
const (
	ConflictsNewest   = "newest"
	ConflictsKeepBoth = "keep-both"
)

// TrashExpired reports whether a trashed file of the given age may be
// purged. It is false when trash is kept forever, and false when the age
// equals the retention exactly. A Pair not produced by Parse (retention
// below the minimum, such as the zero value) never expires anything.
func (p Pair) TrashExpired(age time.Duration) bool {
	return !p.TrashForever && p.TrashRetention >= minTrashRetention && age > p.TrashRetention
}

// IgnorePatterns returns the built-in ignore patterns followed by the
// provider's and the pair's extra patterns, without duplicates.
func (p Pair) IgnorePatterns() []string {
	seen := make(map[string]bool)
	var out []string
	for _, l := range [][]string{DefaultIgnore(), p.ProviderIgnore, p.ExtraIgnore} {
		for _, pat := range l {
			if !seen[pat] {
				seen[pat] = true
				out = append(out, pat)
			}
		}
	}
	return out
}

// Config is the validated configuration.
type Config struct {
	Dirs   Dirs // the validated CloudFerry directories from Env
	Daemon Daemon
	Pairs  []Pair
}

// DefaultIgnore returns the built-in ignore patterns (FR-12a). Each pattern
// is matched against a single path element (the base name).
func DefaultIgnore() []string {
	return []string{
		".~lock.*", "~$*", "*.swp", "*.swx", "*~", ".goutputstream-*",
		"*.part", "*.partial", "*.crdownload", "*.tmp", ".DS_Store", ".Trash-*", ".cloudferry-*",
	}
}

// Defaults and limits.
const (
	defaultRclonePath       = "rclone"
	defaultRemotePath       = "Fedora Link"
	defaultDebounce         = 5 * time.Second
	minDebounce             = time.Second
	maxDebounce             = 10 * time.Minute
	defaultMaxWait          = 60 * time.Second
	defaultPollInterval     = 2 * time.Minute
	minPollInterval         = 30 * time.Second
	defaultMaxDeletePercent = 25
	defaultTrashRetention   = 30 * 24 * time.Hour
	maxDelPercentLimit      = 99 // 100 would disable the delete guard
	minTrashRetention       = 24 * time.Hour
	day                     = 24 * time.Hour
	maxDays                 = 36500 // 100 years
	maxDayDuration          = maxDays * day
)

var (
	nameRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	remoteRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_ .+@-]*$`)
	// daysRe is the "<n>d" prefix of a duration: digits with an optional
	// fraction (and an optional plus sign), nothing else.
	daysRe = regexp.MustCompile(`^\+?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)d`)
)

// ignoreProbes are file names used to detect an ignore pattern that would
// hide every file.
var ignoreProbes = []string{"a", "x.txt", ".hidden", "file name.docx", "日本語"}

// Key names of the config file. These lists are the authority for the
// exact, case-sensitive unknown-key check; a test keeps them equal to the
// toml tags of the raw structs below.
var (
	topKeys    = []string{"daemon", "pair"}
	daemonKeys = []string{"rclone_path", "rclone_config", "notifications", "auto_start"}
	pairKeys   = []string{
		"name", "local", "provider", "remote", "remote_path", "allow_drive_root",
		"debounce", "max_wait", "poll_interval", "max_delete_percent",
		"trash_retention", "ignore", "home_mode", "conflicts",
	}
)

type rawConfig struct {
	Daemon rawDaemon `toml:"daemon"`
	Pairs  []rawPair `toml:"pair"`
}

type rawDaemon struct {
	RclonePath    *string `toml:"rclone_path"`
	RcloneConfig  *string `toml:"rclone_config"`
	Notifications *bool   `toml:"notifications"`
	AutoStart     *bool   `toml:"auto_start"`
}

type rawPair struct {
	Name             string   `toml:"name"`
	Local            string   `toml:"local"`
	Provider         string   `toml:"provider"`
	Remote           string   `toml:"remote"`
	RemotePath       *string  `toml:"remote_path"`
	AllowDriveRoot   bool     `toml:"allow_drive_root"`
	Debounce         *string  `toml:"debounce"`
	MaxWait          *string  `toml:"max_wait"`
	PollInterval     *string  `toml:"poll_interval"`
	MaxDeletePercent *int     `toml:"max_delete_percent"`
	TrashRetention   *string  `toml:"trash_retention"`
	Ignore           []string `toml:"ignore"`
	HomeMode         bool     `toml:"home_mode"`
	Conflicts        *string  `toml:"conflicts"`
}

// Load reads and validates the config file at path. A missing file gives an
// error for which errors.Is(err, fs.ErrNotExist) is true. Problems with the
// content are returned as a *ValidationError carrying the file name.
func Load(path string, env Env) (*Config, error) {
	return load(path, env, false)
}

// LoadDaemon is Load for the daemon start only: a missing file or a file
// without pairs is accepted (the user adds the first folder from the app), and
// then runs in own-config mode unless daemon.rclone_config is set.
func LoadDaemon(path string, env Env) (*Config, error) {
	return load(path, env, true)
}

func load(path string, env Env, allowEmpty bool) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if allowEmpty && errors.Is(err, fs.ErrNotExist) {
			return parse(nil, env, true)
		}
		return nil, err
	}
	cfg, err := parse(data, env, allowEmpty)
	if err != nil {
		var ve *ValidationError
		if errors.As(err, &ve) {
			ve.Path = path
		}
		return nil, err
	}
	return cfg, nil
}

// Parse decodes and validates config text. It touches the file system only
// through env.CheckSyncDir. An incomplete env is an immediate error; all
// validation problems are reported together as a *ValidationError.
func Parse(data []byte, env Env) (*Config, error) { return parse(data, env, false) }

// ParseAllowEmpty is Parse for the daemon's start and the add-a-folder path:
// zero pairs are valid. See LoadDaemon.
func ParseAllowEmpty(data []byte, env Env) (*Config, error) { return parse(data, env, true) }

func parse(data []byte, env Env, allowEmpty bool) (*Config, error) {
	if err := env.validate(); err != nil {
		return nil, err
	}
	var generic map[string]any
	if _, err := toml.Decode(string(data), &generic); err != nil {
		return nil, &ValidationError{Errs: []error{fmt.Errorf("parse config: %w", err)}}
	}
	errs, fatal := unknownKeys(generic)
	if fatal {
		return nil, &ValidationError{Errs: errs}
	}
	var raw rawConfig
	if _, err := toml.Decode(string(data), &raw); err != nil {
		// a type error makes the rest of the report unreliable: report it alone
		return nil, &ValidationError{Errs: []error{fmt.Errorf("parse config: %w", err)}}
	}

	cfg := &Config{Dirs: env.Dirs, Daemon: Daemon{RclonePath: defaultRclonePath, Notifications: true, AutoStart: true}}
	if raw.Daemon.RclonePath != nil {
		if *raw.Daemon.RclonePath == "" {
			errs = append(errs, errors.New("daemon: rclone_path: must not be empty"))
		} else if err := checkNoControl(*raw.Daemon.RclonePath); err != nil {
			errs = append(errs, fmt.Errorf("daemon: rclone_path: %w", err))
		} else {
			cfg.Daemon.RclonePath = *raw.Daemon.RclonePath
		}
	}
	if rc := raw.Daemon.RcloneConfig; rc != nil && *rc != "" {
		if err := checkNoControl(*rc); err != nil {
			errs = append(errs, fmt.Errorf("daemon: rclone_config: %w", err))
		} else if p, err := expandLocal(*rc, env.Dirs.Home); err != nil {
			errs = append(errs, fmt.Errorf("daemon: rclone_config: %w", err))
		} else {
			cfg.Daemon.RcloneConfig = p
		}
	}

	if raw.Daemon.Notifications != nil {
		cfg.Daemon.Notifications = *raw.Daemon.Notifications
	}
	if raw.Daemon.AutoStart != nil {
		cfg.Daemon.AutoStart = *raw.Daemon.AutoStart
	}
	// Own-config mode (D-035): no rclone_config and at least one pair without a remote.
	if cfg.Daemon.RcloneConfig == "" {
		for _, rp := range raw.Pairs {
			if rp.Remote == "" {
				cfg.Daemon.OwnConfig = true
				cfg.Daemon.RcloneConfig = filepath.Join(env.Dirs.Config, OwnConfigName)
				break
			}
		}
	}

	if len(raw.Pairs) == 0 {
		if !allowEmpty {
			errs = append(errs, errors.New("at least one [[pair]] is required"))
		} else if cfg.Daemon.RcloneConfig == "" {
			cfg.Daemon.OwnConfig = true
			cfg.Daemon.RcloneConfig = filepath.Join(env.Dirs.Config, OwnConfigName)
		}
	}
	for i, rp := range raw.Pairs {
		p, perrs := validatePair(i, rp, env, cfg.Daemon)
		errs = append(errs, perrs...)
		cfg.Pairs = append(cfg.Pairs, p)
	}
	errs = append(errs, checkDuplicateNames(cfg.Pairs)...)
	errs = append(errs, checkOverlaps(cfg.Pairs)...)

	if len(errs) > 0 {
		return nil, &ValidationError{Errs: errs}
	}
	return cfg, nil
}

// unknownKeys walks the generic decode of the file and reports every key
// that is not in the exact, case-sensitive key lists. Each unknown key is
// reported once, at the highest level: an unknown table is one error and its
// children are not looked at. fatal is true when the shape is so wrong
// (pair is not an array of tables) that the typed decode must not run.
func unknownKeys(generic map[string]any) (errs []error, fatal bool) {
	for _, k := range sortedKeys(generic) {
		if !contains(topKeys, k) {
			errs = append(errs, fmt.Errorf("unknown key %q", k))
		}
	}
	if v, ok := generic["daemon"]; ok {
		if m, ok := v.(map[string]any); !ok {
			errs = append(errs, errors.New("daemon: must be a table ([daemon])"))
			fatal = true
		} else {
			for _, k := range sortedKeys(m) {
				if !contains(daemonKeys, k) {
					errs = append(errs, fmt.Errorf("daemon: unknown key %q", k))
				}
			}
		}
	}
	if v, ok := generic["pair"]; ok {
		var tables []map[string]any
		switch pv := v.(type) {
		case []map[string]any:
			tables = pv
		case []any:
			for i, e := range pv {
				m, ok := e.(map[string]any)
				if !ok {
					errs = append(errs, fmt.Errorf("pair #%d: must be a table", i+1))
					fatal = true
				}
				tables = append(tables, m)
			}
		default:
			errs = append(errs, errors.New("pair: must be an array of tables ([[pair]]), not a single value or table"))
			return errs, true
		}
		for i, t := range tables {
			name, _ := t["name"].(string)
			for _, k := range sortedKeys(t) {
				if !contains(pairKeys, k) {
					errs = append(errs, fmt.Errorf("%s: unknown key %q", pairLabel(i, name), k))
				}
			}
		}
	}
	return errs, fatal
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// checkNoControl rejects any Unicode control character (category Cc), such
// as NUL, newline, carriage return or tab.
func checkNoControl(s string) error {
	for _, r := range s {
		if unicode.IsControl(r) {
			return fmt.Errorf("must not contain control characters (found U+%04X)", r)
		}
	}
	return nil
}

func pairLabel(i int, name string) string {
	if name == "" {
		return fmt.Sprintf("pair #%d", i+1)
	}
	return fmt.Sprintf("pair %q", name)
}

// validatePair validates one raw pair and returns it with defaults applied.
// It returns every problem found, each naming the pair and the field.
func validatePair(i int, rp rawPair, env Env, d Daemon) (Pair, []error) {
	rcloneConfig := d.RcloneConfig
	label := pairLabel(i, rp.Name)
	var errs []error
	fail := func(field, format string, args ...any) {
		errs = append(errs, fmt.Errorf("%s: %s: %s", label, field, fmt.Sprintf(format, args...)))
	}
	p := Pair{
		Name:           rp.Name,
		Provider:       rp.Provider,
		Remote:         rp.Remote,
		AllowDriveRoot: rp.AllowDriveRoot,
		ExtraIgnore:    rp.Ignore,
		ProviderIgnore: env.ProviderIgnores[rp.Provider],
		HomeMode:       rp.HomeMode,
	}

	// name
	switch {
	case rp.Name == "":
		fail("name", "is required")
	case !nameRe.MatchString(rp.Name):
		fail("name", "must match [a-z0-9][a-z0-9_-]{0,31}")
	}

	// local
	switch {
	case rp.HomeMode:
		// D-048: the home folder is the local side; it cannot be chosen. This is
		// the only way a pair may have the home folder as its local folder.
		if rp.Local != "" {
			fail("local", "must not be set together with home_mode (the local side is your home folder)")
		} else {
			p.Local = filepath.Clean(env.Dirs.Home)
			for _, err := range checkHomeLocal(p.Local, env, rcloneConfig) {
				fail("local", "%v", err)
			}
		}
	case rp.Local == "":
		fail("local", "is required")
	default:
		if err := checkNoControl(rp.Local); err != nil {
			fail("local", "%v", err)
		} else if local, err := expandLocal(rp.Local, env.Dirs.Home); err != nil {
			fail("local", "%v", err)
		} else {
			p.Local = local
			for _, err := range checkLocal(local, env, rcloneConfig) {
				fail("local", "%v", err)
			}
		}
	}

	// provider
	switch {
	case rp.Provider == "":
		fail("provider", "is required")
	case !contains(env.Providers, rp.Provider):
		fail("provider", "unknown provider %q (known: %s)", rp.Provider, strings.Join(env.Providers, ", "))
	}

	// remote
	signIn := env.OwnSignIn[rp.Provider]
	switch {
	case signIn != "" && rp.Remote != "":
		fail("remote", "provider %q uses CloudFerry's own %s sign-in: remove remote, or use provider \"rclone\" for a remote of your own", rp.Provider, signIn)
	case signIn != "" && !d.OwnConfig:
		fail("remote", "provider %q uses CloudFerry's own %s sign-in, which does not work with daemon.rclone_config: remove rclone_config, or use provider \"rclone\"", rp.Provider, signIn)
	case rp.Remote == "" && !d.OwnConfig:
		fail("remote", "is required when daemon.rclone_config is set")
	case rp.Remote == "":
		// Own-config mode: the remote is CloudFerry's own.
		p.Remote, p.OwnRemote = ownRemotePrefix+rp.Name, true
		if s := env.RemoteSuffixes[rp.Provider]; s != "" {
			p.Remote += "." + s
		}
	case d.OwnConfig:
		fail("remote", "pairs with and without a remote cannot be mixed yet (a pair without one uses CloudFerry's own rclone config, the others use rclone's config); give every pair a remote, or none")
	case checkNoControl(rp.Remote) != nil:
		fail("remote", "%v", checkNoControl(rp.Remote))
	case rp.Remote != strings.TrimSpace(rp.Remote):
		fail("remote", "invalid rclone remote name %q (leading or trailing whitespace is not allowed)", rp.Remote)
	case !remoteRe.MatchString(rp.Remote):
		fail("remote", "invalid rclone remote name %q (no colon or other special characters)", rp.Remote)
	}

	// remote_path
	rpath := defaultRemotePath
	if rp.RemotePath != nil {
		rpath = *rp.RemotePath
	}
	if cleaned, err := cleanRemotePath(rpath, rp.AllowDriveRoot); err != nil {
		fail("remote_path", "%v", err)
	} else {
		p.RemotePath = cleaned
	}

	// timings
	var ok bool
	p.Debounce, ok = durationField(&errs, label, "debounce", rp.Debounce, defaultDebounce, minDebounce, maxDebounce)
	debounceOK := ok
	p.MaxWait, ok = durationField(&errs, label, "max_wait", rp.MaxWait, defaultMaxWait, 0, 0)
	if ok && debounceOK && p.MaxWait < p.Debounce {
		if rp.MaxWait == nil {
			fail("max_wait", "default %s is less than debounce %s; set max_wait explicitly", p.MaxWait, p.Debounce)
		} else {
			fail("max_wait", "must be >= debounce (%s)", p.Debounce)
		}
	}
	p.PollInterval, _ = durationField(&errs, label, "poll_interval", rp.PollInterval, defaultPollInterval, minPollInterval, 0)

	// max_delete_percent
	p.MaxDeletePercent = defaultMaxDeletePercent
	if rp.MaxDeletePercent != nil {
		if v := *rp.MaxDeletePercent; v < 1 || v > maxDelPercentLimit {
			fail("max_delete_percent", "must be between 1 and %d, got %d (100 would disable the delete guard)", maxDelPercentLimit, v)
		} else {
			p.MaxDeletePercent = v
		}
	}

	// conflicts: "newest" (default) or "keep-both"
	p.Conflicts = ConflictsNewest
	if rp.Conflicts != nil {
		switch v := *rp.Conflicts; v {
		case ConflictsNewest, ConflictsKeepBoth:
			p.Conflicts = v
		default:
			fail("conflicts", "must be %q or %q, got %q", ConflictsNewest, ConflictsKeepBoth, v)
		}
	}

	// trash_retention: "forever" or at least 24h
	p.TrashRetention = defaultTrashRetention
	if rp.TrashRetention != nil {
		forever, d, err := parseTrashRetention(*rp.TrashRetention)
		if err != nil {
			fail("trash_retention", "%v", err)
		} else {
			p.TrashForever, p.TrashRetention = forever, d
		}
	}

	// ignore patterns
	for _, pat := range rp.Ignore {
		if pat == "" {
			fail("ignore", "pattern must not be empty")
		} else if strings.Contains(pat, "/") {
			fail("ignore", "pattern %q must not contain '/' (patterns match a single file name)", pat)
		} else if strings.ContainsAny(pat, "{}") || strings.Contains(pat, "**") {
			fail("ignore", "pattern %q: not supported; write one pattern per entry", pat)
		} else if _, err := path.Match(pat, ""); err != nil {
			fail("ignore", "invalid pattern %q: %v", pat, err)
		} else if matchesEverything(pat) {
			fail("ignore", "pattern %q would ignore every file", pat)
		}
	}
	return p, errs
}

// durationField parses an optional duration with a default and bounds
// (min 0 and max 0 mean "no bound"). ok is false when a problem was recorded.
func durationField(errs *[]error, label, field string, s *string, def, min, max time.Duration) (time.Duration, bool) {
	if s == nil {
		return def, true
	}
	fail := func(format string, args ...any) (time.Duration, bool) {
		*errs = append(*errs, fmt.Errorf("%s: %s: %s", label, field, fmt.Sprintf(format, args...)))
		return def, false
	}
	d, err := parseDuration(*s)
	switch {
	case err != nil:
		return fail("%v", err)
	case d < min:
		return fail("must be at least %s, got %s", min, d)
	case max > 0 && d > max:
		return fail("must be at most %s, got %s", max, d)
	case min == 0 && d <= 0:
		return fail("must be positive, got %s", d)
	}
	return d, true
}

// parseTrashRetention parses trash_retention: the string "forever" (duration
// 0, forever true) or a duration of at least 24h.
func parseTrashRetention(s string) (forever bool, d time.Duration, err error) {
	if s == "forever" {
		return true, 0, nil
	}
	if strings.EqualFold(strings.TrimSpace(s), "forever") {
		return false, 0, errors.New(`use lowercase "forever"`)
	}
	d, err = parseDuration(s)
	switch {
	case err != nil:
		return false, 0, err
	case d == 0:
		return false, 0, fmt.Errorf(`%q is zero; use "forever" to keep trash indefinitely`, s)
	case d < minTrashRetention:
		return false, 0, fmt.Errorf(`%q is too short: must be at least 24h (use "d" for days; "m" means minutes)`, s)
	}
	return false, d, nil
}

// matchesEverything reports whether a valid pattern matches all probe names.
func matchesEverything(pat string) bool {
	for _, n := range ignoreProbes {
		if ok, _ := path.Match(pat, n); !ok {
			return false
		}
	}
	return true
}

// parseDuration accepts Go duration syntax plus a leading "<n>d" days part
// (for example "30d", "1.5d" or "1d12h"). The day count is digits with an
// optional fraction only. Negative values and overflow are rejected, and a
// duration that uses days may not exceed 100 years.
func parseDuration(s string) (time.Duration, error) {
	invalid := fmt.Errorf("invalid duration %q", s)
	tooLong := fmt.Errorf("duration %q is too long (at most %d days)", s, maxDays)
	var total time.Duration
	rest := s
	if m := daysRe.FindString(s); m != "" {
		days, err := strconv.ParseFloat(strings.TrimPrefix(strings.TrimSuffix(m, "d"), "+"), 64)
		if err != nil || math.IsNaN(days) || math.IsInf(days, 0) || days < 0 {
			return 0, invalid
		}
		if days > maxDays {
			return 0, tooLong
		}
		total = time.Duration(math.Round(days * float64(day)))
		rest = s[len(m):]
		if rest == "" {
			return total, nil
		}
		if strings.TrimLeft(rest, "+-") == "0" {
			return 0, invalid // a bare number needs a unit after days
		}
	}
	d, err := time.ParseDuration(rest)
	if err != nil {
		return 0, invalid
	}
	if d < 0 {
		return 0, fmt.Errorf("duration %q must not be negative", s)
	}
	if total > 0 || rest != s {
		if d > maxDayDuration-total {
			return 0, tooLong
		}
	}
	total += d
	if total < 0 {
		return 0, invalid
	}
	return total, nil
}

// expandLocal expands a leading "~" or "~/" with home, requires an absolute
// result and cleans it.
func expandLocal(p, home string) (string, error) {
	if p == "~" || len(p) > 1 && p[0] == '~' && os.IsPathSeparator(p[1]) {
		if home == "" {
			return "", errors.New("cannot expand ~: home directory unknown")
		}
		p = filepath.Join(home, p[1:])
	}
	if !filepath.IsAbs(p) {
		return "", errors.New("must be an absolute path (or start with ~/)")
	}
	return filepath.Clean(p), nil
}

// CheckLocal applies the safety rules for a sync folder (FR-1b, D-017,
// D-022) to local, which must be an absolute path. Callers that resolve
// symlinks at run time call it again on the resolved path. It reports a
// problem for: the file system root; Home or an ancestor of Home; overlap
// with CloudFerry's own directories; env.CheckSyncDir (mount point, FUSE or
// network filesystem); containing the rclone config file; and overlap with
// the local folder of any pair in cfg other than the one named self. cfg may
// be nil. cfg.Pairs[].Local values are compared as given, so a caller doing
// a symlink-resolved re-check must pass a cfg whose Local paths are also
// resolved. The messages carry no pair label.
func CheckLocal(local string, env Env, cfg *Config, self string) []error {
	if err := env.validate(); err != nil {
		return []error{err}
	}
	var rclone string
	if cfg != nil {
		rclone = cfg.Daemon.RcloneConfig
	}
	if !filepath.IsAbs(local) {
		return []error{errors.New("must be an absolute path")}
	}
	if err := checkNoControl(local); err != nil {
		return []error{err}
	}
	local = filepath.Clean(local)
	errs := checkLocal(local, env, rclone)
	if cfg != nil {
		for _, o := range cfg.Pairs {
			// A home mode pair (D-048) holds the home folder only in name: it syncs
			// the top-level files and the folders switched on one by one, each of
			// which is checked on its own against the other pairs.
			if o.Name == self || o.Local == "" || o.HomeMode {
				continue
			}
			if pathsOverlap(local, o.Local) {
				errs = append(errs, fmt.Errorf("%s overlaps pair %q local %s (equal or nested)", local, o.Name, o.Local))
			}
		}
	}
	return errs
}

// CheckHomeLocal applies the rules for the local side of a home mode pair
// (D-048) to local, the home folder (symlinks resolved by the caller, who also
// checks that it is the home folder). It differs from CheckLocal in that the
// home folder itself is allowed, CloudFerry's directories may lie inside it
// (they are hidden, and hidden entries and folders are never synced from the
// pair's own run), and no other pair is compared: the folders that are
// switched on are checked one by one. It refuses a CloudFerry directory that
// contains the home folder, a file system root, a mount point or network file
// system, and an rclone config file that is a visible file directly in it (it
// would be uploaded).
func CheckHomeLocal(local string, env Env, cfg *Config) []error {
	if err := env.validate(); err != nil {
		return []error{err}
	}
	var rclone string
	if cfg != nil {
		rclone = cfg.Daemon.RcloneConfig
	}
	if !filepath.IsAbs(local) {
		return []error{errors.New("must be an absolute path")}
	}
	return checkHomeLocal(filepath.Clean(local), env, rclone)
}

func checkHomeLocal(local string, env Env, rcloneConfig string) []error {
	if err := checkPathForm(local); err != nil {
		return []error{err}
	}
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if isRoot(local) {
		fail("must not be the file system root")
	}
	long, syncErr := checkedLongPath(local, env)
	for _, d := range []struct{ name, dir string }{
		{"config", env.Dirs.Config}, {"state", env.Dirs.State},
		{"data", env.Dirs.Data}, {"runtime", env.Dirs.Runtime},
	} {
		if localWithin(long, LongPath(filepath.Clean(d.dir))) {
			fail("must not be equal to or inside CloudFerry's %s directory %s", d.name, d.dir)
		}
	}
	if rcloneConfig != "" {
		rc := filepath.Clean(rcloneConfig)
		if SamePath(LongPath(filepath.Dir(rc)), long) && !strings.HasPrefix(filepath.Base(rc), ".") {
			fail("the rclone config file %s holds credentials and would be uploaded as a file of your home folder: move it into a hidden or CloudFerry folder", rcloneConfig)
		}
	}
	if syncErr != nil {
		errs = append(errs, syncErr)
	}
	return errs
}

// checkedLongPath runs env.CheckSyncDir on local and returns the long form of
// local to compare with. Only a folder that passed is looked at again; LongPath
// opens nothing on the network, so no other folder compared can hold up a run.
func checkedLongPath(local string, env Env) (string, error) {
	if env.CheckSyncDir == nil {
		return local, errors.New("cannot check the folder: no sync-folder check configured")
	}
	if err := env.CheckSyncDir(local); err != nil {
		return local, fmt.Errorf("not usable as a sync folder: %v", err)
	}
	return LongPath(local), nil
}

// checkLocal is the part of CheckLocal that does not depend on other pairs.
func checkLocal(local string, env Env, rcloneConfig string) []error {
	if err := checkPathForm(local); err != nil {
		return []error{err}
	}
	var errs []error
	fail := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}
	long, syncErr := checkedLongPath(local, env)
	if isRoot(local) {
		fail("must not be the file system root")
	} else {
		home := filepath.Clean(env.Dirs.Home)
		if homeLong := LongPath(home); SamePath(long, homeLong) {
			fail("must not be the home directory itself")
		} else if localWithin(homeLong, long) {
			fail("must not contain the home directory %s", home)
		}
	}
	for _, d := range []struct{ name, dir string }{
		{"config", env.Dirs.Config}, {"state", env.Dirs.State},
		{"data", env.Dirs.Data}, {"runtime", env.Dirs.Runtime},
	} {
		if dir := LongPath(filepath.Clean(d.dir)); localWithin(long, dir) || localWithin(dir, long) {
			fail("must not be equal to, inside or contain CloudFerry's %s directory %s", d.name, d.dir)
		}
	}
	if rcloneConfig != "" && localWithin(LongPath(filepath.Clean(rcloneConfig)), long) {
		fail("must not contain the rclone config file %s: it holds credentials and must not be inside a sync folder", rcloneConfig)
	}
	if syncErr != nil {
		errs = append(errs, syncErr)
	}
	return errs
}

// CleanRemotePath validates and cleans a remote_path the way the config
// does (a drive root is never accepted).
func CleanRemotePath(p string) (string, error) { return cleanRemotePath(p, false) }

// cleanRemotePath validates and cleans a remote path.
func cleanRemotePath(p string, allowRoot bool) (string, error) {
	if p == "" {
		if !allowRoot {
			return "", errors.New("empty (whole drive) is rejected unless allow_drive_root = true")
		}
		return "", nil
	}
	if err := checkNoControl(p); err != nil {
		return "", err
	}
	if strings.Contains(p, `\`) {
		return "", errors.New(`must not contain backslashes (use "/" as the separator)`)
	}
	if strings.HasPrefix(p, "/") {
		return "", errors.New("must be relative, without a leading slash")
	}
	for _, el := range strings.Split(p, "/") {
		if el != strings.TrimSpace(el) {
			return "", fmt.Errorf("path element %q must not have leading or trailing whitespace", el)
		}
		if el == "." || el == ".." {
			return "", fmt.Errorf("must not contain %q elements", el)
		}
	}
	c := path.Clean(p)
	if c == "." {
		return "", errors.New("must name a folder")
	}
	return c, nil
}

// within reports whether p equals base or lies inside it, comparing whole
// path elements (so /a/bc is not inside /a/b). Both must be clean, with the
// given separator; base "" means the root of everything and contains all.
func within(p, base string, sep string) bool {
	if base == "" || p == base {
		return true
	}
	if !strings.HasSuffix(base, sep) {
		base += sep
	}
	return strings.HasPrefix(p, base)
}

// pathsOverlap reports whether two clean absolute local paths are equal or
// nested, under whichever of a folder's names they are written.
func pathsOverlap(a, b string) bool {
	return LocalWithin(a, b) || LocalWithin(b, a)
}

// remoteOverlap reports whether two clean remote paths are equal or nested.
func remoteOverlap(a, b string) bool {
	return within(a, b, "/") || within(b, a, "/")
}

func checkDuplicateNames(pairs []Pair) []error {
	var errs []error
	seen := make(map[string]bool)
	reported := make(map[string]bool)
	for i, p := range pairs {
		if p.Name == "" {
			continue
		}
		if seen[p.Name] && !reported[p.Name] {
			errs = append(errs, fmt.Errorf("%s: name: duplicate pair name", pairLabel(i, p.Name)))
			reported[p.Name] = true
		}
		seen[p.Name] = true
	}
	return errs
}

// checkOverlaps rejects pairs whose local folders, or remote folders on the
// same remote, are equal or nested.
func checkOverlaps(pairs []Pair) []error {
	var errs []error
	for i := range pairs {
		for j := i + 1; j < len(pairs); j++ {
			a, b := pairs[i], pairs[j]
			la, lb := pairLabel(i, a.Name), pairLabel(j, b.Name)
			if a.HomeMode && b.HomeMode {
				errs = append(errs, fmt.Errorf("%s: home_mode: only one pair can sync the home folder (%s has it too)", lb, la))
			} else if a.Local != "" && b.Local != "" && !a.HomeMode && !b.HomeMode && pathsOverlap(a.Local, b.Local) {
				errs = append(errs, fmt.Errorf("%s: local: %s overlaps %s local %s (equal or nested)",
					la, a.Local, lb, b.Local))
			}
			// The remote path is compared case-insensitively because most
			// cloud drives are. Unicode normalisation differences (NFC vs
			// NFD) are not detected.
			if a.Remote != "" && a.Remote == b.Remote &&
				remoteOverlap(strings.ToLower(a.RemotePath), strings.ToLower(b.RemotePath)) {
				errs = append(errs, fmt.Errorf("%s: remote_path: %s:%s overlaps %s remote_path %s:%s (equal or nested)",
					la, a.Remote, a.RemotePath, lb, b.Remote, b.RemotePath))
			}
		}
	}
	return errs
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
