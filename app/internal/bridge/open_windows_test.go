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

	"github.com/ArkanArsalan/CloudFerry/api"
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
		doc:       doc,
		photo:     photo,
		dir:       dir + `\`,
		dir + `\`: dir + `\`,
	} {
		c := &calls{}
		if err := c.opener().open(target); err != nil || len(c.opened) != 1 || c.opened[0] != want || len(c.revealed) != 0 {
			t.Errorf("%s: opened %q, shown %q, error %v", target, c.opened, c.revealed, err)
		}
	}
}

// Every address the app opens today: the project and help pages, the cloud
// web pages, a release page and rclone's page of a browser sign-in.
func TestWindowsOpenTakesEveryAddressOfTheApp(t *testing.T) {
	for _, address := range []string{
		ProjectURL,
		api.GoogleKeyGuideURL,
		"https://www.icloud.com/iclouddrive/",
		"https://onedrive.live.com/",
		"https://drive.google.com/",
		"https://github.com/ArkanArsalan/CloudFerry/releases",
		"https://github.com/ArkanArsalan/CloudFerry/releases/tag/v1.2.0-rc1",
		"http://127.0.0.1:53682/auth?state=Ab_c-9",
	} {
		c := &calls{}
		if err := c.opener().open(address); err != nil || len(c.opened) != 1 || c.opened[0] != address {
			t.Errorf("%s: opened %q, error %v", address, c.opened, err)
		}
	}
}

// A click in the app never runs what came from the cloud: the file is shown.
func TestWindowsOpenShowsEverythingElseInItsFolder(t *testing.T) {
	for _, name := range []string{
		"a.exe", "a.BAT", "a.cmd", "a.com", "a.scr", "a.ps1", "a.vbs", "a.vbe", "a.js", "a.jse", "a.wsf", "a.hta",
		"a.msi", "a.msix", "a.lnk", "a.url", "a.pif", "a.reg", "a.cpl", "a.msc", "a.jar", "a.py", "a.pyw", "a.ahk",
		"a.application", "a.appref-ms", "a.settingcontent-ms", "a.iso", "a.docm", "a.xlsm", "a.XLSB", "a.pptm", "a.pdf.exe", "README", "a.unknown",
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
		`https://example.com/a"b`, "https://example.com/a b", `https://example.com\a`, "https://example.com/a\tb", "https://example.com/a\nb",
		"https://example.com/a\x7f", "http://127.0.0.1:53682/auth?state=a b", `http://127.0.0.1:53682/auth?state=a"`, "http://127.0.0.1:53682/", "http://127.0.0.1:1/auth?state=a",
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

// Everyday types that run nothing open as documents.
func TestWindowsOpenOpensEverydayDocuments(t *testing.T) {
	for _, ext := range strings.Fields("eml msg ics vcf ppsx odg tsv psd ai dng cr2 cr3 nef arw 3gp m4b jfif srt vsdx html svg doc xls") {
		path := touch(t, "a."+ext)
		c := &calls{}
		if err := c.opener().open(path); err != nil || len(c.opened) != 1 {
			t.Errorf(".%s: opened %q, shown %q, error %v", ext, c.opened, c.revealed, err)
		}
	}
}

// The real call, for a type that no program opens: Windows says so and asks
// nothing, the app then shows the file.
func TestWindowsShellOpenReportsATypeWithoutProgram(t *testing.T) {
	// SHELLEXECUTEINFOW on 64-bit Windows.
	if got := unsafe.Sizeof(shellExecuteInfo{}); got != 112 {
		t.Fatalf("size %d", got)
	}
	err := shellOpen(touch(t, "a.cloudferry-test"))
	if !errors.Is(err, windows.ERROR_NO_ASSOCIATION) {
		t.Errorf("error = %v", err)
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
