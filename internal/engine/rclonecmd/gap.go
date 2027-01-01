package rclonecmd

// A path that appears in the cloud after the check of a run can still open an
// item of this computer that bisync does not know by that path: the short name
// of an item, or other capitals of an item that the filters keep out. bisync
// takes such a path for a new file and writes it over that item, with no copy in
// the trash. Every run on Windows therefore leaves these paths out. A run or
// link that cannot get ignoreCapitals leaves out every other spelling of a
// listed path too, where the cloud can hold two spellings. Where it cannot, a
// run is stopped by what bisync lists (renamed.go).

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

var experimentLinkRules bool // experiment only

// gapArgs are the arguments that guard a bisync of local against what appears
// after its check, which found names. here are the items of local that they were
// made from. done removes what they refer to. Where names look alike it sets
// names.folds.
func (r *Runner) gapArgs(ctx context.Context, local, filtersFile string, names *nameReport) (args []string, here []Entry, done func(), stop *engine.Result, err error) {
	here, stop, err = r.listNames(ctx, local, filtersFile)
	if stop != nil || err != nil {
		return nil, nil, nil, stop, err
	}
	kept, err := keptOut(local, here, names.cloud)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	rules := gapRules(here, names.cloud, kept)
	// The check compared the names in the folders of the cloud. Those in a folder
	// that only this computer has show in its listing alone.
	if names.plain && !listedAlike(here) {
		args = []string{ignoreCapitals}
		if experimentLinkRules {
			rules += spellingRules(here, names.cloud)
		}
	} else {
		if names.folds, stop, err = r.foldsCapitals(ctx, names.dest); stop != nil || err != nil {
			return nil, nil, nil, stop, err
		}
		// Where the cloud takes two spellings for one, a new spelling in it is the
		// listed path itself. A rule would hide it, and this computer's version
		// would go over the one in the cloud: a link takes that spelling for the
		// file here, and a run is stopped when bisync lists it.
		if !names.folds {
			rules += spellingRules(here, names.cloud) // nothing else stops a second spelling that appears from now on
		}
	}
	file, err := tempRules(rules)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	// rclone reads these after the filters of the run, which keep the last word.
	return append(args, "--filter-from", file), here, func() { os.Remove(file) }, nil, nil
}

// keptOut are the paths, written as rclone lists them, of the items of local
// that the run does not see, which are those that the filters keep out. here
// and cloud are the listings of both sides: no path that either has is
// returned, in any spelling that a rule takes for one, except a folder in which
// neither side lists a file.
func keptOut(local string, here, cloud []Entry) ([]string, error) {
	dirs := []string{""}
	for _, e := range here {
		if e.IsDir {
			dirs = append(dirs, e.Name)
		}
	}
	slices.Sort(dirs) // a folder comes before the folders in it
	listed := map[string]bool{}
	files := map[string]bool{} // the listed files and the folders they lie in
	for _, e := range slices.Concat(here, cloud) {
		for p := diskPath(e.Name); p != "."; p = path.Dir(p) {
			listed[ruleFold(p)] = true
			if !e.IsDir {
				files[ruleFold(p)] = true
			}
		}
	}
	var out []string
	whole := map[string]bool{} // folders that are out with all they hold
	for _, dir := range dirs {
		if whole[path.Dir(dir)] {
			whole[dir] = true
			continue
		}
		entries, err := os.ReadDir(literalPath(localPath(local, dir)))
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed since it was listed
		}
		if err != nil {
			return nil, fmt.Errorf("rclonecmd: reading a folder for the names it keeps out: %w", err)
		}
		// rclone lists the folders inside an ignored folder too, without their
		// files: one rule for the folder instead of one for every file.
		if dir != "" && len(entries) > 0 && !files[ruleFold(diskPath(dir))] {
			out, whole[dir] = append(out, dir), true
			continue
		}
		for _, e := range entries {
			if !listed[ruleFold(path.Join(diskPath(dir), e.Name()))] {
				out = append(out, path.Join(dir, e.Name()))
			}
		}
	}
	return out, nil
}

