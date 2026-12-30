package rclonecmd

import (
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// rclone on Windows names local files "\\?\C:\...": a folder name in such a
// path must not look like a sign-in problem.
func TestSignInWordsInAWindowsPath(t *testing.T) {
	for _, line := range []string{
		`ERROR : failed to open directory "": open \\?\C:\Users\a\r\two-factor: The process cannot access the file because it is being used by another process.`,
		`ERROR : error listing: GetFileAttributesEx C:\Users\a\invalid_grant: Access is denied.`,
		`ERROR : x: open \\server\share\aadsts: Access is denied.`,
		`ERROR : x: CreateFile C:/Users/a/trust token: Access is denied.`,
		`ERROR : x: FindFirstFile \\?\C:\Users\a\invalid_client: Access is denied.`,
	} {
		if out, _ := ClassifyFailure(1, line); out == engine.AuthRequired {
			t.Errorf("classified as auth: %s", line)
		}
	}
	real := `ERROR : open \\?\C:\Users\a\x: Access is denied.` + "\n" + `ERROR : couldn't fetch token: invalid_grant`
	if out, _ := ClassifyFailure(1, real); out != engine.AuthRequired {
		t.Errorf("a sign-in problem next to a path was missed: %v", out)
	}
}
