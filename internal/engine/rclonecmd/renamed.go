package rclonecmd

// After the check of a run the two sides can come to spell a name apart:
//   - the cloud renames by capitals a file that also changed on this computer.
//     bisync takes that for one file deleted there and a new one, and sends this
//     computer's version: a cloud that takes any capitals writes it over the new
//     one.
//   - a new file appears on each side under names that differ only in capitals.
//     bisync copies each to the other side, and Windows writes the one of the
//     cloud over the one here with no copy in the trash.
// bisync lists its changes before it writes, so the run is stopped there. rclone
// does not wait for that: the stop only has to be faster than the request to the
// cloud that rclone makes before its first write.

import (
	"regexp"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// deltaRe is a line of bisync's list of changes, without its colours, such as
// "- Path2    File is new    - a.txt". It lists those of this computer (Path1)
// first. The words are rclone's own (TestRealStopLines).
var deltaRe = regexp.MustCompile(`^- +Path([12]) +(File is new|File changed: [^-]*?) +- (.+)$`)

// renames follows those lines of one run.
type renames struct {
	here map[string]string // folded name -> name of a file new or changed on this computer
}

// overwrites reports whether msg, the next line of the log, shows such a file new
// in the cloud under another spelling. A run does not start while the sides spell
// a name apart, so that spelling has just appeared.
func (r *renames) overwrites(msg string) bool {
	m := deltaRe.FindStringSubmatch(msg)
	if m == nil {
		return false
	}
	side, what, name := m[1], m[2], m[3]
	key := engine.FoldName(name)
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
