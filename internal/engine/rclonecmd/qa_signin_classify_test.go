package rclonecmd

// QA for FR-44: the auth patterns must not match file or folder names, and
// auth wins over offline. SAFETY: real rclone only through newReal (temp dirs,
// private empty config).

import (
	"context"
	"os"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

var qaNames = []string{"invalid_grant.txt", "aadsts-report.pdf", "two-factor backup codes.pdf", "status code 421.log", "trust token.md"}

// A bisync that fails on an unreadable file is not a sign-in problem, whatever
// the file is called.
func TestQASignInFileNameInFailedSyncIsNotAuth(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	for _, name := range qaNames {
		t.Run(name, func(t *testing.T) {
			e := newReal(t)
			e.write(e.local, "keep.txt", "k")
			e.link()
			e.write(e.local, name, "x")
			p := e.local + "/" + name
			if err := os.Chmod(p, 0); err != nil {
				t.Fatal(err)
			}
			defer os.Chmod(p, 0o600)
			if res := e.sync(false); res.Outcome == engine.AuthRequired {
				t.Errorf("outcome AuthRequired from a permission error on %q", name)
			}
		})
	}
}

// The same for a call outside a sync: rclone quotes the path in its error.
func TestQASignInFolderNameInFailedListingIsNotAuth(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	for _, name := range []string{"invalid_grant", "aadsts", "two-factor"} {
		t.Run(name, func(t *testing.T) {
			e := newReal(t)
			p := e.remote + "/" + name
			if err := os.Mkdir(p, 0); err != nil {
				t.Fatal(err)
			}
			defer os.Chmod(p, 0o700)
			_, err := e.runner.ListEntries(context.Background(), p)
			if err == nil {
				t.Fatal("listing an unreadable folder worked")
			}
			if out, _ := ClassifyFailure(1, err.Error()); out == engine.AuthRequired {
				t.Errorf("classified as auth: %v", err)
			}
		})
	}
}

func TestQASignInAuthBeatsOfflineInASync(t *testing.T) {
	for _, lines := range [][]string{
		{"ERROR : dial tcp: i/o timeout", "ERROR : couldn't fetch token: invalid_grant"},
		{"ERROR : couldn't fetch token", "ERROR : dial tcp: no such host"},
	} {
		st := newLogState(nil)
		for _, l := range lines {
			st.add(l)
		}
		if out, _ := classify(1, false, st); out != engine.AuthRequired {
			t.Errorf("%q: %v", lines, out)
		}
	}
}