// ruleFold is s as a rule with (?i) compares it. Go takes more letters for one
// than NTFS does, and no rule may take a listed path either way.
func ruleFold(s string) string {
	return strings.Map(func(r rune) rune {
		low := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			low = min(low, f)
		}
		return low
	}, s)
}

// gapRules are filter rules that leave out every name of the shape of a short
// name, and the paths kept in any spelling, with what lies in them. The paths of
// that shape that a side has are let through first.
func gapRules(here, cloud []Entry, kept []string) string {
	var short []string
	for _, e := range slices.Concat(here, cloud) {
		if shortPath.MatchString(e.Name) {
			short = append(short, e.Name)
		}
	}
	slices.Sort(short)
	var b strings.Builder
	ruleLines(&b, "+ /{{", slices.Compact(short), "}}")
	fmt.Fprintf(&b, "- {{%s}}\n- {{%s}}/**\n", shortShape, shortShape)
	ruleLines(&b, "- /{{(?i)", kept, "}}", "}}/**")
	return b.String()
}

// spellingRules leave out every other spelling of the paths that a side has, so
// that one that appears in the cloud after the check is not written over the file
// on this computer. The listed paths are let through first and are never left
// out, and so is what appears in a folder under the spelling it has. What is left
// out is synced by a later run, or stops it by name. These rules come after those
// of gapRules, which keep the last word.
func spellingRules(here, cloud []Entry) string {
	var all, dirs, files []string
	for _, e := range slices.Concat(here, cloud) {
		all = append(all, e.Name)
		if e.IsDir {
			dirs = append(dirs, e.Name)
		} else {
			files = append(files, e.Name)
		}
	}
	all, dirs, files = distinct(all), distinct(dirs), distinct(files)
	var b strings.Builder
	ruleLines(&b, "+ /{{", all, "}}")
	ruleLines(&b, "- /{{(?i)", files, "}}{{(?s:/.*)?}}")
	ruleLines(&b, "- /{{(?i)", dirs, "}}")
	// What is new under another spelling of a folder must not pass as new in the
	// folder above it: the deepest folders come first.
	depth := func(p string) int { return strings.Count(p, "/") }
	slices.SortStableFunc(dirs, func(a, b string) int { return depth(b) - depth(a) })
	for len(dirs) > 0 {
		n := 1
		for n < len(dirs) && depth(dirs[n]) == depth(dirs[0]) {
			n++
		}
		ruleLines(&b, "+ /{{", dirs[:n], "}}{{(?s:/.*)}}")
		ruleLines(&b, "- /{{(?i)", dirs[:n], "}}{{(?s:/.*)}}")
		dirs = dirs[n:]
	}
	return b.String()
}

// distinct sorts paths and drops the repeats. Paths of one folder then share a
// rule and its start, which keeps matching quick.
func distinct(paths []string) []string {
	slices.Sort(paths)
	return slices.Compact(paths)
}

// ruleSize keeps a line of the rules well under the 64 KiB that rclone reads.
const ruleSize = 16 << 10

// ruleLines writes rules for paths, several to a line: head, the paths as one
// choice and an end make a rule, and each end gets its own.
func ruleLines(b *strings.Builder, head string, paths []string, ends ...string) {
	var names []string
	size := 0
	for i, p := range paths {
		names = append(names, regexp.QuoteMeta(p))
		if size += len(p); size < ruleSize && i < len(paths)-1 {
			continue
		}
		for _, end := range ends {
			b.WriteString(head + strings.Join(names, "|") + end + "\n")
		}
		names, size = nil, 0
	}
}

// tempRules puts rules into a file that the caller removes.
func tempRules(rules string) (string, error) {
	f, err := os.CreateTemp("", "cloudferry-rules-*.txt")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(rules)
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
