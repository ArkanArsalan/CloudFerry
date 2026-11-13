package platform

import (
	"errors"
	"testing"
)

func TestUnsupportedStub(t *testing.T) {
	p := unsupported{}
	if _, err := p.Dirs(); !errors.Is(err, ErrUnsupported) {
		t.Fatal("Dirs")
	}
	if _, err := p.Service(); !errors.Is(err, ErrUnsupported) {
		t.Fatal("Service")
	}
	if Current() == nil {
		t.Fatal("Current is nil")
	}
}
