//go:build windows && explorer

package windows

// The right-click menu as File Explorer builds it, read through the shell's own
// IContextMenu. Only for the CI-only tests (build tag "explorer"): they write
// to the real classes of the current user.

import (
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	menuShell32 = windows.NewLazySystemDLL("shell32.dll")
	menuUser32  = windows.NewLazySystemDLL("user32.dll")

	procSHParseDisplayName = shell32.NewProc("SHParseDisplayName")
	procSHBindToParent     = shell32.NewProc("SHBindToParent")
	procSHGetDesktopFolder = shell32.NewProc("SHGetDesktopFolder")
	procCreatePopupMenu    = menuUser32.NewProc("CreatePopupMenu")
	procDestroyMenu        = menuUser32.NewProc("DestroyMenu")
	procGetMenuItemCount   = menuUser32.NewProc("GetMenuItemCount")
	procGetMenuString      = menuUser32.NewProc("GetMenuStringW")
	procGetSubMenu         = menuUser32.NewProc("GetSubMenu")
	procGetMenuItemID      = menuUser32.NewProc("GetMenuItemID")

	iidShellFolder  = windows.GUID{Data1: 0x000214E6, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidContextMenu  = windows.GUID{Data1: 0x000214E4, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidContextMenu2 = windows.GUID{Data1: 0x000214F4, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

const firstID = 1

type comObject struct{ vtbl *[32]uintptr }

// call runs method n of the object's table and fails the test on an error.
func (o *comObject) call(t *testing.T, n int, args ...uintptr) {
	t.Helper()
	hr, _, _ := syscall.SyscallN(o.vtbl[n], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(hr) < 0 {
		t.Fatalf("COM method %d: %#x", n, uint32(hr))
	}
}

func (o *comObject) release() {
	syscall.SyscallN(o.vtbl[2], uintptr(unsafe.Pointer(o)))
}

// comThread keeps the test on one thread with COM set up.
func comThread(t *testing.T) {
	t.Helper()
	runtime.LockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CoUninitialize(); runtime.UnlockOSThread() })
}

func pidlOf(t *testing.T, path string) unsafe.Pointer {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	var pidl unsafe.Pointer
	hr, _, _ := procSHParseDisplayName.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&pidl)), 0, 0)
	if int32(hr) < 0 {
		t.Fatalf("SHParseDisplayName(%q): %#x", path, uint32(hr))
	}
	t.Cleanup(func() { windows.CoTaskMemFree(pidl) })
	return pidl
}

// itemsMenu is the context menu of items of one folder, as for a selection.
func itemsMenu(t *testing.T, paths ...string) *comObject {
	t.Helper()
	var folder *comObject
	var children []unsafe.Pointer
	for _, p := range paths {
		var f *comObject
		var child unsafe.Pointer
		hr, _, _ := procSHBindToParent.Call(uintptr(pidlOf(t, p)), uintptr(unsafe.Pointer(&iidShellFolder)),
			uintptr(unsafe.Pointer(&f)), uintptr(unsafe.Pointer(&child)))
		if int32(hr) < 0 {
			t.Fatalf("SHBindToParent(%q): %#x", p, uint32(hr))
		}
		if folder == nil {
			folder = f
		} else {
			f.release()
		}
		children = append(children, child)
	}
	defer folder.release()
	var menu *comObject
	// GetUIObjectOf
	folder.call(t, 10, 0, uintptr(len(children)), uintptr(unsafe.Pointer(&children[0])),
		uintptr(unsafe.Pointer(&iidContextMenu)), 0, uintptr(unsafe.Pointer(&menu)))
	return menu
}

// backgroundMenu is the context menu of the empty space in a folder.
func backgroundMenu(t *testing.T, dir string) *comObject {
	t.Helper()
	var desktop, folder, menu *comObject
	hr, _, _ := procSHGetDesktopFolder.Call(uintptr(unsafe.Pointer(&desktop)))
	if int32(hr) < 0 {
		t.Fatalf("SHGetDesktopFolder: %#x", uint32(hr))
	}
	defer desktop.release()
	// BindToObject, then CreateViewObject
	desktop.call(t, 5, uintptr(pidlOf(t, dir)), 0, uintptr(unsafe.Pointer(&iidShellFolder)), uintptr(unsafe.Pointer(&folder)))
	defer folder.release()
	folder.call(t, 8, 0, uintptr(unsafe.Pointer(&iidContextMenu)), uintptr(unsafe.Pointer(&menu)))
	return menu
}

type entry struct {
	text string
	id   uintptr
	sub  []entry
}

// read builds the menu and returns its entries, submenus filled as when opened.
func read(t *testing.T, cm *comObject) []entry {
	t.Helper()
	menu, _, _ := procCreatePopupMenu.Call()
	t.Cleanup(func() { procDestroyMenu.Call(menu) })
	const cmfNormal, cmfExplore = 0, 4
	cm.call(t, 3, menu, 0, firstID, 0x7FFF, cmfNormal|cmfExplore) // QueryContextMenu
	var cm2 *comObject
	cm.call(t, 0, uintptr(unsafe.Pointer(&iidContextMenu2)), uintptr(unsafe.Pointer(&cm2)))
	t.Cleanup(cm2.release)
	return entries(cm2, menu)
}

func entries(cm2 *comObject, menu uintptr) []entry {
	n, _, _ := procGetMenuItemCount.Call(menu)
	var out []entry
	for i := uintptr(0); i < n; i++ {
		var buf [512]uint16
		const byPosition = 0x400
		procGetMenuString.Call(menu, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), byPosition)
		e := entry{text: strings.ReplaceAll(windows.UTF16ToString(buf[:]), "&&", "\x00")}
		e.text = strings.ReplaceAll(strings.ReplaceAll(e.text, "&", ""), "\x00", "&")
		e.id, _, _ = procGetMenuItemID.Call(menu, i)
		if sub, _, _ := procGetSubMenu.Call(menu, i); sub != 0 {
			const wmInitMenuPopup = 0x117
			syscall.SyscallN(cm2.vtbl[6], uintptr(unsafe.Pointer(cm2)), wmInitMenuPopup, sub, i) // HandleMenuMsg
			e.sub = entries(cm2, sub)
		}
		out = append(out, e)
	}
	return out
}

// invoke chooses the entry with this menu id.
func invoke(t *testing.T, cm *comObject, id uintptr) {
	t.Helper()
	info := struct {
		size, mask      uint32
		hwnd            uintptr
		verb            uintptr
		parameters, dir uintptr
		show            int32
		hotKey          uint32
		icon            uintptr
	}{verb: id - firstID, show: 1}
	info.size = uint32(unsafe.Sizeof(info))
	const seeMaskNoAsync = 0x100
	info.mask = seeMaskNoAsync
	cm.call(t, 4, uintptr(unsafe.Pointer(&info))) // InvokeCommand
}
