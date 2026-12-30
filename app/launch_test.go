package main

import (
	"path/filepath"
	"runtime"
	"testing"
)

// abs is an absolute path of this system, written with slashes.
func abs(p string) string {
	if runtime.GOOS == "windows" {
		return "C:" + filepath.FromSlash(p)
	}
	return p
}

func TestParseLaunch(t *testing.T) {
	cases := []struct {
		args []string
		want Launch
	}{
		{[]string{"app"}, Launch{}},
		{[]string{"app", "--view", "conflicts"}, Launch{"conflicts", ""}},
		{[]string{"app", "--view", "signin"}, Launch{"signin", ""}},
		{[]string{"app", "--view", "update"}, Launch{"update", ""}},
		{[]string{"app", "--view=updated"}, Launch{"updated", ""}},
		{[]string{"app", "--view", "conflicts", "--path", abs("/home/u/Cloud/a b/../x.txt")}, Launch{"conflicts", abs("/home/u/Cloud/x.txt")}},
		{[]string{"app", "--path=" + abs("/x/y"), "--view=conflicts"}, Launch{"conflicts", abs("/x/y")}},
		{[]string{"app", "--view", "conflicts", "--path", "rel/x"}, Launch{"conflicts", ""}},
		{[]string{"app", "--view", "evil", "--path", "/x"}, Launch{}},
		{[]string{"app", "--path", "/x"}, Launch{}},
		{[]string{"app", "--bogus", "--view", "conflicts", "--path"}, Launch{"conflicts", ""}},
	}
	for _, c := range cases {
		if got := parseLaunch(c.args); got != c.want {
			t.Errorf("parseLaunch(%q) = %+v, want %+v", c.args, got, c.want)
		}
	}
}

func TestStartURL(t *testing.T) {
	if got := startURL(Launch{}); got != "/" {
		t.Errorf("got %q", got)
	}
	if got := startURL(Launch{"conflicts", "/a b&c"}); got != "/?path=%2Fa+b%26c&view=conflicts" {
		t.Errorf("got %q", got)
	}
}

func TestBackground(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"app"}, false},
		{[]string{"app", "--background"}, true},
		{[]string{"--background"}, false},
		{[]string{"app", "--view=signin", "--background"}, true},
	}
	for _, c := range cases {
		if got := background(c.args); got != c.want {
			t.Errorf("background(%q) = %v, want %v", c.args, got, c.want)
		}
	}
	if got := parseLaunch([]string{"app", "--background"}); got != (Launch{}) {
		t.Errorf("parseLaunch ignores --background: got %+v", got)
	}
}

func TestShowSecond(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"app"}, true},
		{[]string{"app", "--background"}, false},
		{[]string{"app", "--view=signin"}, true},
		{[]string{"app", "--background", "--view=signin"}, true},
	}
	for _, c := range cases {
		if got := showSecond(c.args); got != c.want {
			t.Errorf("showSecond(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}
