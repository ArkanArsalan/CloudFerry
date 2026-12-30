package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// Own-config mode (D-035): no remote and no rclone_config.
func TestOwnConfigMode(t *testing.T) {
	env := testEnv()
	cfg, err := Parse(nativeTOML(strings.Replace(okPair, `remote = "icloud"`, "", 1)), env)
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Pairs[0]
	if !cfg.Daemon.OwnConfig || !p.OwnRemote || p.Remote != "cf-icloud" ||
		cfg.Daemon.RcloneConfig != filepath.Join(env.Dirs.Config, "rclone.conf") || !cfg.Daemon.Notifications {
		t.Fatalf("own mode: daemon=%+v pair=%+v", cfg.Daemon, p)
	}
	// An explicit remote keeps advanced mode and the user's rclone config.
	cfg, err = Parse(nativeTOML(okPair+"\n[daemon]\nnotifications = false\n"), env)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Daemon.OwnConfig || cfg.Pairs[0].OwnRemote || cfg.Pairs[0].Remote != "icloud" ||
		cfg.Daemon.RcloneConfig != "" || cfg.Daemon.Notifications {
		t.Fatalf("advanced mode: daemon=%+v pair=%+v", cfg.Daemon, cfg.Pairs[0])
	}
	// Mixing the two is refused.
	mixed := strings.Replace(okPair, `remote = "icloud"`, "", 1) + `
[[pair]]
name = "two"
local = "~/Two"
provider = "icloud"
remote = "x"
`
	if _, err := Parse(nativeTOML(mixed), env); err == nil || !strings.Contains(err.Error(), "cannot be mixed") {
		t.Fatalf("mixed: %v", err)
	}
}
