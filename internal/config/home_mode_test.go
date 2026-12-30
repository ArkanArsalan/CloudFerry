package config

import (
	"strings"
	"testing"
)

// D-048: the home folder is allowed as a pair's local side only with home_mode
// (and then local must not be given); without it the old refusal stays, a
// pair in ~/Fedora Link may live next to a home mode pair, and two home mode
// pairs are refused.
func TestHomeModeConfig(t *testing.T) {
	const hm = `
[[pair]]
name = "home"
home_mode = true
provider = "icloud"
`
	cfg, err := Parse(nativeTOML(hm), testEnv())
	if err != nil {
		t.Fatal(err)
	}
	if p := cfg.Pairs[0]; !p.HomeMode || unix(p.Local) != "/home/u" || p.RemotePath != "Fedora Link" {
		t.Fatalf("pair: %+v", p)
	}
	for name, text := range map[string]string{
		"home as a plain local":  "[[pair]]\nname = \"a\"\nlocal = \"~\"\nprovider = \"icloud\"\n",
		"home_mode with a local": hm + "local = \"~/x\"\n",
		"two home mode pairs":    hm + "[[pair]]\nname = \"h2\"\nhome_mode = true\nprovider = \"icloud\"\nremote_path = \"Other\"\n",
		"rclone config visible":  "[daemon]\nrclone_config = \"~/rclone.conf\"\n[[pair]]\nname = \"h\"\nhome_mode = true\nprovider = \"icloud\"\nremote = \"r\"\n",
	} {
		if _, err := Parse(nativeTOML(text), testEnv()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	both := hm + "[[pair]]\nname = \"old\"\nlocal = \"~/Fedora Link\"\nprovider = \"icloud\"\nremote_path = \"Elsewhere\"\n"
	if _, err := Parse(nativeTOML(both), testEnv()); err != nil {
		t.Errorf("an old pair next to a home mode pair: %v", err)
	}
	_, err = Parse(nativeTOML("[[pair]]\nname = \"a\"\nlocal = \"~\"\nprovider = \"icloud\"\n"), testEnv())
	if err == nil || !strings.Contains(err.Error(), "home directory itself") {
		t.Errorf("plain home local: %v", err)
	}
}
