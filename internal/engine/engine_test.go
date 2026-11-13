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
