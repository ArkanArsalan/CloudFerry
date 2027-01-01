package rclonecmd

// What Windows would make of the names of a cloud folder, checked before every
// run there: two names that differ only in capital letters are one name, and a
// short name such as MYMUSI~1 opens another item (FR-46, D-080 b, D-081). A run
// that finds either does not start, so that both sides stay as they are.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
	"golang.org/x/text/unicode/norm"
)

// ignoreCapitals makes rclone take two names that differ only in capital
// letters for one, as the disk of Windows does. D-024 (2) bans it for a disk
// that keeps them apart, where it drops one of two files, so a run gets it only
// where the check saw that no two items become one by it. It is for a name that
// appears between the check and bisync: without it bisync writes such a cloud
// file over the local one without having looked at that one.
const ignoreCapitals = "--ignore-case-sync"

// A second spelling that arrived between the check and bisync: rclone reports it
// while it lists, and is stopped there.
const (
	appearedInSync = engine.SameName + ", appeared while CloudFerry was syncing, so the sync was stopped. CloudFerry looks again by itself. While both are there it stays stopped."
	appearedInLink = engine.SameName + ", appeared while CloudFerry was linking, so the link was stopped. Try again."
)

// What the system says about names; Windows replaces these.
var (
	// literalPath is path as it is written, not as Windows would read it.
	literalPath = func(path string) string { return path }
	// longName is the name under which a folder lists the item that path opens.
	longName = func(path string) string { return "" }
	// nameCannotExist reports an error for a name no item can have.
	nameCannotExist = func(error) bool { return false }
	lstat           = os.Lstat
)

// listNames lists the folder dir of a side with the filters of a run, as bisync
// will see it. stop is the result of a run whose listing failed: it is never
// taken as empty.
func (r *Runner) listNames(ctx context.Context, dir, filtersFile string) (list []Entry, stop *engine.Result, err error) {
	out, errOut, exit, err := r.rcloneRun(ctx, "lsjson", "-R", "--no-mimetype", "--filter-from", filtersFile, "--use-json-log", dir)
	if err != nil {
		return nil, nil, startError(err)
	}
	if exit != 0 {
		return nil, listStop(exit, errOut), nil
	}
	list, err = decodeListing(out, true)
	return list, nil, err
}

// listStop is the result of a run whose listing of a side failed: what the
// same failure of bisync would have made it.
func listStop(exit int, stderr string) *engine.Result {
	st := newLogState(nil)
	for _, line := range strings.Split(stderr, "\n") {
		st.add(line)
	}
	res := &engine.Result{ExitCode: exit, Log: slices.Clone(st.log)}
	res.Outcome, res.Message = classify(exit, false, st)
	return res
}

// nameReport is what the check found in a folder that can be synced.
type nameReport struct {
	both  map[string]string // folded path -> path, of the items both sides have
	plain bool              // rclone may get ignoreCapitals
	cloud []Entry           // the listing of the cloud
}

// checkNames is the stop for the names of the cloud listing list, if any; then
// is engine.CarriesOn or engine.ThenTryAgain.
func checkNames(local, filtersFile string, list []Entry, then string) (nameReport, *engine.Result, error) {
	filters, err := os.ReadFile(filtersFile)
	if err != nil {
		return nameReport{}, nil, err
	}
	why, report, err := nameProblem(local, list, engine.ShortcutRuleNames(filters))
	switch {
	case err != nil:
		return nameReport{}, nil, err
	case why != "":
		return nameReport{}, &engine.Result{Outcome: engine.DuplicateNames, ExitCode: -1, Message: why + then, Recheck: true}, nil
	}
	report.cloud = list
	return report, nil, nil
}

// stopError is a stop as the error of a preview.
func stopError(stop *engine.Result) error {
	if ae := engine.AuthFailure(stop.Outcome, stop.Message); ae != nil {
		return ae
	}
	return errors.New(stop.Message)
}

