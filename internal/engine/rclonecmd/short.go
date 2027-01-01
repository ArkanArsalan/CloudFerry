package rclonecmd

// Windows opens an item by its long name and by the short (8.3) name it made for
// it, such as MYMUSI~1 for "My Music".

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// shortShape is the shape of a short name that Windows makes: up to six
// characters, "~", a number, and up to three more after a full stop. The
// characters can include a "~" of the long name.
const shortShape = `([^/. ]{0,6})~([0-9]{1,6})(\.[^/. ]{0,3})?`

// shortNameRe matches a name of that shape, shortPath a path with one in it.
var (
	shortNameRe = regexp.MustCompile(`^` + shortShape + `$`)
	shortPath   = regexp.MustCompile(`(^|/)` + shortShape + `(/|$)`)
)

// shortOf reports whether short can be the 8.3 name Windows gives long. NTFS
// takes the first six characters without spaces and full stops and the first
// three after the last full stop; after four such names, two characters and
// four hex digits of a hash stand before the "~". A name that fits 8.3 already
// gets no short name.
func shortOf(short, long string) bool {
	m := shortNameRe.FindStringSubmatch(engine.FoldName(short))
	if m == nil || len([]rune(m[1]))+len(m[2])+1 > 8 || fits83(long) {
		return false
	}
	clean := strings.NewReplacer(" ", "", "+", "_", ",", "_", ";", "_", "=", "_", "[", "_", "]", "_")
	stem := strings.TrimLeft(clean.Replace(engine.FoldName(long)), ".")
	ext := ""
	if i := strings.LastIndex(stem, "."); i >= 0 {
		stem, ext = stem[:i], "."+first(stem[i+1:], 3)
	}
	stem = strings.ReplaceAll(stem, ".", "")
	prefix := m[1]
	if m[3] != ext {
		return false
	}
	if prefix == first(stem, 6) {
		return true
	}
	start, hash := first(stem, 2), strings.TrimPrefix(prefix, first(stem, 2))
	_, err := strconv.ParseUint(hash, 16, 16)
	return strings.HasPrefix(prefix, start) && len(hash) == 4 && err == nil
}

// fits83 reports whether name is a valid 8.3 name as it is.
func fits83(name string) bool {
	stem, ext, _ := strings.Cut(name, ".")
	return stem != "" && len([]rune(stem)) <= 8 && len([]rune(ext)) <= 3 && !strings.ContainsAny(name, " +,;=[]") && !strings.Contains(ext, ".")
}

// first is the first n characters of s.
func first(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
