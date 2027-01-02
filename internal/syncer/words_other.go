//go:build !windows

package syncer

// Texts that name parts of the system; words_windows.go has the Windows ones.
const textUnlinked = "not linked yet: run `cloudferry link`"

func textLinkAgain(string) string { return "cloudferry link" }
