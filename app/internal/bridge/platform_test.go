package bridge

import (
	"runtime"
	"testing"
)

// The frontend chooses its words by this.
func TestPlatform(t *testing.T) {
	got := (&Service{}).Platform()
	if got != runtime.GOOS || (got != "linux" && got != "windows") {
		t.Errorf("Platform() = %q", got)
	}
}
