//go:build windows

package rclonecmd

import (
	"slices"
	"testing"
)

// Windows keeps the program's profile and temporary folders in its own
// variables, and takes no notice of capitals in a variable's name.
func TestWindowsBuildEnv(t *testing.T) {
	keep := []string{`Path=C:\bin`, `SystemRoot=C:\Windows`, `USERPROFILE=C:\Users\a`, `AppData=C:\Users\a\AppData\Roaming`,
		`LOCALAPPDATA=C:\Users\a\AppData\Local`, `TEMP=C:\t`, `tmp=C:\t`, `Home=C:\Users\a`, `XDG_CONFIG_HOME=C:\x`, `https_proxy=http://p:1`}
	drop := []string{`RCLONE_CONFIG=C:\other.conf`, `rclone_force=true`, `Rclone_Max_Delete=100`, `SECRET_OTHER=x`, `=C:=C:\w`}
	got := buildEnv(append(slices.Clone(keep), drop...))
	if !slices.Equal(got, keep) {
		t.Errorf("got  %q\nwant %q", got, keep)
	}
}
