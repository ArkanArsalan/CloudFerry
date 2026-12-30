//go:build !windows

package update

import (
	"os"
	"os/exec"
)

// outputFile is where a command writes to; done closes it. The file has no name
// from the start: the open file stays usable and nothing is left behind.
func outputFile() (f *os.File, done func(), err error) {
	f, err = os.CreateTemp("", "cloudferry-output-*")
	if err != nil {
		return nil, nil, err
	}
	if err := os.Remove(f.Name()); err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, func() { _ = f.Close() }, nil
}

func noWindow(*exec.Cmd) {}
