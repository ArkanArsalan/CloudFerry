package main

import (
	"errors"
	"os/exec"
	"slices"
	"testing"
)

func TestRestartArgs(t *testing.T) {
	var path string
	var argv, env []string
	err := restart("/usr/bin/cloudferry-app", func(p string, a, e []string) error {
		path, argv, env = p, a, e
		return nil
	}, func(*exec.Cmd) error {
		t.Error("started a second process")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/usr/bin/cloudferry-app" || !slices.Equal(argv, []string{"cloudferry-app", "--view=updated"}) || len(env) == 0 {
		t.Errorf("exec %q %q (%d env)", path, argv, len(env))
	}
	if background(argv) || parseLaunch(argv).View != "updated" || !showSecond(argv) {
		t.Errorf("the new start of %q does not show the window", argv)
	}
}

func TestRestartAfterExecFailed(t *testing.T) {
	execve := func(string, []string, []string) error { return errors.New("exec failed") }
	var started []*exec.Cmd
	var result error
	start := func(c *exec.Cmd) error {
		started = append(started, c)
		return result
	}
	if err := restart("/usr/bin/cloudferry-app", execve, start); err != nil {
		t.Fatal(err)
	}
	if len(started) != 1 {
		t.Fatalf("started %d times", len(started))
	}
	c := started[0]
	if c.Path != "/usr/bin/cloudferry-app" || !slices.Equal(c.Args, []string{"cloudferry-app", "--view=updated"}) {
		t.Errorf("started %q %q", c.Path, c.Args)
	}
	if c.SysProcAttr == nil || !c.SysProcAttr.Setsid || c.Stdin != nil || c.Stdout != nil || c.Stderr != nil || c.Env != nil {
		t.Errorf("attr %+v, or it has pipes or another environment", c.SysProcAttr)
	}
	result = errors.New("no such file")
	if err := restart("/usr/bin/cloudferry-app", execve, start); !errors.Is(err, result) {
		t.Errorf("err = %v", err)
	}
}
