package units

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
)

// Pair modes.
const (
	ModeWhole = "whole"
	ModeUnits = "units"
)

// RootID is the id (and work dir name) of the root unit. Folder ids always
// start with "f-", so no folder can collide with it.
const RootID = "root"

// Unit is one sync unit of a pair in units mode.
type Unit struct {
	Folder      string `json:"folder"`         // top-level folder name; "" for the root unit
	ID          string `json:"id"`             // FolderID(Folder), or RootID
	Home        string `json:"home,omitempty"` // home folder unit (D-046): the resolved absolute local path, in place; "" = <pair local>/<Folder>
	On          bool   `json:"on"`
	Linked      bool   `json:"linked"`
	LastOutcome string `json:"last_outcome,omitempty"` // engine.Outcome name of the last run
	LastMessage string `json:"last_message,omitempty"` // why, kept for a blocked unit so a skipped run can show it
	// Recheck: an automatic run looks at this stopped unit again.
	Recheck bool `json:"recheck,omitempty"`
}

// State is the contents of <WorkDir>/units/state.json.
type State struct {
	Mode  string `json:"mode"`
	Root  Unit   `json:"root"`
	Units []Unit `json:"units"` // folder units
	// HomeMode (D-048): the pair's local side is the user's home folder. Every
	// folder unit is a home folder, and the root unit is off until the user
	// switches the files directly in the home folder on (its filters see only
	// those files).
	HomeMode bool `json:"home_mode,omitempty"`
	// Baselined and Seen (home mode): the cloud folders that existed when the
	// first sync could look. Only a folder not in Seen counts as new on another
	// device and is created in the home folder automatically (D-048 d).
	Baselined bool     `json:"baselined,omitempty"`
	Seen      []string `json:"seen,omitempty"`
	// Held (home mode): new cloud folders that were not switched on by
	// themselves (too many at once, or a folder of that name is in ~). They
	// show with a note until the user switches them on.
	Held []string `json:"held,omitempty"`
}

// Store reads and writes the state file of one pair. Dir is the pair's engine
// work dir (Request.WorkDir).
type Store struct{ Dir string }

func (s Store) path() string { return filepath.Join(s.Dir, "units", "state.json") }

// Load returns the state. A missing file is whole mode.
func (s Store) Load() (State, error) {
	b, err := os.ReadFile(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return State{Mode: ModeWhole}, nil
	}
	if err != nil {
		return State{}, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return State{}, fmt.Errorf("units: cannot read %s: %w", s.path(), err)
	}
	if err := st.validate(); err != nil {
		return State{}, fmt.Errorf("units: %s: %w", s.path(), err)
	}
	return st, nil
}

// Save writes the state atomically (0600).
func (s Store) Save(st State) error {
	if st.Mode == "" {
		st.Mode = ModeWhole
	}
	if st.Mode == ModeUnits {
		st.Root.ID = RootID
	}
	if err := st.validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writeFileAtomic(s.path(), append(b, '\n'))
}

func writeFileAtomic(path string, content []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".units-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(content); err != nil {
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
	return fsutil.Replace(tmp.Name(), path)
}

func (st State) validate() error {
	switch st.Mode {
	case ModeWhole:
		return nil
	case ModeUnits:
	default:
		return fmt.Errorf("unknown mode %q", st.Mode)
	}
	if st.Root.ID != RootID {
		return fmt.Errorf("root unit has id %q, want %q", st.Root.ID, RootID)
	}
	seen := map[string]bool{}
	for _, u := range st.Units {
		if err := checkFolder(u.Folder); err != nil {
			return err
		}
		if u.ID != FolderID(u.Folder) {
			return fmt.Errorf("folder %q has id %q, want %q", u.Folder, u.ID, FolderID(u.Folder))
		}
		if seen[u.Folder] {
			return fmt.Errorf("folder %q is listed twice", u.Folder)
		}
		seen[u.Folder] = true
		if u.Home != "" && (!filepath.IsAbs(u.Home) || filepath.Base(u.Home) != u.Folder) {
			return fmt.Errorf("folder %q has an invalid home path %q", u.Folder, u.Home)
		}
	}
	return nil
}

// checkFolder accepts a single path component.
func checkFolder(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return fmt.Errorf("invalid folder name %q", name)
	}
	return nil
}

// FolderID is a safe, collision-free file name for a folder name: lowercase
// ASCII letters, digits and "-" are kept, every other byte (including upper
// case, so names that differ only in case stay distinct on case-insensitive
// disks) becomes "_" plus two hex digits. Very long ids are cut and ended
// with a hash of the full name.
func FolderID(name string) string {
	const hexd = "0123456789abcdef"
	var b strings.Builder
	b.WriteString("f-")
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
			b.WriteByte(hexd[c>>4])
			b.WriteByte(hexd[c&15])
		}
	}
	id := b.String()
	if len(id) > 80 {
		sum := sha256.Sum256([]byte(name))
		id = id[:48] + "-" + hex.EncodeToString(sum[:12])
	}
	return id
}

// parseOutcome is the inverse of engine.Outcome.String; ok is false for "".
func parseOutcome(s string) (engine.Outcome, bool) {
	for o := engine.OK; o <= engine.DuplicateNames; o++ {
		if o.String() == s {
			return o, true
		}
	}
	return 0, false
}

func (u Unit) lastOutcome() (engine.Outcome, bool) { return parseOutcome(u.LastOutcome) }

// sortedOn returns the folder units that are on and linked, by name.
func (st State) sortedOn() []Unit {
	var out []Unit
	for _, u := range st.Units {
		if u.On && u.Linked {
			out = append(out, u)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Folder < out[j].Folder })
	return out
}

// localPath is where the unit's files are on this computer.
func (u Unit) localPath(pairLocal string) string {
	if u.Home != "" {
		return u.Home
	}
	return filepath.Join(pairLocal, u.Folder)
}
