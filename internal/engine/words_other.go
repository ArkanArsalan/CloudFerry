//go:build !windows

package engine

// Texts that name parts of the system; words_windows.go has the Windows ones.
const (
	RemedyPair   = `give the pair a new name in the config file and run "cloudferry link" with that name (this deletes nothing), then restart CloudFerry`
	remedyEither = `switch the folder off and on again; a pair without folder switches needs a new name in the config file and "cloudferry link" with that name`
)
