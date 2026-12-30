package windows

import (
	"errors"
	"fmt"
	"runtime"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	shell32             = windows.NewLazySystemDLL("shell32.dll")
	procShellNotifyIcon = shell32.NewProc("Shell_NotifyIconW")
	procFindWindow      = user32.NewProc("FindWindowW")
	procCreateWindowEx  = user32.NewProc("CreateWindowExW")
	procDestroyWindow   = user32.NewProc("DestroyWindow")
	procLoadIcon        = user32.NewProc("LoadIconW")
	procPeekMessage     = user32.NewProc("PeekMessageW")
	procDispatchMessage = user32.NewProc("DispatchMessageW")
)

const (
	nimAdd, nimDelete         = 0, 2
	nifIcon, nifTip, nifInfo  = 0x02, 0x04, 0x10
	niifInfo, niifWarning     = 1, 2
	idiApplication            = 32512
	pmRemove                  = 1
	notifyLimit               = 5 * time.Second
	notifyStay, notifyPumpNap = 10 * time.Second, 50 * time.Millisecond
)

// notifyIconData is NOTIFYICONDATAW.
type notifyIconData struct {
	cbSize                        uint32
	hWnd                          windows.HWND
	uID, uFlags, uCallbackMessage uint32
	hIcon                         windows.Handle
	szTip                         [128]uint16
	dwState, dwStateMask          uint32
	szInfo                        [256]uint16
	uVersion                      uint32
	szInfoTitle                   [64]uint16
	dwInfoFlags                   uint32
	guidItem                      windows.GUID
	hBalloonIcon                  windows.Handle
}

// winMsg is MSG.
type winMsg struct {
	hwnd           windows.HWND
	message        uint32
	wParam, lParam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

// Notifier shows a Windows notification from a tray icon that exists only for
// it. The zero value is ready; the fields are for tests.
type Notifier struct {
	tray        string        // window class of the taskbar; "": Shell_TrayWnd
	limit, stay time.Duration // zero: 5 s for an answer, 10 s on screen
	show        func(d *notifyIconData, tray string, ready chan<- error)
}

var _ platform.Notifier = Notifier{}

// fill writes s and its NUL into dst, cut at a whole character.
func fill(dst []uint16, s string) {
	n := 0
	for _, r := range s {
		if r == 0 {
			r = ' '
		}
		if n+utf16.RuneLen(r) >= len(dst) {
			break
		}
		n += len(utf16.AppendRune(dst[n:n], r))
	}
	dst[n] = 0
}

func balloon(title, body string, urgency platform.Urgency) *notifyIconData {
	d := &notifyIconData{uID: 1, uFlags: nifIcon | nifTip | nifInfo, dwInfoFlags: niifInfo}
	d.cbSize = uint32(unsafe.Sizeof(*d))
	if urgency == platform.UrgencyCritical {
		d.dwInfoFlags = niifWarning
	}
	if body == "" { // Windows shows nothing for an empty text
		body = title
	}
	fill(d.szTip[:], "CloudFerry")
	fill(d.szInfoTitle[:], title)
	fill(d.szInfo[:], body)
	return d
}

// Notify implements platform.Notifier. Without a taskbar, or one that does not
// answer, it is an error; the icon is removed some seconds later.
func (n Notifier) Notify(title, body string, urgency platform.Urgency) error {
	tray, limit, show := n.tray, n.limit, n.show
	if tray == "" {
		tray = "Shell_TrayWnd"
	}
	if limit == 0 {
		limit = notifyLimit
	}
	if show == nil {
		stay := n.stay
		if stay == 0 {
			stay = notifyStay
		}
		show = func(d *notifyIconData, tray string, ready chan<- error) { showBalloon(d, tray, stay, ready) }
	}
	ready := make(chan error, 1)
	go show(balloon(title, body, urgency), tray, ready)
	select {
	case err := <-ready:
		return err
	case <-time.After(limit):
		return fmt.Errorf("the taskbar did not answer within %v", limit)
	}
}

// showBalloon reports on ready whether the notification was handed over, then
// keeps its icon for stay and removes it.
func showBalloon(d *notifyIconData, tray string, stay time.Duration, ready chan<- error) {
	// A window belongs to its thread. Never unlocked: the thread ends with this.
	runtime.LockOSThread()
	trayClass, err := windows.UTF16PtrFromString(tray)
	if err != nil {
		ready <- err
		return
	}
	if r, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(trayClass)), 0); r == 0 {
		ready <- errors.New("there is no taskbar to show a notification on")
		return
	}
	// A window of a class that Windows has, never shown: the icon needs one.
	class, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	if hwnd == 0 {
		ready <- fmt.Errorf("cannot create the notification window: %w", err)
		return
	}
	defer procDestroyWindow.Call(hwnd)
	d.hWnd = windows.HWND(hwnd)
	icon, _, _ := procLoadIcon.Call(0, idiApplication)
	d.hIcon = windows.Handle(icon)
	if r, _, _ := procShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(d))); r == 0 {
		ready <- errors.New("the taskbar did not take the notification")
		return
	}
	defer procShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(d)))
	ready <- nil
	// Answer messages meanwhile: a window that does not holds up broadcasts.
	var m winMsg
	for end := time.Now().Add(stay); time.Now().Before(end); time.Sleep(notifyPumpNap) {
		for {
			if r, _, _ := procPeekMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, pmRemove); r == 0 {
				break
			}
			_, _, _ = procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
}
