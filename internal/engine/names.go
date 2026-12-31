package engine

import (
	"strings"
	"unicode"
)

// Windows takes two names that differ only in capital letters for one, and
// cannot hold some characters that a cloud can (FR-46, D-080 b). The rules
// below say how a cloud name looks on such a disk.

// CaseBlind says that names that differ only in capital letters are one name
// here: the system is Windows. A test may set it to try the rules elsewhere.
var CaseBlind = false

// upper is the upper case of one character as the file system compares names.
var upper = unicode.ToUpper

// The words of a stop for two names that this system cannot keep apart. The
// stop starts with SameName; what to do is followed by CarriesOn after a run,
// or by ThenTryAgain for something the user started. The app knows such a stop
// by how CarriesOn ends.
const (
	SameName     = "two items with the same name, apart from capital letters"
	CarriesOn    = " CloudFerry then carries on by itself. Until then it stays stopped."
	ThenTryAgain = " then try again."
)

// FoldName is name as Windows compares it: two names with the same result are
// one name there. NTFS upper-cases every 16-bit unit on its own: ß is not SS,
// accents are not composed or split, and characters beyond U+FFFF keep their
// case.
func FoldName(name string) string {
	return strings.Map(func(r rune) rune {
		if r > 0xFFFF {
			return r
		}
		return upper(r)
	}, name)
}

// DiskName is the name rclone gives an item on a Windows disk for name, the
// name (one part of a path) as rclone lists it in the cloud. It follows rclone
// 1.75.2: a character Windows cannot hold becomes a look-alike, and a real
// look-alike is marked with ‛.
func DiskName(name string) string { return windowsName(plainName(name)) }

const (
	quoteRune  = '‛'
	symbolZero = '␀' // the first of the pictures of control characters
	fullOffset = 0xFEE0
	reserved   = `*<>?:|"\`
)

// plainName undoes the way rclone writes a name it lists.
func plainName(s string) string {
	switch s {
	case "．":
		return "."
	case "．．":
		return ".."
	case "‛．":
		return "．"
	case "‛．‛．":
		return "．．"
	}
	var b strings.Builder
	quoted := false
	for _, r := range s {
		special := r == quoteRune || r == '／' || r == '␡' || (r >= symbolZero && r <= symbolZero+0x1F)
		switch {
		case quoted:
			if !special {
				b.WriteRune(quoteRune)
			}
			b.WriteRune(r)
			quoted = false
		case r == quoteRune:
			quoted = true
		case r == '／':
			b.WriteByte('/')
		case r == '␡':
			b.WriteByte(0x7F)
		case r >= symbolZero && r <= symbolZero+0x1F:
			b.WriteRune(r - symbolZero)
		default:
			b.WriteRune(r)
		}
	}
	if quoted {
		b.WriteRune(quoteRune)
	}
	return b.String()
}

// windowsName is how rclone writes a name on a Windows disk.
func windowsName(s string) string {
	switch s {
	case ".":
		return "．"
	case "..":
		return "．．"
	case "．":
		return "‛．"
	case "．．":
		return "‛．‛．"
	}
	// Windows drops a space or a full stop at the end of a name.
	suffix := ""
	switch {
	case strings.HasSuffix(s, " "):
		s, suffix = strings.TrimSuffix(s, " "), "␠"
	case strings.HasSuffix(s, "␠"):
		s, suffix = strings.TrimSuffix(s, "␠"), "‛␠"
	case strings.HasSuffix(s, "."):
		s, suffix = strings.TrimSuffix(s, "."), "．"
	case strings.HasSuffix(s, "．"):
		s, suffix = strings.TrimSuffix(s, "．"), "‛．"
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == 0:
			b.WriteRune(symbolZero)
		case r == '/':
			b.WriteRune('／')
		case r < 0x20:
			b.WriteRune(symbolZero + r)
		case strings.ContainsRune(reserved, r):
			b.WriteRune(r + fullOffset)
		case r == quoteRune || r == '／' || (r >= symbolZero && r <= symbolZero+0x1F) ||
			strings.ContainsRune(reserved, r-fullOffset):
			b.WriteRune(quoteRune)
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String() + suffix
}
