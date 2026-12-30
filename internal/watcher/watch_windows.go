package watcher

// Windows refuses to rename or delete a folder while a handle is open somewhere
// below it, so a watch per folder (what fsnotify does) would get in the user's
// way. One ReadDirectoryChangesW on the root covers the whole tree instead.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/fsnotify/fsnotify"
	"golang.org/x/sys/windows"
)

// recursive is true: the one watch reports everything below the root, also what
// the watcher does not enter, so handleEvent has to filter.
const recursive = true

const (
	// The largest buffer that also works for a network folder.
	notifyBufSize = 64 << 10
	notifyMask    = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_LAST_WRITE
	// How long a renamed root can go unnoticed, in milliseconds: the watch
	// follows its folder and says nothing about it.
	rootCheckMillis = 500
)

// winSource watches one folder: its whole tree, or only its direct entries.
type winSource struct {
	subtree bool
	root    string
	events  chan fsnotify.Event // unbuffered, like errs, so that they keep their order
	errs    chan error
	stop    windows.Handle // signalled by Close
	closing chan struct{}  // closed by Close
	reader  sync.WaitGroup

	// The kernel writes into these while a read is pending, so they live in the
	// source, on the heap, and not on a stack that may move.
	ov  windows.Overlapped
	buf [notifyBufSize]byte
}

func newSource(shallow bool) (source, <-chan fsnotify.Event, <-chan error, error) {
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("watcher: create event: %w", err)
	}
	s := &winSource{subtree: !shallow, events: make(chan fsnotify.Event), errs: make(chan error),
		stop: stop, closing: make(chan struct{})}
	return s, s.events, s.errs, nil
}

// Add starts to watch the first folder it gets, the root. Every later one is
// inside it and already covered. Changes are collected from when it returns.
func (s *winSource) Add(dir string) error {
	if s.root != "" {
		return nil
	}
	h, err := openPath(dir, windows.FILE_LIST_DIRECTORY, windows.FILE_FLAG_OVERLAPPED)
	if err != nil {
		return err
	}
	s.root = dir
	started := make(chan error, 1)
	s.reader.Add(1)
	go s.read(h, started)
	return <-started
}

// Remove has nothing to do: there is no watch on a single folder.
func (s *winSource) Remove(string) error { return nil }

// Close stops the watch. It returns after the kernel has let go of the buffer
// and the folder. It must be called once.
func (s *winSource) Close() error {
	close(s.closing)
	err := windows.SetEvent(s.stop)
	if err == nil {
		s.reader.Wait()
		err = windows.CloseHandle(s.stop)
	}
	return err
}

// read owns the folder handle and every read on it.
func (s *winSource) read(h windows.Handle, started chan<- error) {
	defer s.reader.Done()
	defer windows.CloseHandle(h)
	// Windows cancels the pending reads of a thread that ends.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	ready, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		started <- fmt.Errorf("watcher: create event: %w", err)
		return
	}
	defer windows.CloseHandle(ready)

	pending := false
	issue := func() error {
		s.ov = windows.Overlapped{HEvent: ready}
		err := windows.ReadDirectoryChanges(h, &s.buf[0], uint32(len(s.buf)), s.subtree, notifyMask, nil, &s.ov, 0)
		pending = err == nil
		return err
	}
	// The buffer is in use until a cancelled read has completed.
	defer func() {
		if pending {
			var n uint32
			_ = windows.CancelIoEx(h, &s.ov)
			_ = windows.GetOverlappedResult(h, &s.ov, &n, true)
		}
	}()

	if err := issue(); err != nil {
		started <- fmt.Errorf("ReadDirectoryChangesW: %w", err)
		return
	}
	started <- nil

	for {
		which, err := windows.WaitForMultipleObjects([]windows.Handle{s.stop, ready}, false, rootCheckMillis)
		if which == windows.WAIT_OBJECT_0 {
			return
		}
		var records []record
		lost := false
		if err == nil && which == windows.WAIT_OBJECT_0+1 {
			var n uint32
			err = windows.GetOverlappedResult(h, &s.ov, &n, false)
			pending = false
			switch {
			case errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR):
				lost, err = true, nil
			case err == nil:
				var ok bool
				records, ok = decode(s.buf[:n])
				lost = !ok
			}
			// Ask for more before handling these. What happens between two
			// reads is kept by Windows for this handle; if that overflows, the
			// next read comes back empty, which is reported as lost.
			if err == nil {
				err = issue()
			}
		}

		if !s.deliver(records, lost) {
			return
		}
		if !s.rootStays(h) {
			// As fsnotify says it for a removed or renamed root.
			s.send(fsnotify.Event{Name: s.root, Op: fsnotify.Remove})
			return
		}
		if err != nil {
			s.sendErr(fmt.Errorf("%w: ReadDirectoryChangesW on %s: %w", errSourceEnded, s.root, err))
			return
		}
	}
}

