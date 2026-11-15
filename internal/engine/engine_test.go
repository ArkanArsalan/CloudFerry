package engine

import (
	"errors"
	"testing"
)

func TestOutcomeAndErrors(t *testing.T) {
	if OK.String() != "OK" || DeleteGuard.String() != "DeleteGuard" || Outcome(99).String() != "Unknown" {
		t.Fatal("Outcome.String")
	}
	err := error(&InnerMountError{Mounts: []string{"/a"}})
	if !errors.Is(err, ErrInnerMount) {
		t.Fatal("InnerMountError does not unwrap to ErrInnerMount")
	}
}

func TestResultReasonPutsCriticalFirstAndSkipsAbort(t *testing.T) {
	r := Result{Errors: []string{"a.txt: Failed to copy: boom", "Bisync critical error: boom", "Bisync aborted. Must run --resync to recover."}}
	if got, want := r.Reason(), "Bisync critical error: boom | a.txt: Failed to copy: boom"; got != want {
		t.Errorf("Reason = %q, want %q", got, want)
	}
	if (Result{}).Reason() != "" {
		t.Error("a result without errors has a reason")
	}
}