// cloudItem is one item of the cloud listing with what it holds.
type cloudItem struct {
	name string
	dir  bool
	kids []*cloudItem
}

// cloudTree puts the items of a recursive listing into their folders.
func cloudTree(list []Entry) *cloudItem {
	root := &cloudItem{dir: true}
	at := map[string]*cloudItem{"": root}
	var add func(p string, dir bool) *cloudItem
	add = func(p string, dir bool) *cloudItem {
		if it, ok := at[p]; ok {
			return it
		}
		parent, name := "", p
		if i := strings.LastIndex(p, "/"); i >= 0 {
			parent, name = p[:i], p[i+1:]
		}
		it := &cloudItem{name: name, dir: dir}
		up := add(parent, true)
		up.kids = append(up.kids, it)
		at[p] = it
		return it
	}
	for _, e := range list {
		add(e.Name, e.IsDir)
	}
	for _, it := range at {
		slices.SortFunc(it.kids, func(a, b *cloudItem) int { return strings.Compare(a.name, b.name) })
	}
	return root
}

// diskPath is how rel, a path as rclone lists it, is written on this computer.
func diskPath(rel string) string {
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		parts[i] = engine.DiskName(part)
	}
	return strings.Join(parts, "/")
}

// localPath is where rel, a path as rclone lists it, lies under local.
func localPath(local, rel string) string {
	return filepath.Join(local, filepath.FromSlash(diskPath(rel)))
}

type nameCheck struct {
	local     string   // the synced folder
	shortcuts []string // the names the filters leave out
	found     nameReport
}

// nameProblem says why the items of list cannot live together in the folder
// local and what to do about it, "" if they can.
func nameProblem(local string, list []Entry, shortcuts []string) (why string, found nameReport, err error) {
	c := nameCheck{local: local, shortcuts: shortcuts,
		found: nameReport{both: map[string]string{}, plain: !listedTwice(list)}}
	why, err = c.folder("", cloudTree(list).kids, true)
	return why, c.found, err
}

// listedTwice reports whether the cloud has two items under one name, as Google
// Drive can. rclone reports those on every run.
func listedTwice(list []Entry) bool {
	seen := map[string]bool{}
	for _, e := range list {
		key := e.Name
		if e.IsDir {
			key += "/"
		}
		if seen[key] {
			return true
		}
		seen[key] = true
	}
	return false
}

// alikeKey is what rclone compares names by when it ignores capitals.
func alikeKey(name string) string { return strings.ToLower(norm.NFC.String(name)) }

// listedAlike reports whether rclone, ignoring capitals, would take two
// different paths of list for one.
func listedAlike(list []Entry) bool {
	seen := map[string]string{}
	for _, e := range list {
		key := alikeKey(e.Name)
		if other, ok := seen[key]; ok && other != e.Name {
			return true
		}
		seen[key] = e.Name
	}
	return false
}

// alike clears plain when rclone, ignoring capitals, would take two different
// names of one folder for one: rclone also folds letters that Windows keeps
// apart, such as İ and i.
func (c *nameCheck) alike(items []*cloudItem, here []fs.DirEntry) {
	seen := map[string]string{}
	add := func(name string) {
		key := alikeKey(name)
		if other, ok := seen[key]; ok && other != name {
			c.found.plain = false
		}
		seen[key] = name
	}
	for _, it := range items {
		add(engine.DiskName(it.name))
	}
	for _, e := range here {
		add(e.Name())
	}
}

