package engine

import (
	"runtime"
	"testing"
)

// The Linux texts do not change; Windows has no "cloudferry" on the PATH.
func TestShortcutRemediesOfWindowsAndLinux(t *testing.T) {
	const exe = `& "$env:LOCALAPPDATA\Programs\CloudFerry\cloudferry.exe"`
	pair := `give the pair a new name in the config file and run "cloudferry link" with that name (this deletes nothing), then restart CloudFerry`
	either := `a is a shortcut of Windows that the first sync of this folder did not leave out: switch the folder off and on again; a pair without folder switches needs a new name in the config file and "cloudferry link" with that name`
	if runtime.GOOS == "windows" {
		pair = "give the pair a new name in the config file, then type in PowerShell: " + exe + " link <the new name> (this deletes nothing). " +
			"Then type: " + exe + " service stop, and open CloudFerry"
		either = "a is a shortcut of Windows that the first sync of this folder did not leave out: switch the folder off and on again; " +
			"a pair without folder switches needs a new name in the config file, then type in PowerShell: " + exe + " link <the new name>"
	}
	if RemedyPair != pair {
		t.Errorf("%q, want %q", RemedyPair, pair)
	}
	err := &InnerMountError{Mounts: []string{"a"}, Later: []string{"a"}}
	if want := ErrInnerMount.Error() + ": a (" + either + ")"; err.Error() != want {
		t.Errorf("%q, want %q", err.Error(), want)
	}
}
