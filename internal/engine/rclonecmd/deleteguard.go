package rclonecmd

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
)

// DeleteFloor is the number of deletes that never trip the delete guard
// (D-045 a, D-046 d, D-047): fewer than this many, in one sync, pass, unless
// they would remove every non-marker entry of the folder.
const DeleteFloor = 5

// Measured with rclone 1.75.2 on two local directories: bisync aborts when
// 100*deletes/entries > percent, an exact (not rounded) comparison, strictly
// greater. Entries are the lines of the prior listing on the side where the
// deletes happen (files, the .cloudferry-marker, directories). 4 of 10 passes at
// 40 and trips at 39. So the smallest percent that lets k deletes pass is
// ceil(100*k/entries), and the largest percent that still trips when all
// entries-1 non-marker ones go is ceil(100*(entries-1)/entries)-1.

// effectiveMaxDelete returns the --max-delete percent for a normal run.
// k = min(DeleteFloor-1, n-2) deletes must pass (n counts the marker, so n-2 is
// "all user entries but one"); the percent is max(configured, ceil(100*k/n)),
// but the floor is capped below the percent that would let every non-marker
// entry go. A configured percent above that cap is the user's choice and wins.
// The entry count is the smaller of the two prior listings in workdir, so the
// rule holds whichever side the deletes land on. No listing (first run), an
// unreadable or empty one, or k < 1 returns the configured percent unchanged.
// Never combined with --force (I4); the link path does not call this.
func effectiveMaxDelete(workdir string, configured int) int {
	n := listingEntries(workdir)
	if n <= 0 {
		return configured
	}
	k := DeleteFloor - 1
	if n-2 < k {
		k = n - 2
	}
	if k < 1 {
		return configured
	}
	floor := (100*k + n - 1) / n // ceil
	if limit := (100*(n-1)+n-1)/n - 1; floor > limit {
		floor = limit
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
		m, err := filepath.Glob(filepath.Join(fsutil.GlobEscape(workdir), pat))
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
