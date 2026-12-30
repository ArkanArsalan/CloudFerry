package testutil

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if ProgramName() == "stand-in" {
		os.Stdout.WriteString("stood in: " + strings.Join(os.Args[1:], " ") + "\n")
		return
	}
	os.Exit(m.Run())
}

func TestSelfAs(t *testing.T) {
	out, err := exec.Command(SelfAs(t, t.TempDir(), "stand-in"), "bisync", "--x").Output()
	if err != nil || string(out) != "stood in: bisync --x\n" {
		t.Fatalf("%q %v", out, err)
	}
}
