package windows

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// The right-click menu of File Explorer (spec "Right-click menu"): a "CloudFerry"
// submenu in the user's own classes, for files and folders. Explorer itself
// hides it outside the synced folders, by the AppliesTo condition written here.
// There is none on the background of a folder: Explorer shows no entry there
// that has a condition, whatever it says, and one without would be in every
// folder of the computer (explorer_menu_windows_test.go). On Windows 11 the
// entries are under "Show more options".

const (
	classesKey = `Software\Classes`
	menuName   = "CloudFerry"
	// ownerMark marks our key: one of the same name without it is another program's.
	ownerMark = "CloudFerryOwner"
	// maxCondition is the longest AppliesTo written, in characters. Explorer
	// hides an entry whose condition is far longer: 23000 worked, 35000 did not.
	maxCondition = 30000
)

// menuClasses: the background of a folder is only ever removed.
var menuClasses = []string{`*`, `Directory`, `Directory\Background`}

// menuItems are the submenu's entries in the order of their key names.
var menuItems = []struct{ key, action, text string }{
	{"1sync", "sync", "Sync now"},
	{"2conflicts", "conflicts", "Show conflict versions"},
	{"3web", "web", "Open in cloud"},
	{"4pause", "pause", "Pause or resume syncing"},
}

// Explorer writes and removes that menu. Like the Service, only the installed
// copy changes it.
type Explorer struct {
	Service *Service // says where the installed copy is and whether this is it
	Classes string   // the classes key below Service.Root
}

var (
	_ platform.FileManager = (*Explorer)(nil)
	_ platform.FolderMenu  = (*Explorer)(nil)
)

// NewExplorer returns the menu of the current user.
func NewExplorer(getenv func(string) string) (*Explorer, error) {
	s, err := NewService(getenv)
	if err != nil {
		return nil, err
	}
	return &Explorer{Service: s, Classes: classesKey}, nil
}

// regKey is a registry key with what lies below it.
type regKey struct {
	values map[string]string // "" is the default value
	subs   map[string]regKey
}

func (a regKey) equal(b regKey) bool {
	return maps.Equal(a.values, b.values) && maps.EqualFunc(a.subs, b.subs, regKey.equal)
}

