package bridge

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"
)

// documents are the only files a click opens; every other file is shown in its
// folder. It lists what is allowed because what Windows runs on open has no
// end: every installed interpreter adds to it, and Windows' own
// AssocIsDangerous knows only part of it.
//
// Not everything here is harmless: .html and .svg run script in the browser,
// and old Office files (.doc .xls .ppt) may hold macros, behind Office's own
// warning. They open, as they do on Linux. Files made to hold macros (.docm
// .xlsm .xlsb .pptm) are not on the list.
var documents = func() map[string]bool {
	m := map[string]bool{}
	for _, ext := range strings.Fields(`
		.pdf .txt .md .log .csv .tsv .rtf .doc .docx .xls .xlsx .ppt .pptx .ppsx .odt .ods .odp .odg .vsdx .epub .pages .numbers
		.jpg .jpeg .jfif .png .gif .bmp .tif .tiff .webp .heic .heif .avif .svg .psd .ai .dng .cr2 .cr3 .nef .arw
		.mp3 .m4a .m4b .wav .flac .aac .ogg .opus .wma
		.mp4 .m4v .mov .avi .mkv .webm .wmv .3gp .srt
		.eml .msg .ics .vcf
		.htm .html .xml .json .toml .yaml .yml .ini .cfg .conf
		.zip .7z .rar`) {
		m[ext] = true
	}
	return m
}()

var errNotOpenable = errors.New("that cannot be opened")

// opener decides what Windows is asked to do with a target.
type opener struct {
	run    func(target string) error // the program Windows has for it
	reveal func(path string) error   // its folder, with it selected
}

// openTarget opens a folder, a document or an https address.
func openTarget(target string) error {
	return opener{run: shellOpen, reveal: shellReveal}.open(target)
}

func (o opener) open(target string) error {
	// rclone's page of a browser sign-in, on this computer: the one address
	// without TLS.
	if authURLRe.MatchString(target) {
		return o.run(target)
	}
	if strings.HasPrefix(target, "https://") {
		// No address of the app has these; in one they could change what Windows
		// does with it.
		odd := func(r rune) bool { return r == '"' || r == ' ' || r == '\\' || unicode.IsControl(r) }
		if u, err := url.Parse(target); err != nil || u.Host == "" || strings.ContainsFunc(target, odd) {
			return errNotOpenable
		}
		return o.run(target)
	}
	// An absolute path on a drive letter: no network path, no device, no other
	// kind of address, no stream inside a file.
	vol := filepath.VolumeName(target)
	if !filepath.IsAbs(target) || len(vol) != 2 || vol[1] != ':' || strings.ContainsAny(target[2:], ":\x00") {
		return errNotOpenable
	}
	path := filepath.Clean(target)
	fi, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("cannot open it: %w", err)
	}
	if fi.IsDir() {
		// With the backslash Windows takes it for a folder, never for a program
		// of the same name next to it.
		return o.run(strings.TrimSuffix(path, `\`) + `\`)
	}
	if !documents[strings.ToLower(filepath.Ext(path))] {
		return o.reveal(path)
	}
	// For a type without a program Windows mostly offers its "Open with" list
	// itself; where it only says that there is none, the file is shown.
	if err := o.run(path); !errors.Is(err, windows.ERROR_NO_ASSOCIATION) {
		return err
	}
	return o.reveal(path)
}

// shellExecuteInfo is SHELLEXECUTEINFOW.
type shellExecuteInfo struct {
	size       uint32
	mask       uint32
	hwnd       uintptr
	verb       *uint16
	file       *uint16
	parameters *uint16
	directory  *uint16
	show       int32
	instance   uintptr
	idList     uintptr
	class      *uint16
	keyClass   uintptr
	hotKey     uint32
	icon       uintptr
	process    uintptr
}

const (
	seeMaskNoAsync = 0x100 // done when it returns: this thread has no message loop
	seeMaskNoUI    = 0x400 // no error box of Windows: the app shows the error
)

// shellOpen asks Windows to open the target: no shell and no arguments.
func shellOpen(target string) error {
	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	info := shellExecuteInfo{mask: seeMaskNoAsync | seeMaskNoUI, verb: verb, file: file, show: windows.SW_SHOWNORMAL}
	info.size = uint32(unsafe.Sizeof(info))
	return withCOM(func() error {
		if ok, _, err := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
			return fmt.Errorf("cannot open it: %w", err)
		}
		return nil
	})
}

var (
	shell32                        = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteEx             = shell32.NewProc("ShellExecuteExW")
	procILCreateFromPath           = shell32.NewProc("ILCreateFromPathW")
	procILFree                     = shell32.NewProc("ILFree")
	procSHOpenFolderAndSelectItems = shell32.NewProc("SHOpenFolderAndSelectItems")
)

// shellReveal opens the folder that holds path in File Explorer, with path
// selected.
func shellReveal(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return withCOM(func() error {
		item, _, _ := procILCreateFromPath.Call(uintptr(unsafe.Pointer(p)))
		if item == 0 {
			return fmt.Errorf("cannot show %s in its folder", path)
		}
		defer procILFree.Call(item)
		// With no items given, the one item is opened in its parent and selected.
		if hr, _, _ := procSHOpenFolderAndSelectItems.Call(item, 0, 0, 0); int32(hr) < 0 {
			return fmt.Errorf("cannot show %s in its folder: error 0x%08x", path, uint32(hr))
		}
		return nil
	})
}

// withCOM runs f on a thread that has COM, which the shell needs.
func withCOM(f func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	// S_FALSE: the thread had COM already, and this call counts too.
	if err == nil || errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		defer windows.CoUninitialize()
	}
	return f()
}
