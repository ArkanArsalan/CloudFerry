package main

import "testing"

func TestParseLaunch(t *testing.T) {
	cases := []struct {
		args []string
		want Launch
	}{
		{[]string{"app"}, Launch{}},
		{[]string{"app", "--view", "conflicts"}, Launch{"conflicts", ""}},
		{[]string{"app", "--view", "signin"}, Launch{"signin", ""}},
		{[]string{"app", "--view", "conflicts", "--path", "/home/u/Cloud/a b/../x.txt"}, Launch{"conflicts", "/home/u/Cloud/x.txt"}},
		{[]string{"app", "--path=/x/y", "--view=conflicts"}, Launch{"conflicts", "/x/y"}},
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