// deliver passes one read on. It reports false once the source is closing.
func (s *winSource) deliver(records []record, lost bool) bool {
	if lost {
		return s.sendErr(fsnotify.ErrEventOverflow)
	}
	for _, r := range records {
		ev, err := s.event(r)
		if err != nil && !s.sendErr(err) || err == nil && !s.send(ev) {
			return false
		}
	}
	return true
}

func (s *winSource) send(ev fsnotify.Event) bool {
	select {
	case s.events <- ev:
		return true
	case <-s.closing:
		return false
	}
}

func (s *winSource) sendErr(err error) bool {
	select {
	case s.errs <- err:
		return true
	case <-s.closing:
		return false
	}
}

// event turns a record into the event fsnotify would have given. An error
// means that the change cannot be told.
func (s *winSource) event(r record) (fsnotify.Event, error) {
	var op fsnotify.Op
	switch r.action {
	case windows.FILE_ACTION_ADDED, windows.FILE_ACTION_RENAMED_NEW_NAME:
		op = fsnotify.Create
	case windows.FILE_ACTION_REMOVED:
		op = fsnotify.Remove
	case windows.FILE_ACTION_RENAMED_OLD_NAME:
		op = fsnotify.Rename
	case windows.FILE_ACTION_MODIFIED:
		op = fsnotify.Write
	default:
		return fsnotify.Event{}, fmt.Errorf("%w: unknown action %d for %q", fsnotify.ErrEventOverflow, r.action, r.name)
	}
	name, ok := longName(s.root, r.name, op == fsnotify.Remove || op == fsnotify.Rename)
	if !ok {
		return fsnotify.Event{}, fmt.Errorf("%w: cannot tell the long name of %q", fsnotify.ErrEventOverflow, r.name)
	}
	return fsnotify.Event{Name: filepath.Join(s.root, name), Op: op}, nil
}

// rootStays reports whether the watched path still leads to the folder of h.
func (s *winSource) rootStays(h windows.Handle) bool {
	now, err := openPath(s.root, 0, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(now)
	var a, b windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &a) != nil || windows.GetFileInformationByHandle(now, &b) != nil {
		return false
	}
	return a.VolumeSerialNumber == b.VolumeSerialNumber && a.FileIndexHigh == b.FileIndexHigh && a.FileIndexLow == b.FileIndexLow
}

// record is one FILE_NOTIFY_INFORMATION: an action and a path below the root.
type record struct {
	action uint32
	name   string
}

// decode reads the records of one completed read. It is not ok if there are
// none (Windows had more changes than it could keep) or they do not add up.
func decode(data []byte) (records []record, ok bool) {
	// NextEntryOffset, Action, FileNameLength (in bytes), then the name.
	const header = 12
	for {
		if len(data) < header {
			return nil, false
		}
		next := int(binary.LittleEndian.Uint32(data))
		length := int(binary.LittleEndian.Uint32(data[8:]))
		if length <= 0 || length%2 != 0 || length > len(data)-header {
			return nil, false
		}
		name := make([]uint16, length/2)
		for i := range name {
			name[i] = binary.LittleEndian.Uint16(data[header+2*i:])
		}
		records = append(records, record{binary.LittleEndian.Uint32(data[4:]), windows.UTF16ToString(name)})
		if next == 0 {
			return records, true
		}
		if next < header+length || next > len(data) {
			return nil, false
		}
		data = data[next:]
	}
}

// longName replaces the 8.3 names that Windows may report in rel, a path below
// root, by the real ones. It is not ok if that cannot be done for certain,
// which is always so for something gone: its short name may stand for another
// entry by now.
func longName(root, rel string, gone bool) (string, bool) {
	parts := strings.Split(rel, `\`)
	for i, part := range parts {
		if !looksShort(part) {
			continue
		}
		if gone {
			return "", false
		}
		full, err := expand(filepath.Join(root, filepath.Join(parts[:i+1]...)))
		if err != nil {
			return "", false
		}
		parts[i] = filepath.Base(full)
	}
	return strings.Join(parts, `\`), true
}

// looksShort reports whether name has the form of a short name that Windows
// makes: upper case without spaces, at most eight characters ending in "~" and
// a number, and an extension of at most three. Windows reports such a name in
// upper case even if a program used it in lower case.
func looksShort(name string) bool {
	// Only a to z: NTFS upper-cases those for certain.
	if strings.ContainsFunc(name, func(r rune) bool { return r == ' ' || r >= 'a' && r <= 'z' }) {
		return false
	}
	base, ext, _ := strings.Cut(name, ".")
	i := strings.LastIndexByte(base, '~')
	return i >= 0 && i+1 < len(base) && strings.Trim(base[i+1:], "0123456789") == "" &&
		utf8.RuneCountInString(base) <= 8 && utf8.RuneCountInString(ext) <= 3 && !strings.Contains(ext, ".")
}

func expand(path string) (string, error) {
	in, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return "", err
	}
	out := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(in, &out[0], uint32(len(out)))
	if err != nil {
		return "", err
	}
	if n >= uint32(len(out)) {
		return "", errors.New("the long path is too long")
	}
	return windows.UTF16ToString(out[:n]), nil
}
