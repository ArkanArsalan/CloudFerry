package windows

import (
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

func TestRegisteredPlatform(t *testing.T) {
	p := platform.Current()
	if _, ok := p.(Platform); !ok {
		t.Fatalf("registered platform is %T", p)
	}
	if _, err := p.Service(); err != nil {
		t.Errorf("Service: %v", err)
	}
	if _, ok := p.Notifier().(Notifier); !ok {
		t.Errorf("Notifier is %T", p.Notifier())
	}
	if _, ok := p.Secrets().(Credentials); !ok {
		t.Errorf("Secrets is %T", p.Secrets())
	}
	fm, err := p.FileManager()
	if _, ok := fm.(*Explorer); !ok || err != nil {
		t.Errorf("FileManager is %T, %v", fm, err)
	}
}
