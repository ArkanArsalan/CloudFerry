package rclonecmd

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// A run on Windows stops when bisync's list of changes shows that it is about to
// send a file over one that the cloud renamed by capitals.
func TestRunStopsBeforeARenamedFileIsWrittenOver(t *testing.T) {
	line := func(msg string) string {
		b, err := json.Marshal(map[string]string{"level": "info", "msg": msg})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// As rclone 1.75.2 writes them, colours and all.
	changed := line("- \u001b[36mPath1\u001b[0m    \u001b[35m\u001b[33mFile changed: \u001b[35msize (larger)\u001b[0m, \u001b[35mtime (newer)\u001b[0m\u001b[0m\u001b[0m - \u001b[36mdocs/a - 1.txt\u001b[0m")
	created := line("- Path1    File is new               - docs/a - 1.txt")
	gone := line("- \u001b[34mPath2\u001b[0m    \u001b[35m\u001b[31mFile was deleted\u001b[0m\u001b[0m          - \u001b[36mdocs/a - 1.txt\u001b[0m")
	renamed := line("- \u001b[34mPath2\u001b[0m    \u001b[35m\u001b[32mFile is new\u001b[0m\u001b[0m               - \u001b[36mDocs/A - 1.txt\u001b[0m")
	for _, c := range []struct {
		name  string
		lines []string
		stops bool
	}{
		{"renamed and changed here", []string{changed, gone, renamed}, true},
		{"renamed and new here", []string{created, gone, renamed}, true},
		{"renamed and not changed here", []string{gone, renamed}, false},
		{"renamed and deleted here", []string{line("- Path1    File was deleted          - docs/a - 1.txt"), gone, renamed}, false},
		{"another file is new", []string{changed, gone, line("- Path2    File is new    - docs/b.txt")}, false},
		{"changed in the cloud, not renamed", []string{changed, line("- Path2    File changed: time (newer)    - docs/a - 1.txt")}, false},
		{"back after it was deleted", []string{changed, gone, line("- Path2    File is new    - docs/a - 1.txt")}, false},
	} {
		for _, blind := range []bool{true, false} {
			old := engine.CaseBlind
			engine.CaseBlind = blind
			t.Cleanup(func() { engine.CaseBlind = old })
			res := newFake(t, scenario{Lines: c.lines}).sync(context.Background())
			engine.CaseBlind = old
			stopped := res.Outcome == engine.DuplicateNames && res.Recheck && res.Message == appearedInSync
			if want := c.stops && blind; stopped != want {
				t.Errorf("%s (capitals folded: %v): %v %q", c.name, blind, res.Outcome, res.Message)
			}
		}
	}
}
