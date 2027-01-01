package rclonecmd

// After the check of a run the two sides can come to spell a name apart:
//   - the cloud renames by capitals a file that also changed on this computer.
//     bisync takes that for one file deleted there and a new one, and sends this
//     computer's version: a cloud that takes any capitals writes it over the new
//     one.
//   - a new file appears on each side under names that differ only in capitals.
//     bisync copies each to the other side, and Windows writes the one of the
//     cloud over the one here with no copy in the trash.
//   - where rclone does not pair the spellings itself (no ignoreCapitals) and no
//     rule leaves other spellings out (the cloud takes any capitals), any item
//     can do harm under other capitals: a file or folder that the cloud or the
//     user renames, or a file of one side that the other gains so spelled.
// bisync lists its changes before it writes, so the run is stopped there. rclone
// does not wait for that: the stop only has to be faster than the request to the
// cloud that rclone makes before its first write.

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// deltaRe is a line of bisync's list of changes, without its colours, such as
// "- Path2    File is new    - a.txt". It lists those of this computer (Path1)
// first. The words are rclone's own (TestRealStopLines).
var deltaRe = regexp.MustCompile(`^- +Path([12]) +(File is new|File changed: [^-]*?) +- (.+)$`)

// renames follows those lines of one run.
type renames struct {
	// checked: folded name -> the spellings that the sides had at the check.
	// Empty where rclone pairs the spellings itself or rules leave others out.
	checked map[string][]string
	here    map[string]string // folded name -> name of a file new or changed on this computer
}

// listedAs are the spellings of here and cloud by folded name. A run does not
// start while the two sides spell a name apart, but one side alone can hold two
// that differ in capitals.
func listedAs(here, cloud []Entry) map[string][]string {
	names := map[string][]string{}
	for _, e := range slices.Concat(here, cloud) {
		key := engine.FoldName(e.Name)
		names[key] = append(names[key], e.Name)
	}
	return names
}

// spelledApart reports whether the listings of the two sides spell a name apart.
// The check saw them alike, so a name has just been renamed by capitals here
// (the cloud is listed first). listedAs would take both spellings for those of
// the check, and no later line of bisync would stop the run. Two spellings that
// only one side holds are not apart.
func spelledApart(here, cloud []Entry) bool {
	spellings := func(names []string) []string {
		slices.Sort(names)
		return slices.Compact(names)
	}
	theirs := listedAs(nil, cloud)
	for key, names := range listedAs(here, nil) {
		if other := theirs[key]; other != nil && !slices.Equal(spellings(names), spellings(other)) {
			return true
		}
	}
	return false
}

// overwrites reports whether msg, the next line of the log, shows a name that
// has just come to be spelled apart.
func (r *renames) overwrites(msg string) bool {
	m := deltaRe.FindStringSubmatch(msg)
	if m == nil {
		return false
	}
	side, what, name := m[1], m[2], unquoted(m[3])
	key := engine.FoldName(name)
	if was := r.checked[key]; was != nil && !slices.Contains(was, name) {
		return true
	}
	if side == "1" {
		if r.here == nil {
			r.here = map[string]string{}
		}
		r.here[key] = name
		return false
	}
	here, ok := r.here[key]
	return what == "File is new" && ok && here != name
}

// unquoted is name as a listing has it: rclone quotes one with characters that
// do not print.
func unquoted(name string) string {
	if s, err := strconv.Unquote(name); err == nil && strings.HasPrefix(name, `"`) {
		return s
	}
	return name
}
