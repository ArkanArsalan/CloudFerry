package bridge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// calls records what an opener would hand to Windows.
type calls struct {
	opened, revealed []string
	openErr          error
}

func (c *calls) opener() opener {
	return opener{
		run:    func(s string) error { c.opened = append(c.opened, s); return c.openErr },
		reveal: func(s string) error { c.revealed = append(c.revealed, s); return nil },
	}
}

func touch(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWindowsOpenHandsDocumentsFoldersAndWebPagesToWindows(t *testing.T) {
	doc, photo, dir := touch(t, "Report 2026, final.pdf"), touch(t, "IMG.HEIC"), t.TempDir()
	for target, want := range map[string]string{
		doc:                                   doc,
		photo:                                 photo,
		dir:                                   dir + `\`,
		dir + `\`:                             dir + `\`,
		"https://www.icloud.com/iclouddrive/": "https://www.icloud.com/iclouddrive/",
	} {
		c := &calls{}
		if err := c.opener().open(target); err != nil || len(c.opened) != 1 || c.opened[0] != want || len(c.revealed) != 0 {
			t.Errorf("%s: opened %q, shown %q, error %v", target, c.opened, c.revealed, err)
		}
	}
}

// A click in the app never runs what came from the cloud: the file is shown.
func TestWindowsOpenShowsEverythingElseInItsFolder(t *testing.T) {
	for _, name := range []string{
		"a.exe", "a.BAT", "a.cmd", "a.com", "a.scr", "a.ps1", "a.vbs", "a.vbe", "a.js", "a.jse", "a.wsf", "a.hta",
		"a.msi", "a.msix", "a.lnk", "a.url", "a.pif", "a.reg", "a.cpl", "a.msc", "a.jar", "a.py", "a.pyw", "a.ahk",
		"a.application", "a.appref-ms", "a.settingcontent-ms", "a.iso", "a.docm", "a.pdf.exe", "README", "a.unknown",
	} {
		path := touch(t, name)
		c := &calls{}
		if err := c.opener().open(path); err != nil || len(c.opened) != 0 || len(c.revealed) != 1 || c.revealed[0] != path {
			t.Errorf("%s: opened %q, shown %q, error %v", name, c.opened, c.revealed, err)
		}
	}
}

// Windows drops dots at the end of a name: "a.exe." is a.exe.
func TestWindowsOpenIsNotFooledByADotAtTheEnd(t *testing.T) {
	path := touch(t, "a.exe")
	c := &calls{}
	if err := c.opener().open(path + "."); err != nil || len(c.opened) != 0 {
		t.Errorf("opened %q, error %v", c.opened, err)
	}
}

func TestWindowsOpenRefusesEverythingThatIsNotALocalPathOrHTTPS(t *testing.T) {
	doc := touch(t, "a.txt")
	share := `\\localhost\` + doc[:1] + `$` + doc[2:] // the same file through the network
	for _, target := range []string{
		"", "a.txt", `..\a.txt`, doc[2:], share, `\\?\` + doc, doc + ":stream.txt", doc + "\x00", filepath.Join(t.TempDir(), "none.txt"),
		"http://example.com/", "file:///C:/Windows/System32/calc.exe", "https://", "ms-settings:", "HTTPS:calc.exe",
	} {
		c := &calls{}
		if err := c.opener().open(target); err == nil || len(c.opened) != 0 || len(c.revealed) != 0 {
			t.Errorf("%q: opened %q, shown %q, error %v", target, c.opened, c.revealed, err)
		}
	}
}

func TestWindowsOpenShowsADocumentThatNoProgramOpens(t *testing.T) {
	path := touch(t, "a.toml")
	c := &calls{openErr: windows.ERROR_NO_ASSOCIATION}
	if err := c.opener().open(path); err != nil || len(c.revealed) != 1 {
		t.Errorf("shown %q, error %v", c.revealed, err)
	}
	c = &calls{openErr: syscall.ERROR_ACCESS_DENIED}
	if err := c.opener().open(path); !errors.Is(err, syscall.ERROR_ACCESS_DENIED) || len(c.revealed) != 0 {
		t.Errorf("shown %q, error %v", c.revealed, err)
	}
}

// Windows' own list of dangerous types must hold nothing that a click opens.
// The log says which programs that list misses, and why it is not enough.
func TestWindowsNoDocumentIsDangerous(t *testing.T) {
	proc := windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocIsDangerous")
	dangerous := func(ext string) bool {
		p, err := windows.UTF16PtrFromString(ext)
		if err != nil {
			t.Fatal(err)
		}
		r, _, _ := proc.Call(uintptr(unsafe.Pointer(p)))
		return r != 0
	}
	if !dangerous(".exe") {
		t.Fatal("AssocIsDangerous does not work: .exe is not dangerous")
	}
	for ext := range documents {
		if dangerous(ext) {
			t.Errorf("%s is opened by a click, and Windows calls it dangerous", ext)
		}
	}
	for _, ext := range []string{".bat", ".ps1", ".vbs", ".js", ".lnk", ".url", ".msi", ".msix", ".jar", ".py", ".pyw", ".application", ".appref-ms", ".settingcontent-ms"} {
		t.Logf("AssocIsDangerous(%s) = %v", ext, dangerous(ext))
	}
}

// explorerWindow finds the File Explorer window of a folder, 0 if none shows.
func explorerWindow(folder string) windows.HWND {
	var found windows.HWND
	cb := windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		var class, title [260]uint16
		_, _ = windows.GetClassName(h, &class[0], int32(len(class)))
		p, _, _ := windows.NewLazySystemDLL("user32.dll").NewProc("GetWindowTextW").Call(uintptr(h), uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
		if p != 0 && windows.UTF16ToString(class[:]) == "CabinetWClass" && windows.IsWindowVisible(h) &&
			strings.Contains(windows.UTF16ToString(title[:]), folder) {
			found = h
		}
		return 1
	})
	_ = windows.EnumWindows(cb, nil)
	return found
}

// The real calls: a program from the cloud that is "opened" does not run, and
// File Explorer shows its folder.
func TestWindowsOpenRunsNoProgramForReal(t *testing.T) {
	dir, err := os.MkdirTemp("", "cfopen")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	marker := filepath.Join(dir, "ran")
	script := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	bat := `echo x> "` + marker + `"` + "\r\n"
	vbs := `CreateObject("Scripting.FileSystemObject").CreateTextFile("` + marker + `").Close` + "\r\n"
	programs := []string{script("a.bat", bat), script("a.cmd", bat), script("a.vbs", vbs)}

	for _, p := range programs {
		if err := openTarget(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	var w windows.HWND
	for range 100 {
		if w = explorerWindow(filepath.Base(dir)); w != 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if w == 0 {
		t.Error("no File Explorer window shows the folder")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("a program ran (%v)", err)
	}
	// The control: the same script, run on purpose, leaves its mark.
	if err := shellOpen(programs[0]); err != nil {
		t.Fatal(err)
	}
	ran := false
	for range 100 {
		if _, err := os.Stat(marker); err == nil {
			ran = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ran {
		t.Error("the control script did not run, so this test proves nothing")
	}
	if w != 0 {
		const wmClose = 0x10
		_, _, _ = windows.NewLazySystemDLL("user32.dll").NewProc("PostMessageW").Call(uintptr(w), wmClose, 0, 0)
	}
}
