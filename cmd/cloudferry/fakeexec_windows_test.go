package main

import (
	"errors"
	"os"
	"os/exec"
)

// execReal runs real and ends as it ends: Windows cannot replace a process.
func execReal(real string, args []string) {
	cmd := exec.Command(real, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		os.Exit(exit.ExitCode())
	}
	if err != nil {
		die(99, err.Error())
	}
	os.Exit(0)
}