func (e *Explorer) path(class string) string { return e.Classes + `\` + class + `\shell\` + menuName }

func (e *Explorer) app() string { return filepath.Join(e.Service.InstallDir, appExe) }

// longName is path as Explorer names it: a short name (RUNNER~1) in the
// condition would match nothing.
func longName(path string) string {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(p, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		return path
	}
	return windows.UTF16ToString(buf[:n])
}

// cond is one test of the path of an item. A path cannot hold a quote, so
// nothing in it has to be escaped. The parsing path is the real one, never a
// translated folder name.
func cond(op, path string) string { return "System.ParsingPath:" + op + `"` + path + `"` }

// within matches what lies inside dir, and dir itself if self.
func within(dir string, self bool) string {
	inside := cond("~<", strings.TrimSuffix(dir, `\`)+`\`)
	if self {
		return cond("=", dir) + " OR " + inside
	}
	return inside
}

// clauses is one test per folder that class shows the menu in.
func clauses(class string, folders []platform.SyncedFolder, except bool) []string {
	self := class != `*` // a file is never the folder itself
	var out []string
	for _, f := range folders {
		path := filepath.Clean(f.Path)
		if !filepath.IsAbs(path) || strings.ContainsRune(path, '"') {
			continue
		}
		path = longName(path)
		if f.FilesOnly {
			if class == `*` {
				out = append(out, `System.ItemFolderPathDisplay:="`+path+`"`)
			}
			continue
		}
		c := "(" + within(path, self) + ")"
		if except && len(f.Except) > 0 {
			var off []string
			for _, x := range f.Except {
				off = append(off, within(longName(filepath.Clean(x)), true))
			}
			c = "(" + c + " AND NOT (" + strings.Join(off, " OR ") + "))"
		}
		out = append(out, c)
	}
	slices.Sort(out) // the same folders give the same text, in any order
	return slices.Compact(out)
}

func tooLong(s string) bool { return len(utf16.Encode([]rune(s))) > maxCondition }

// condition is the AppliesTo of one class, "" if the class has nothing to show.
// If it gets too long, the switched-off folders are no longer left out (an
// action there does nothing), and then folders are left out: complete is false.
func condition(class string, folders []platform.SyncedFolder) (applies string, complete bool) {
	if class == `Directory\Background` {
		return "", true
	}
	list := clauses(class, folders, true)
	if tooLong(strings.Join(list, " OR ")) {
		list = clauses(class, folders, false)
	}
	complete = true
	for tooLong(strings.Join(list, " OR ")) {
		list, complete = list[:len(list)-1], false
	}
	return strings.Join(list, " OR "), complete
}

// command is what Explorer runs for an entry. It replaces %1 with the path of
// the item, without a shell. The path comes last (see the app's parseAction).
func (e *Explorer) command(action string) string {
	return `"` + e.app() + `" --action ` + action + ` --path "%1"`
}

// want is the key that class should have; false: none.
func (e *Explorer) want(class string, folders []platform.SyncedFolder) (k regKey, wanted, complete bool) {
	applies, complete := condition(class, folders)
	if applies == "" {
		return regKey{}, false, complete
	}
	items := map[string]regKey{}
	for _, it := range menuItems {
		items[it.key] = regKey{
			// Without it the app starts in the folder that is shown and keeps it
			// in use until it leaves (app/os_windows.go).
			values: map[string]string{"MUIVerb": it.text, "NoWorkingDirectory": ""},
			subs:   map[string]regKey{"command": {values: map[string]string{"": e.command(it.action)}}},
		}
	}
	return regKey{
		values: map[string]string{
			"MUIVerb":     menuName,
			"Icon":        `"` + e.app() + `",0`,
			"SubCommands": "", // the entries are the keys below "shell"
			// With several items selected there is no entry, so no action
			// starts many times.
			"MultiSelectModel": "Single",
			"AppliesTo":        applies,
			ownerMark:          "1",
		},
		subs: map[string]regKey{"shell": {subs: items}},
	}, true, complete
}

// read returns the key at path. A value that is not text reads as its type, so
// it never counts as what we wrote.
func (e *Explorer) read(path string) (k regKey, exists bool, err error) {
	h, err := registry.OpenKey(e.Service.Root, path, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
	if errors.Is(err, registry.ErrNotExist) {
		return k, false, nil
	}
	if err != nil {
		return k, false, err
	}
	defer h.Close()
	names, err := h.ReadValueNames(-1)
	if err != nil {
		return k, false, err
	}
	for _, n := range names {
		v, typ, err := h.GetStringValue(n)
		if errors.Is(err, registry.ErrUnexpectedType) {
			v = "type " + strconv.Itoa(int(typ))
		} else if err != nil {
			return k, false, err
		}
		if k.values == nil {
			k.values = map[string]string{}
		}
		k.values[n] = v
	}
	subs, err := h.ReadSubKeyNames(-1)
	if err != nil {
		return k, false, err
	}
	for _, n := range subs {
		sub, ok, err := e.read(path + `\` + n)
		if err != nil {
			return k, false, err
		}
		if ok {
			if k.subs == nil {
				k.subs = map[string]regKey{}
			}
			k.subs[n] = sub
		}
	}
	return k, true, nil
}

// foreign: a key of our name that is not ours. An empty one holds nothing that
// could be lost (a write that was cut off leaves one).
func (k regKey) foreign() bool {
	_, ours := k.values[ownerMark]
	return !ours && (len(k.values) > 0 || len(k.subs) > 0)
}

// remove deletes the key at path with everything below it.
func (e *Explorer) remove(path string) error {
	k, exists, err := e.read(path)
	if err != nil || !exists {
		return err
	}
	for n := range k.subs {
		if err := e.remove(path + `\` + n); err != nil {
			return err
		}
	}
	return registry.DeleteKey(e.Service.Root, path)
}

// write creates the key at path. The mark goes first, so that a key left half
// written is still ours.
func (e *Explorer) write(path string, k regKey) error {
	h, _, err := registry.CreateKey(e.Service.Root, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer h.Close()
	names := slices.Sorted(maps.Keys(k.values))
	if i := slices.Index(names, ownerMark); i >= 0 {
		names = append([]string{ownerMark}, slices.Delete(names, i, i+1)...)
	}
	for _, n := range names {
		if err := h.SetStringValue(n, k.values[n]); err != nil {
			return err
		}
	}
	for n, sub := range k.subs {
		if err := e.write(path+`\`+n, sub); err != nil {
			return err
		}
	}
	return nil
}

func (e *Explorer) foreignError(paths []string) error {
	return fmt.Errorf(`another program's menu entry named "CloudFerry" is left alone: HKCU\%s`, strings.Join(paths, `, HKCU\`))
}

