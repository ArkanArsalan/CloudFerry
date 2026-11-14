//go:build linux

package rclonecmd

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func init() { pdeathsigParent = runPdeathsigParent }

// runPdeathsigParent is the helper "daemon": it starts a long sleep through
// startChild, prints its PID and waits to be killed.
func runPdeathsigParent() {
	c := exec.Command("sleep", "300")
	if err := startChild(c); err != nil {
		fmt.Println("error", err)
		os.Exit(2)
	}
	fmt.Println(c.Process.Pid)
	time.Sleep(time.Minute)
}

func TestStartChildSetsPdeathsig(t *testing.T) {
	c := exec.Command("true")
	if err := startChild(c); err != nil {
		t.Fatal(err)
	}
	_ = c.Wait()
	if c.SysProcAttr == nil || c.SysProcAttr.Pdeathsig != syscall.SIGTERM {
		t.Fatalf("Pdeathsig not SIGTERM: %+v", c.SysProcAttr)
	}
}

// The child must die when its parent is SIGKILLed. Only PIDs started here are signalled.
func TestChildDiesWithParent(t *testing.T) {
	parent := exec.Command(os.Args[0])
	parent.Env = append(os.Environ(), "CF_PDEATHSIG_PARENT=1")
	out, err := parent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 32)
	n, _ := out.Read(buf)
	pid, err := strconv.Atoi(strings.TrimSpace(string(buf[:n])))
	if err != nil {
		_ = parent.Process.Kill()
		t.Fatalf("helper said %q", buf[:n])
	}
	defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }() // our own sleep, cleanup only
	if !pidAlive(pid) {
		t.Fatal("child not running before the kill")
	}
	_ = parent.Process.Kill()
	_ = parent.Wait()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		// a dead child is reaped by init; a zombie still answers kill(0)
		if b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err != nil || strings.Contains(string(b), ") Z ") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("child still running after its parent was killed")
}
