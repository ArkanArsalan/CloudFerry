package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

func TestParseAction(t *testing.T) {
	p := abs("/home/u/Cloud/a % b & c.txt")
	for _, c := range []struct {
		args  []string
		want  action
		asked bool
	}{
		{[]string{"app"}, action{}, false},
		{[]string{"app", "--background"}, action{}, false},
		{[]string{"app", "--action", "sync", "--path", p}, action{"sync", p}, true},
		{[]string{"app", "--action=conflicts", "--path=" + p}, action{"conflicts", p}, true},
		{[]string{"app", "--action", "web", "--path", p}, action{"web", p}, true},
		{[]string{"app", "--action", "pause", "--path", abs("/x/y/../z")}, action{"pause", abs("/x/z")}, true},
		{[]string{"app", "--action", "delete", "--path", p}, action{}, true},
		{[]string{"app", "--action", "sync"}, action{}, true},
		{[]string{"app", "--action", "sync", "--path", "rel/x"}, action{}, true},
		{[]string{"app", "--action", "sync", "--path", `\\server\share\x`}, action{}, true},
		{[]string{"app", "--action", "sync", "--path", "//server/share/x"}, action{}, true},
		{[]string{"app", "--action", "sync", "--path", p + "\x00"}, action{}, true},
		{[]string{"app", "--action"}, action{}, true},
	} {
		if got, asked := parseAction(c.args); got != c.want || asked != c.asked {
			t.Errorf("parseAction(%q) = %+v, %v; want %+v, %v", c.args, got, asked, c.want, c.asked)
		}
	}
}

// fakeDaemon answers as the daemon does and notes what it was asked to change.
type fakeDaemon struct {
	state, pair string
	down        int           // how many first questions find nobody
	delay       time.Duration // how long an answer takes
	info        api.Pair
	fail        error
	did         []string
}

func (f *fakeDaemon) FileStatus(paths []string) ([]api.FileState, error) {
	time.Sleep(f.delay)
	if f.down > 0 {
		f.down--
		return nil, errors.New("nobody answers")
	}
	return []api.FileState{{Path: paths[0], State: f.state, Pair: f.pair}}, nil
}
func (f *fakeDaemon) Pair(string) (api.Pair, error) { return f.info, nil }
func (f *fakeDaemon) Sync(n string) error           { f.did = append(f.did, "sync "+n); return f.fail }
func (f *fakeDaemon) Pause(n string) (api.Pair, error) {
	f.did = append(f.did, "pause "+n)
	return api.Pair{}, f.fail
}
func (f *fakeDaemon) Resume(n string) (api.Pair, error) {
	f.did = append(f.did, "resume "+n)
	return api.Pair{}, f.fail
}

func runAction(f *fakeDaemon, name string) []string {
	r := &actions{
		daemon:    f,
		openCloud: func(pair string) error { f.did = append(f.did, "web "+pair); return f.fail },
		conflicts: func(path string) { f.did = append(f.did, "conflicts "+path) },
		report:    func(m string) { f.did = append(f.did, "report "+m) },
		wait:      time.Second,
		pauseWait: 30 * time.Millisecond,
		poll:      time.Millisecond,
	}
	r.do(context.Background(), action{name, "/c/x"})
	return f.did
}

func TestActions(t *testing.T) {
	linked := api.Pair{Name: "p", Linked: true}
	paused := api.Pair{Name: "p", Linked: true, Paused: true}
	for _, c := range []struct {
		what, name, state string
		info              api.Pair
		want              []string
	}{
		{"sync", "sync", "synced", linked, []string{"sync p"}},
		{"web", "web", "pending", linked, []string{"web p"}},
		{"conflicts", "conflicts", "conflict", linked, []string{"conflicts /c/x"}},
		{"pause", "pause", "synced", linked, []string{"pause p"}},
		{"resume", "pause", "synced", paused, []string{"resume p"}},
		{"outside", "sync", "outside", linked, nil},
		{"outside, conflicts", "conflicts", "outside", linked, nil},
		{"switched off", "sync", "off", linked, nil},
		{"ignored", "web", "ignored", linked, nil},
		{"not linked", "sync", "synced", api.Pair{Name: "p"}, nil},
		{"signed out", "pause", "synced", api.Pair{Name: "p", Linked: true, SignedOut: true}, nil},
	} {
		if got := runAction(&fakeDaemon{state: c.state, pair: "p", info: c.info}, c.name); !slices.Equal(got, c.want) {
			t.Errorf("%s: did %q, want %q", c.what, got, c.want)
		}
	}
}

func TestActionWaitsForTheDaemonAndSaysWhatFailed(t *testing.T) {
	linked := api.Pair{Name: "p", Linked: true}
	f := &fakeDaemon{state: "synced", pair: "p", info: linked, down: 3}
	if got := runAction(f, "sync"); !slices.Equal(got, []string{"sync p"}) {
		t.Errorf("a daemon that starts: %q", got)
	}
	got := runAction(&fakeDaemon{state: "synced", pair: "p", info: linked, down: 1 << 30}, "sync")
	if len(got) != 1 || !strings.HasPrefix(got[0], "report CloudFerry could not sync now.") || !strings.Contains(got[0], "nobody answers") {
		t.Errorf("no daemon: %q", got)
	}
	for name, start := range map[string]string{
		"sync": "report CloudFerry could not sync now.", "web": "report CloudFerry could not open the cloud.",
		"pause": "report CloudFerry could not pause or resume syncing.",
	} {
		got := runAction(&fakeDaemon{state: "synced", pair: "p", info: linked, fail: errors.New("the reason")}, name)
		if len(got) != 2 || !strings.HasPrefix(got[1], start) || !strings.HasSuffix(got[1], "the reason") {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// A pause that happens long after it was chosen would be a surprise: it gives
// up much sooner than the other actions, also when the answer comes late.
func TestPauseDoesNotActLate(t *testing.T) {
	linked := api.Pair{Name: "p", Linked: true}
	for what, slow := range map[string]fakeDaemon{
		"starting": {down: 100},
		"slow":     {delay: 60 * time.Millisecond},
	} {
		f := slow
		f.state, f.pair, f.info = "synced", "p", linked
		if got := runAction(&f, "pause"); len(got) != 1 || !strings.HasPrefix(got[0], "report CloudFerry could not pause or resume syncing.") {
			t.Errorf("%s: pause did %q", what, got)
		}
		f = slow
		f.state, f.pair, f.info = "synced", "p", linked
		if got := runAction(&f, "sync"); !slices.Equal(got, []string{"sync p"}) {
			t.Errorf("%s: sync did %q", what, got)
		}
	}
}
