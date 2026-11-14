package rclonecmd

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// DeleteFloor is the number of deletes that never trip the delete guard
// (D-045 a, D-046 d): fewer than this many, in one sync, always pass.
const DeleteFloor = 5

// Measured with rclone 1.75.2 on two local directories: bisync aborts when
// 100*deletes/entries > percent, an exact (not rounded) comparison, strictly
// greater. Entries are the lines of the prior listing on the side where the
// deletes happen (files, marker, directories). 4 of 10 passes at 40 and trips at
// 39; 4 of 11 (36.4 %) passes at 37 and trips at 36. So the smallest percent that
// lets (DeleteFloor-1) deletes pass is ceil(100*(DeleteFloor-1)/entries).

// effectiveMaxDelete returns the --max-delete percent for a normal run:
// max(configured, smallest percent at which DeleteFloor-1 deletes pass), capped
// at 99. The entry count is the smaller of the two prior listings in workdir, so
// the floor holds whichever side the deletes land on. No listing (first run) or
// an unreadable or empty one returns the configured percent unchanged.
//
// Consequence, intended: deleting ALL entries of a folder with fewer than
// DeleteFloor entries still trips (the cap is 99, and bisync refuses an empty
// side anyway); that looks like an emptied side, not a few ordinary deletes.
// Never combined with --force (I4); the link path does not call this.
func effectiveMaxDelete(workdir string, configured int) int {
	n := listingEntries(workdir)
	if n <= 0 {
		return configured
	}
	floor := (100*(DeleteFloor-1) + n - 1) / n // ceil
	if floor > 99 {
		floor = 99
	}
	if floor > configured {
		return floor
	}
	return configured
}

// listingEntries returns the smallest entry count among the bisync listings
// (*.path1.lst, *.path2.lst) in workdir, or 0 when there is none or one cannot be read.
func listingEntries(workdir string) int {
	var files []string
	for _, pat := range []string{"*.path1.lst", "*.path2.lst"} {
		m, err := filepath.Glob(filepath.Join(workdir, pat))
		if err != nil {
			return 0
		}
		files = append(files, m...)
	}
	if len(files) == 0 {
		return 0
	}
	min := 0
	for _, f := range files {
		n, ok := countEntries(f)
		if !ok {
			return 0
		}
		if min == 0 || n < min {
			min = n
		}
	}
	return min
}

func countEntries(path string) (int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	n := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		n++
	}
	return n, sc.Err() == nil
}