// folder checks the items of the cloud folder rel, then those of its folders.
// onDisk says that this computer has the folder too.
func (c *nameCheck) folder(rel string, items []*cloudItem, onDisk bool) (string, error) {
	seen := map[string]string{}
	for _, it := range items {
		key := engine.FoldName(engine.DiskName(it.name))
		if other, ok := seen[key]; ok {
			return c.cloudTwins(rel, other, it.name), nil
		}
		seen[key] = it.name
	}
	dir := c.local
	if rel != "" {
		dir = localPath(c.local, rel)
	}
	var here []fs.DirEntry
	if onDisk {
		var err error
		if here, err = os.ReadDir(literalPath(dir)); err != nil {
			return "", fmt.Errorf("rclonecmd: reading the folder to compare its names: %w", err)
		}
	}
	c.alike(items, here)
	disk := map[string][]fs.DirEntry{}
	for _, e := range here {
		key := engine.FoldName(e.Name())
		disk[key] = append(disk[key], e)
	}
	var missing []string // cloud items this computer does not have
	into := map[string]bool{}
	for _, it := range items {
		name := engine.DiskName(it.name)
		switch found := disk[engine.FoldName(name)]; {
		case len(found) > 1: // a folder that Windows was told to keep capitals apart in
			return c.localTwins(rel, found[0].Name(), found[1].Name()), nil
		case len(found) == 1 && found[0].Name() != name:
			return c.otherSpelling(rel, found[0], it), nil
		case len(found) == 1:
			p := path.Join(rel, it.name)
			c.found.both[engine.FoldName(p)] = p
			into[it.name] = found[0].IsDir() // a junction is not a folder here
		case onDisk:
			p := literalPath(filepath.Join(dir, name))
			_, err := lstat(p)
			if err == nil {
				return c.opensOther(rel, it.name, longName(p)), nil
			}
			if !errors.Is(err, fs.ErrNotExist) && !nameCannotExist(err) {
				return "", fmt.Errorf("rclonecmd: looking for %q on this computer: %w", name, err)
			}
			missing = append(missing, it.name)
		default:
			missing = append(missing, it.name)
		}
	}
	if why := c.shortPair(rel, missing); why != "" {
		return why, nil
	}
	for _, it := range items {
		if !it.dir {
			continue
		}
		if why, err := c.folder(path.Join(rel, it.name), it.kids, into[it.name]); why != "" || err != nil {
			return why, err
		}
	}
	return "", nil
}

// winName starts a stop for a name that Windows opens as something else. The
// app knows it by these words, as it knows engine.SameName.
const winName = "two items with the same name for Windows"

// at is how a message names the folder rel.
func (c *nameCheck) at(rel string) string { return path.Join(filepath.Base(c.local), rel) }

func (c *nameCheck) cloudTwins(rel, a, b string) string {
	return fmt.Sprintf("%s, are in %q in the cloud: %q and %q. Windows cannot keep both. Rename one in the cloud;", engine.SameName, c.at(rel), a, b)
}

func (c *nameCheck) localTwins(rel, a, b string) string {
	return fmt.Sprintf("%s, are in the same folder on this computer, %q: %q and %q. Rename one;", engine.SameName, c.at(rel), a, b)
}

// otherSpelling is the stop for a cloud item that is spelled with other
// capitals on this computer.
func (c *nameCheck) otherSpelling(rel string, here fs.DirEntry, cloud *cloudItem) string {
	both := fmt.Sprintf("%s, are in %q: %q on this computer and %q in the cloud", engine.SameName, c.at(rel), here.Name(), cloud.name)
	switch {
	case c.isShortcut(here.Name()): // the same spelling would leave the cloud's item out
		return c.opensOther(rel, cloud.name, here.Name())
	case here.IsDir() && !cloud.dir || here.Type().IsRegular() && cloud.dir:
		return both + ", one a file and one a folder. Rename one;"
	}
	return both + ". Give both the same spelling;"
}

func (c *nameCheck) isShortcut(name string) bool {
	return slices.ContainsFunc(c.shortcuts, func(s string) bool { return engine.FoldName(s) == engine.FoldName(name) })
}

// opensOther is the stop for a cloud name that Windows opens as another item
// of the folder, whose name is long.
func (c *nameCheck) opensOther(rel, cloud, long string) string {
	what := "another item of this computer"
	switch {
	case c.isShortcut(long):
		what = fmt.Sprintf("the Windows shortcut %q, which CloudFerry leaves out", long)
	case long != "":
		what = fmt.Sprintf("%q on this computer", long)
	}
	return fmt.Sprintf("%s, in %q: Windows opens %q in the cloud as %s. Rename %q in the cloud;", winName, c.at(rel), cloud, what, cloud)
}

