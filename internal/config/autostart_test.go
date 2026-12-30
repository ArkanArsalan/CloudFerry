package config

import "testing"

// D-052: auto_start defaults to true and can be switched off.
func TestAutoStartDefaultAndParsing(t *testing.T) {
	cfg, err := Parse(nativeTOML(okPair), testEnv())
	if err != nil || !cfg.Daemon.AutoStart {
		t.Fatalf("default: %+v %v", cfg, err)
	}
	cfg, err = Parse(nativeTOML("[daemon]\nauto_start = false\n"+okPair), testEnv())
	if err != nil || cfg.Daemon.AutoStart {
		t.Fatalf("false: %+v %v", cfg, err)
	}
	if _, err = Parse(nativeTOML("[daemon]\nauto_start = \"yes\"\n"+okPair), testEnv()); err == nil {
		t.Error("a non-bool auto_start was accepted")
	}
}
