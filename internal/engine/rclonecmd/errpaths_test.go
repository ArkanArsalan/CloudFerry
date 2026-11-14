package rclonecmd

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

func TestErrorPathsFromObject(t *testing.T) {
	st := newLogState(nil)
	for _, l := range []string{
		`{"level":"error","msg":"Failed to copy: open /l/sub/a.txt: permission denied","object":"sub/a.txt","objectType":"*local.Object"}`, // path1 side
		`{"level":"error","msg":"Failed to copy: open /r/b.txt: permission denied","object":"b.txt","objectType":"*local.Object"}`,         // path2 side
		`{"level":"error","msg":"again","object":"sub/a.txt","objectType":"*local.Object"}`,                                                // duplicate
		`{"level":"error","msg":"not deleting files","object":"Local file system at /r","objectType":"*local.Fs"}`,                         // not a file
		`{"level":"error","msg":"x","object":"../up.txt","objectType":"*local.Object"}`,                                                    // escapes
		`{"level":"error","msg":"x","object":".","objectType":"*local.Object"}`,                                                            // the root, not a file
		`{"level":"error","msg":"x","object":"/abs.txt","objectType":"*local.Object"}`,                                                     // absolute
		`{"level":"info","msg":"Copied (new)","object":"fine.txt"}`,                                                                        // not an error
		`Failed to copy: plain text line without object`,
	} {
		st.add(l)
	}
	if want := []string{"sub/a.txt", "b.txt"}; !reflect.DeepEqual(st.errPaths, want) {
		t.Fatalf("errPaths = %q, want %q", st.errPaths, want)
	}
	for i := 0; i < engine.MaxErrorPaths+10; i++ {
		st.add(`{"level":"error","msg":"x","object":"f` + strings.Repeat("a", i%50) + string(rune('A'+i%26)) + itoa(i) + `"}`)
	}
	if len(st.errPaths) != engine.MaxErrorPaths {
		t.Fatalf("not capped: %d", len(st.errPaths))
	}
}

func TestRealErrorPathUnreadableFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read anything")
	}
	e := newReal(t)
	e.link()
	e.write(e.local, "sub/bad.txt", "x")
	e.write(e.local, "ok.txt", "y")
	bad := filepath.Join(e.local, "sub", "bad.txt")
	if err := os.Chmod(bad, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(bad, 0o600) })
	res := e.sync(false)
	if !reflect.DeepEqual(res.ErrorPaths, []string{"sub/bad.txt"}) {
		t.Fatalf("ErrorPaths = %q (outcome %v, errors %q)", res.ErrorPaths, res.Outcome, res.Errors)
	}
}
