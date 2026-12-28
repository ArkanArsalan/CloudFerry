package rclonecmd

import (
	"context"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

func lvl(level, msg string) string {
	return `{"level":"` + level + `","msg":"` + msg + `"}`
}

func TestClassify(t *testing.T) {
	cases := []struct {
		name  string
		exit  int
		lines []string
		want  engine.Outcome
	}{
		{"ok", 0, []string{lvl("info", "Bisync successful")}, engine.OK},
		{"ok with md5 differ error line", 0, []string{lvl("error", "md5 differ"), lvl("info", "Bisync successful")}, engine.OK},
		{"delete guard", 1, []string{lvl("error", `too many deletes (>25%, 6 of 21) on Path1 \"d\". Run with --force if desired.`), lvl("notice", "Failed to bisync: too many deletes")}, engine.DeleteGuard},
		{"lock held", 1, []string{lvl("notice", "Failed to bisync: prior lock file found: x.lck")}, engine.LockHeld},
		{"not linked", 7, []string{lvl("error", "Bisync critical error: cannot find prior Path1 or Path2 listings, likely due to critical error on prior run"), lvl("error", "Must run --resync to recover.")}, engine.NotLinked},
		{"not linked retryable wording", 7, []string{lvl("error", "Bisync critical error: cannot find prior Path1 or Path2 listings"), lvl("error", "Error is retryable without --resync due to --resilient mode.")}, engine.NotLinked},
		{"repair after copy error", 7, []string{lvl("error", "Failed to copy: permission denied"), lvl("error", "Bisync critical error: permission denied"), lvl("error", "Must run --resync to recover.")}, engine.NeedsRepair},
		{"missing listings after earlier critical error", 7, []string{lvl("error", "Bisync critical error: boom"), lvl("error", "Bisync critical error: cannot find prior Path1 or Path2 listings")}, engine.NeedsRepair},
		{"access marker", 7, []string{lvl("error", "Access test failed: Path1 count 1, Path2 count 0 - .cloudferry-marker"), lvl("error", "Bisync critical error: check file check failed")}, engine.AccessCheckFailed},
		{"access both zero", 7, []string{lvl("notice", "Failed to find any files named .cloudferry-marker")}, engine.AccessCheckFailed},
		{"empty side", 7, []string{lvl("error", "Empty current Path1 listing. Cannot sync to an empty directory: x.path1.lst")}, engine.AccessCheckFailed},
		{"dir not found", 7, []string{lvl("error", "Local file system at /x: error reading source root directory: directory not found")}, engine.AccessCheckFailed},
		{"filters changed", 7, []string{lvl("error", "Bisync critical error: filters file has changed (must run --resync): f")}, engine.NeedsRelink},
		{"filters md5", 7, []string{lvl("error", "Bisync critical error: filters file md5 hash not found (must run --resync): f")}, engine.NeedsRelink},
		{"out of sync", 7, []string{lvl("error", "path1 and path2 are out of sync, run --resync to recover")}, engine.NeedsRelink},
		{"name too long", 1, []string{lvl("error", "open x: file name too long")}, engine.NeedsRelink},
		{"listing error", 7, []string{lvl("error", "There were errors while building listings. Aborting as it is too dangerous to continue.")}, engine.Retryable},
		{"signal exit", -1, nil, engine.Retryable},
		{"graceful sigterm", 143, []string{lvl("info", "Signal received: terminated"), lvl("notice", "Graceful shutdown completed successfully")}, engine.Retryable},
		{"offline", 7, []string{lvl("error", "Failed to copy: dial tcp: lookup x: no such host")}, engine.Offline},
		{"tls timeout", 7, []string{lvl("error", "Failed to copy: Get https://x: net/http: TLS handshake timeout")}, engine.Offline},
		{"auth", 7, []string{lvl("error", "Failed to create file system: invalid session token")}, engine.AuthRequired},
		{"auth word in file name", 7, []string{`{"level":"error","msg":"Failed to copy: odd: 2fa-codes.txt","object":"2fa-codes.txt"}`}, engine.Fatal},
		{"google invalid_grant", 1, []string{lvl("error", `oauth2: \"invalid_grant\" \"Token has been expired or revoked.\"`)}, engine.AuthRequired},
		{"google unauthorized_client", 1, []string{lvl("error", "Failed to create file system: oauth2: unauthorized_client")}, engine.AuthRequired},
		{"google invalid_client", 1, []string{lvl("error", "Failed to create file system: oauth2: invalid_client")}, engine.AuthRequired},
		{"google token expired", 1, []string{lvl("error", "token expired and there's no refresh token")}, engine.AuthRequired},
		{"google rate limit", 1, []string{lvl("error", "googleapi: Error 403: Rate Limit Exceeded, rateLimitExceeded")}, engine.Retryable},
		{"google user rate limit", 7, []string{lvl("error", "Failed to copy: googleapi: Error 403: User rate limit exceeded., userRateLimitExceeded")}, engine.Retryable},
		{"rate limit with listing errors", 7, []string{lvl("error", "googleapi: Error 403: userRateLimitExceeded"), lvl("error", "There were errors while building listings.")}, engine.Retryable},
		{"auth wins over rate limit", 1, []string{lvl("error", "googleapi: Error 403: rateLimitExceeded"), lvl("error", "oauth2: invalid_grant")}, engine.AuthRequired},
		{"delete guard wins over rate limit", 1, []string{lvl("error", "googleapi: Error 403: rateLimitExceeded"), lvl("error", "too many deletes")}, engine.DeleteGuard},
		{"rate limit words in a file name", 7, []string{"ERROR : rateLimitExceeded.txt: Failed to copy: odd"}, engine.Fatal},
		{"rate limit words in an object", 7, []string{`{"level":"error","msg":"Failed to copy: odd: userRateLimitExceeded.txt","object":"userRateLimitExceeded.txt"}`}, engine.Fatal},
		{"fatal", 2, []string{lvl("notice", "Fatal error: unknown flag: --x")}, engine.Fatal},
		{"plain text fatal", 3, []string{"something odd happened"}, engine.Fatal},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := newLogState(nil)
			for _, l := range c.lines {
				st.add(l)
			}
			got, msg := classify(c.exit, false, st)
			if got != c.want {
				t.Fatalf("got %v (%s), want %v", got, msg, c.want)
			}
			if got == engine.Fatal && len(c.lines) > 0 && !strings.Contains(msg, "odd") && !strings.Contains(msg, "unknown flag") {
				t.Fatalf("fatal message lacks last error: %q", msg)
			}
		})
	}
	rate := newLogState(nil)
	rate.add(lvl("error", "googleapi: Error 403: userRateLimitExceeded"))
	if _, msg := classify(1, false, rate); msg != "Google is slowing things down; will retry" {
		t.Errorf("rate limit message = %q", msg)
	}
	st := newLogState(nil)
	if got, _ := classify(0, true, st); got != engine.OK {
		t.Fatal("exit 0 must be OK")
	}
	if got, _ := classify(7, true, st); got != engine.Retryable {
		t.Fatal("interrupted must be Retryable")
	}
	for _, l := range []string{"too many deletes", "prior lock file found", "Access test failed", "filters file has changed"} {
		st := newLogState(nil)
		st.add(lvl("error", l))
		if got, _ := classify(1, true, st); got == engine.Retryable || got == engine.Fatal {
			t.Fatalf("interrupted run hid %q: %v", l, got)
		}
	}
}

