package windows

import (
	"context"
	"errors"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

func TestPartsNotBuiltYetSaySo(t *testing.T) {
	p := platform.Current()
	if _, ok := p.(Platform); !ok {
		t.Fatalf("registered platform is %T", p)
	}
	if _, err := p.Service(); !errors.Is(err, platform.ErrUnsupported) {
		t.Errorf("Service: %v", err)
	}
	if _, err := p.FileManager(); !errors.Is(err, platform.ErrUnsupported) {
		t.Errorf("FileManager: %v", err)
	}
	if err := p.Notifier().Notify("t", "b", platform.UrgencyLow); !errors.Is(err, platform.ErrUnsupported) {
		t.Errorf("Notify: %v", err)
	}
	_, err := p.Secrets().Get(context.Background(), "x")
	if !errors.Is(err, platform.ErrSecretsUnavailable) || !errors.Is(err, platform.ErrUnsupported) {
		t.Errorf("Secrets: %v", err)
	}
}
