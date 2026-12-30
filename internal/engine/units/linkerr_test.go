package units

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

func TestLinkFailedMessageHasTheRcloneError(t *testing.T) {
	kept := filepath.FromSlash("/w/failed-1")
	logFile := filepath.Join(kept, "rclone.log")
	res := engine.Result{Outcome: engine.NeedsRepair, Message: "bisync needs repair after an error (must run --resync to recover)",
		Errors: []string{"Bisync critical error: open /h/D/x: permission denied", "Bisync aborted. Must run --resync to recover."},
		Log:    []string{"x"}, LinkStateKept: kept}
	err := linkFailed("folder D", res, nil)
	var le *LinkError
	if !errors.As(err, &le) || le.LogFile() != logFile {
		t.Fatalf("%T %v", err, err)
	}
	for _, want := range []string{"permission denied", logFile, "No file was deleted"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message lacks %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "must run --resync") {
		t.Errorf("misleading advice in a link failure: %v", err)
	}
	if _, ok := linkFailed("f", engine.Result{}, engine.ErrPreviewStale).(Refusal); !ok {
		t.Error("a stale preview must stay a refusal")
	}
}
