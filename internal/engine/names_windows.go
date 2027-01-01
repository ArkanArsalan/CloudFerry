package engine

import (
	"unicode"

	"golang.org/x/sys/windows"
)

var rtlUpcaseUnicodeChar = windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlUpcaseUnicodeChar")

func init() {
	CaseBlind = true
	// The table of the system, which NTFS writes to every volume it formats.
	upper = func(r rune) rune {
		if r < 0x80 {
			return unicode.ToUpper(r)
		}
		up, _, _ := rtlUpcaseUnicodeChar.Call(uintptr(r))
		return rune(uint16(up))
	}
}
