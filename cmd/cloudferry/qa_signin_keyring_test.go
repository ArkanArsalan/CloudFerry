package main

// QA for FR-44 (spec #7 E): a locked keyring during sign-in.
// SAFETY: temp config, fake rclone script, the locked fake store of TestMain.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

func TestQASignInLockedKeyringAtLoginChangesNothing(t *testing.T) {
	for name, account := range map[string]string{"account unknown": "", "account known": appleIDHash("me@example.com")} {
		t.Run(name, func(t *testing.T) {
			r := newSignoutRig(t)
			fake := filepath.Join(t.TempDir(), "rclone")
			if err := os.WriteFile(fake, []byte(strings.Replace(encFakeRclone, `case "$*" in`, `case "$*" in
*obscure*) echo OBSCURED ;;`, 1)), 0o755); err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			env := config.Env{Dirs: config.Dirs{Home: filepath.Join(root, "h"), Config: filepath.Join(root, "c"), State: filepath.Join(root, "s"),
				Data: filepath.Join(root, "d"), Runtime: filepath.Join(root, "r")}, Providers: provider.Names(), CheckSyncDir: func(string) error { return nil }}
			cl, a := onboardingBackend(t, env, filepath.Join(root, "config.toml"), &daemonBackend{ds: []*pairDaemon{r.d}})
			a.runner = &rclonecmd.Runner{RclonePath: fake}
			a.setup.cfg = &config.Config{Daemon: config.Daemon{OwnConfig: true, RcloneConfig: r.conf}}
			if err := os.WriteFile(r.conf, []byte(encryptedBody), 0o600); err != nil {
				t.Fatal(err)
			}
			r.d.sw.st.AccountID = account
			_, err := cl.LoginStart("t", api.LoginStartRequest{AppleID: "me@example.com", Password: "pw-Z9"})
			if !errors.Is(err, api.ErrKeyringLocked) {
				status, code := qaStatus(err)
				t.Errorf("err = %v (%d %q), want keyring_locked", err, status, code)
			}
			if got, _ := os.ReadFile(r.conf); string(got) != encryptedBody {
				t.Errorf("config changed: %q", got)
			}
			if m, _ := filepath.Glob(r.conf + ".unreadable-*"); len(m) != 0 {
				t.Errorf("set aside: %v", m)
			}
			if p := pairOf(r.d); p.State == "auth-required" {
				t.Errorf("a locked keyring flagged the pair: %+v", p)
			}
		})
	}
}
