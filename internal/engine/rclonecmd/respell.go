package rclonecmd

// A change of capitals on both sides since the last run would look to bisync
// like a delete and a new file, and the delete guard would stop it for good. The
// prior listings get the new spelling before the run.

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
)

// listedRe matches an entry of a bisync listing: flags, size, hash, id, time and
// the quoted name.
var listedRe = regexp.MustCompile(`^(\S) +(-?[0-9]+) \S+ \S+ (\S+) (".*")$`)

// replaceListing puts a rewritten listing in place; a test makes it fail.
var replaceListing = fsutil.Replace

// respell gives the prior listings of workDir the spelling that an item now has
// on both sides (now: folded path -> path). Entries are renamed only, never added
// or dropped. Every new listing is written beside the old one before any takes
// its place. After an error some may have the new spelling and some the old one,
// and bisync must not run on them: the caller does not start, and the next run
// rewrites what is left first. For items still on both sides that run then copies
// and deletes nothing (TestRealListingsRewrittenInPartWaitForTheRest). An item
// that leaves one side in between is not tested.
func respell(workDir string, now map[string]string) error {
	var written []string // listings with a new one beside them
	defer func() {
		for _, f := range written {
			_ = os.Remove(f + ".cf-tmp") // gone if it took its place
		}
	}()
	for _, pat := range []string{"*.path1.lst", "*.path2.lst", "*.path1.lst-old", "*.path2.lst-old"} {
		files, err := filepath.Glob(filepath.Join(fsutil.GlobEscape(workDir), pat))
		if err != nil {
			return err
		}
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				return err
			}
			out, changed := respellListing(string(b), now)
			if !changed {
				continue
			}
			written = append(written, f)
			if err := os.WriteFile(f+".cf-tmp", []byte(out), 0o600); err != nil {
				return err
			}
		}
	}
	for _, f := range written {
		if err := replaceListing(f+".cf-tmp", f); err != nil {
			return err
		}
	}
	return nil
}

func respellListing(listing string, now map[string]string) (out string, changed bool) {
	lines := strings.SplitAfter(listing, "\n")
	taken := map[string]bool{}
	names := make([]string, len(lines))
	for i, line := range lines {
		if m := listedRe.FindStringSubmatch(strings.TrimRight(line, "\r\n")); m != nil {
			names[i], _ = strconv.Unquote(m[4])
			taken[names[i]] = true
		}
	}
	for i, name := range names {
		if name == "" {
			continue
		}
		to := spelled(name, now)
		if to == name || taken[to] {
			continue
		}
		taken[to] = true
		lines[i] = lines[i][:strings.IndexByte(lines[i], '"')] + strconv.Quote(to) + "\n"
		changed = true
	}
	return strings.Join(lines, ""), changed
}

// spelled is name with the longest start of it that both sides have now spelled
// as they spell it.
func spelled(name string, now map[string]string) string {
	parts := strings.Split(name, "/")
	for n := len(parts); n > 0; n-- {
		if s, ok := now[engine.FoldName(strings.Join(parts[:n], "/"))]; ok {
			return strings.Join(append(strings.Split(s, "/"), parts[n:]...), "/")
		}
	}
	return name
}
