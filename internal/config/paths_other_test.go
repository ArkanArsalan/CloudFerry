//go:build !windows

package config

import (
	"strings"
	"testing"
)

func TestPathsAreCaseSensitiveHere(t *testing.T) {
	if SamePath("/a/Docs", "/a/docs") || !SamePath("/a/b/", "/a/./b") {
		t.Error("SamePath")
	}
	two := strings.Replace(okPair, "~/CloudFerry", "/data/Docs", 1) +
		"[[pair]]\nname=\"b\"\nlocal=\"/data/docs\"\nprovider=\"icloud\"\nremote=\"other\"\n"
	if _, err := Parse([]byte(two), testEnv()); err != nil {
		t.Errorf("two folders that differ in capitals: %v", err)
	}
}
