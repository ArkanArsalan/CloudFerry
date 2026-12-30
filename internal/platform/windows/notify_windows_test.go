package windows

import (
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

func TestNotifyStructSize(t *testing.T) {
	if got := unsafe.Sizeof(notifyIconData{}); got != 976 {
		t.Fatalf("NOTIFYICONDATAW is %d bytes, want 976", got)
	}
}

func TestNotifyTextCut(t *testing.T) {
	text := func(b []uint16) string {
		n := 0
		for n < len(b) && b[n] != 0 {
			n++
		}
		if n == len(b) {
			t.Fatalf("no NUL at the end of %d units", len(b))
		}
		return string(utf16.Decode(b[:n]))
	}
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"abc", "abc"},
		{"abcdefg", "abcdefg"},
		{"abcdefgh", "abcdefg"},
		{"abcdef😀", "abcdef"}, // two units, one place left
		{"abcde😀x", "abcde😀"},
		{"ééééééééé", "ééééééé"},
		{"a\x00b", "a b"},
	} {
		var dst [8]uint16
		fill(dst[:], c.in)
		if got := text(dst[:]); got != c.want {
			t.Errorf("%q cut to %q, want %q", c.in, got, c.want)
		}
	}
	d := balloon(strings.Repeat("t", 100), strings.Repeat("b", 300), platform.UrgencyCritical)
	if len(text(d.szInfoTitle[:])) != 63 || len(text(d.szInfo[:])) != 255 || d.dwInfoFlags&0xf != niifWarning {
		t.Fatalf("title %d, body %d, flags %#x", len(text(d.szInfoTitle[:])), len(text(d.szInfo[:])), d.dwInfoFlags)
	}
	// Windows shows nothing for an empty body.
	if d := balloon("only a title", "", platform.UrgencyNormal); text(d.szInfo[:]) != "only a title" || d.dwInfoFlags&0xf != niifInfo {
		t.Fatalf("empty body: %q, flags %#x", text(d.szInfo[:]), d.dwInfoFlags)
	}
}

func TestNotifyWithoutTaskbar(t *testing.T) {
	start := time.Now()
	err := Notifier{tray: "CloudFerryNoSuchTaskbar"}.Notify("t", "b", platform.UrgencyNormal)
	if err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("after %v: %v", time.Since(start), err)
	}
}

func TestNotifyTaskbarThatDoesNotAnswer(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	n := Notifier{limit: 100 * time.Millisecond, show: func(*notifyIconData, string, chan<- error) { <-release }}
	start := time.Now()
	if err := n.Notify("t", "b", platform.UrgencyLow); err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("after %v: %v", time.Since(start), err)
	}
}

// The real call. Where there is a taskbar the notification must be handed
// over; without one it is an error. It answers in time either way.
func TestNotifyReal(t *testing.T) {
	class, err := windows.UTF16PtrFromString("Shell_TrayWnd")
	if err != nil {
		t.Fatal(err)
	}
	taskbar, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(class)), 0)
	start := time.Now()
	err = Notifier{stay: 200 * time.Millisecond}.Notify("CloudFerry test", "nothing to do", platform.UrgencyNormal)
	if d := time.Since(start); d > 6*time.Second {
		t.Fatalf("Notify took %v", d)
	}
	t.Logf("real notification: taskbar %v, %v", taskbar != 0, err)
	if (taskbar != 0) != (err == nil) {
		t.Fatalf("taskbar %v, Notify: %v", taskbar != 0, err)
	}
	time.Sleep(500 * time.Millisecond) // the icon is removed before the test process ends
}
