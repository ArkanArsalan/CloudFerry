package rclonecmd

// A file that the cloud renames by capitals after the check of a run is, for
// bisync, one file deleted there and a new one. If the file also changed on this
// computer, bisync sends this computer's version: a cloud that takes any
// capitals, such as OneDrive, writes it over the new one, with no copy anywhere
// here. bisync lists its changes before it writes, so the run can stop there.

import (
	"regexp"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// deltaRe is a line of bisync's list of changes, without its colours, such as
// "- Path2    File is new    - a.txt". It lists those of this computer (Path1)
// first, and of a side the deleted files before the new ones.
var deltaRe = regexp.MustCompile(`^- +Path([12]) +(File was deleted|File is new|File changed: [^-]*?) +- (.+)$`)

// renames follows those lines of one run.
type renames struct {
	here    map[string]bool   // folded names of the files new or changed on this computer
	deleted map[string]string // folded name -> name of the files deleted in the cloud
}

// overwrites reports whether msg, the next line of the log, shows that bisync is
// about to send a file of this computer over one that the cloud renamed.
func (r *renames) overwrites(msg string) bool {
	m := deltaRe.FindStringSubmatch(msg)
	if m == nil {
		return false
	}
	side, what, name := m[1], m[2], m[3]
	key := engine.FoldName(name)
	switch {
	case side == "1":
		if what != "File was deleted" {
			if r.here == nil {
				r.here = map[string]bool{}
			}
			r.here[key] = true
		}
	case what == "File was deleted":
		if r.deleted == nil {
			r.deleted = map[string]string{}
		}
		r.deleted[key] = name
	case what == "File is new":
		return r.here[key] && r.deleted[key] != "" && r.deleted[key] != name
	}
	return false
}