func TestParser(t *testing.T) {
	var prog []engine.Progress
	st := newLogState(func(p engine.Progress) { prog = append(prog, p) })
	st.add("plain non-json line")
	st.add("\x1b[31m{\"level\":\"error\",\"msg\":\"\x1b[0mred \x1b[1mtext\"}\x1b[0m")
	st.add(`{"level":"info","msg":"Copied (new)","object":"a.txt"}`)
	st.add(`{"level":"info","msg":"Deleted","object":"b.txt"}`)
	st.add(`{"level":"notice","msg":"- WARNING  New or changed in both paths       - dir/c.txt"}`)
	st.add(`{"level":"notice","msg":"- Path2    Renaming Path2 copy - /x/dir/c.conflict1.txt"}`)
	st.add(`{"level":"notice","msg":"Can't follow symlink without -L/--copy-links","object":"ln"}`)
	st.add(`{"level":"info","msg":"stats","stats":{"bytes":10,"totalBytes":100,"transfers":1,"totalTransfers":3,"transferring":[{"name":"big.bin"}]}}`)
	if len(prog) != 1 || prog[0] != (engine.Progress{Bytes: 10, TotalBytes: 100, Transfers: 1, TotalTransfers: 3, CurrentFile: "big.bin"}) {
		t.Fatalf("progress %+v", prog)
	}
	if st.copied != 1 || st.deleted != 1 || st.renamed != 1 {
		t.Fatalf("counts %d %d %d", st.copied, st.deleted, st.renamed)
	}
	if len(st.conflicts) != 1 || st.conflicts[0] != "dir/c.txt" || len(st.skipped) != 1 || st.skipped[0] != "ln" {
		t.Fatalf("conflicts %v skipped %v", st.conflicts, st.skipped)
	}
	if len(st.errors) != 1 || st.errors[0] != "red text" {
		t.Fatalf("errors %q", st.errors)
	}
}

func TestLongLineAndSignalAfterIt(t *testing.T) {
	e := newFake(t, scenario{BigLine: 200 << 10, Exit: 1,
		Lines: []string{lvl("notice", "Failed to bisync: prior lock file found: x.lck")}})
	res := e.sync(context.Background())
	if res.Outcome != engine.LockHeld {
		t.Fatalf("%+v", res)
	}
	// Longer than the cap: truncated, run still classified.
	e = newFake(t, scenario{BigLine: 3 << 20, Exit: 0})
	if res := e.sync(context.Background()); res.Outcome != engine.OK {
		t.Fatalf("%+v", res)
	}
}

func TestProgressThroughRunner(t *testing.T) {
	e := newFake(t, scenario{Lines: []string{`{"level":"info","msg":"x","stats":{"bytes":5,"totalBytes":9}}`}})
	var got []engine.Progress
	e.req.OnProgress = func(p engine.Progress) { got = append(got, p) }
	e.sync(context.Background())
	if len(got) != 1 || got[0].Bytes != 5 {
		t.Fatalf("%v", got)
	}
}