// Sync implements platform.FolderMenu. It writes only what differs.
func (e *Explorer) Sync(folders []platform.SyncedFolder) (changed bool, err error) {
	if !e.Service.Managed() {
		return false, nil
	}
	var foreign []string
	all := true // every folder has its entry
	for _, class := range menuClasses {
		path := e.path(class)
		have, exists, err := e.read(path)
		if err != nil {
			return changed, err
		}
		if exists && have.foreign() {
			foreign = append(foreign, path)
			continue
		}
		want, wanted, complete := e.want(class, folders)
		all = all && complete
		if exists == wanted && (!wanted || have.equal(want)) {
			continue
		}
		changed = true
		if err := e.remove(path); err != nil {
			return changed, err
		}
		if wanted {
			if err := e.write(path, want); err != nil {
				return changed, err
			}
		}
	}
	if len(foreign) > 0 {
		return changed, e.foreignError(foreign)
	}
	if !all {
		return changed, errors.New("there are too many synced folders for File Explorer's menu: some of them have no entry")
	}
	return changed, nil
}

func (e *Explorer) mayChange() error {
	if e.Service.Managed() {
		return nil
	}
	return fmt.Errorf("this copy of CloudFerry is not the installed one (%s): it does not change File Explorer's menu", e.Service.InstallDir)
}

// Install implements platform.FileManager: the menu for ext.Folders.
func (e *Explorer) Install(ext platform.FileManagerExt) ([]string, error) {
	if err := e.mayChange(); err != nil {
		return nil, err
	}
	if fi, err := os.Stat(e.app()); err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("the CloudFerry app is missing: %s", e.app())
	}
	if _, err := e.Sync(ext.Folders); err != nil {
		return nil, err
	}
	if applies, _ := condition(`*`, ext.Folders); applies == "" {
		return []string{"No folder is synced yet, so there is no entry now. CloudFerry adds it when a folder is synced."}, nil
	}
	return []string{`Right-click a file or folder in a synced folder and choose CloudFerry (on Windows 11 first "Show more options").`}, nil
}

// Uninstall implements platform.FileManager: our keys go with all below them.
func (e *Explorer) Uninstall(platform.FileManagerExt) (removed, skipped []string, err error) {
	if err := e.mayChange(); err != nil {
		return nil, nil, err
	}
	for _, class := range menuClasses {
		path := e.path(class)
		have, exists, err := e.read(path)
		switch {
		case err != nil:
			return removed, skipped, err
		case !exists:
		case have.foreign():
			skipped = append(skipped, `HKCU\`+path)
		default:
			if err := e.remove(path); err != nil {
				return removed, skipped, err
			}
			removed = append(removed, `HKCU\`+path)
		}
	}
	return removed, skipped, nil
}

// Status implements platform.FileManager.
func (e *Explorer) Status(ext platform.FileManagerExt) (platform.FileManagerStatus, error) {
	st := platform.FileManagerStatus{Host: true}
	ours, differ := false, false
	for _, class := range menuClasses {
		path := e.path(class)
		have, exists, err := e.read(path)
		if err != nil {
			return st, err
		}
		if exists && have.foreign() {
			st.Foreign = append(st.Foreign, `HKCU\`+path)
			continue
		}
		want, wanted, _ := e.want(class, ext.Folders)
		ours = ours || exists
		differ = differ || exists != wanted || wanted && !have.equal(want)
	}
	switch {
	case !ours:
		st.State = "not installed"
	case differ:
		st.State = "outdated"
	default:
		st.State = "installed"
	}
	return st, nil
}
