package engine

import "testing"

func TestDiskName(t *testing.T) {
	for in, want := range map[string]string{
		"a.txt":        "a.txt",
		"Ärger ß.docx": "Ärger ß.docx",
		`a<b>c:d"e`:    "a＜b＞c：d＂e",
		`f?g*h|i\j`:    "f？g＊h｜i＼j",
		"space ":       "space␠",
		"dot.":         "dot．",
		"...":          "..．",
		"a／b":          "a／b",  // a slash in a cloud name
		"a？b":          "a‛？b", // a full-width character of its own
		"ctl\u2401x":   "ctl\u2401x",
		"．":            "．", // "." as a cloud name: no disk can hold it
	} {
		if got := DiskName(in); got != want {
			t.Errorf("DiskName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFoldName(t *testing.T) {
	for _, p := range [][2]string{{"a.txt", "A.TXT"}, {"Résumé", "RÉSUMÉ"}, {"σ", "Σ"}} {
		if FoldName(p[0]) != FoldName(p[1]) {
			t.Errorf("%q and %q should be one name", p[0], p[1])
		}
	}
	for _, p := range [][2]string{{"ß", "SS"}, {"é", "e\u0301"}, {"a", "b"}, {"𐐨", "𐐀"}} {
		if FoldName(p[0]) == FoldName(p[1]) {
			t.Errorf("%q and %q should be two names", p[0], p[1])
		}
	}
}