func (c *nameCheck) shortPair(rel string, missing []string) string {
	for _, short := range missing {
		if !shortNameRe.MatchString(short) {
			continue
		}
		for _, long := range missing {
			if shortOf(engine.DiskName(short), engine.DiskName(long)) {
				return fmt.Sprintf("%s, in %q: Windows can give %q the short name %q. Rename %q in the cloud;", winName, c.at(rel), long, short, short)
			}
		}
	}
	return ""
}

// shortNameRe is the shape of an 8.3 name that Windows makes: up to six
// characters, "~", a number, and up to three more after a full stop.
var shortNameRe = regexp.MustCompile(`^([^. ~]{1,6})~([0-9]{1,6})(\.[^. ]{1,3})?$`)

// shortOf reports whether short can be the 8.3 name Windows gives long. NTFS
// takes the first six characters without spaces and full stops and the first
// three after the last full stop; after four such names, two characters and
// four hex digits of a hash stand before the "~". A name that fits 8.3 already
// gets no short name.
func shortOf(short, long string) bool {
	m := shortNameRe.FindStringSubmatch(engine.FoldName(short))
	if m == nil || len([]rune(m[1]))+len(m[2])+1 > 8 || fits83(long) {
		return false
	}
	clean := strings.NewReplacer(" ", "", "+", "_", ",", "_", ";", "_", "=", "_", "[", "_", "]", "_")
	stem := strings.TrimLeft(clean.Replace(engine.FoldName(long)), ".")
	ext := ""
	if i := strings.LastIndex(stem, "."); i >= 0 {
		stem, ext = stem[:i], "."+first(stem[i+1:], 3)
	}
	stem = strings.ReplaceAll(stem, ".", "")
	prefix := m[1]
	if m[3] != ext {
		return false
	}
	if prefix == first(stem, 6) {
		return true
	}
	start, hash := first(stem, 2), strings.TrimPrefix(prefix, first(stem, 2))
	_, err := strconv.ParseUint(hash, 16, 16)
	return strings.HasPrefix(prefix, start) && len(hash) == 4 && err == nil
}

// fits83 reports whether name is a valid 8.3 name as it is.
func fits83(name string) bool {
	stem, ext, _ := strings.Cut(name, ".")
	return stem != "" && len([]rune(stem)) <= 8 && len([]rune(ext)) <= 3 && !strings.ContainsAny(name, " +,;=[]") && !strings.Contains(ext, ".")
}

// first is the first n characters of s.
func first(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// listedRe matches an entry of a bisync listing: flags, size, hash, id, time and
// the quoted name.
var listedRe = regexp.MustCompile(`^(\S) +(-?[0-9]+) \S+ \S+ (\S+) (".*")$`)

// respell gives the prior listings of workDir the spelling that an item now has
// on both sides (now: folded path -> path). bisync would take a change of
// capitals for a delete and a new file, and the delete guard would stop it for
// good. Entries are renamed only, never added or dropped. A listing that cannot
// be read or rewritten is left as it is: the worst case is a guard stop, never
// a lost file.
func respell(workDir string, now map[string]string) {
	for _, pat := range []string{"*.path1.lst", "*.path2.lst", "*.path1.lst-old", "*.path2.lst-old"} {
		files, _ := filepath.Glob(filepath.Join(fsutil.GlobEscape(workDir), pat))
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			out, changed := respellListing(string(b), now)
			if !changed {
				continue
			}
			tmp := f + ".cf-tmp"
			if os.WriteFile(tmp, []byte(out), 0o600) != nil || fsutil.Replace(tmp, f) != nil {
				os.Remove(tmp)
			}
		}
	}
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
