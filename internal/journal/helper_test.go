package journal

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestMain re-executes the test binary as a helper process when
// JQ_HELPER is set. The helper opens a journal and reports acknowledged
// progress on stdout, one unbuffered write per line, only after the journal
// call has returned.
func TestMain(m *testing.M) {
	if mode := os.Getenv("JQ_HELPER"); mode != "" {
		helperMain(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func say(format string, a ...any) { os.Stdout.WriteString(fmt.Sprintf(format, a...) + "\n") }

func helperMain(mode string) {
	path := os.Getenv("JQ_PATH")
	var opts []Option
	if v, _ := strconv.ParseInt(os.Getenv("JQ_COMPACT"), 10, 64); v > 0 {
		opts = append(opts, WithCompactSize(v), WithCompactDead(20))
	}
	if u := os.Getenv("JQ_UMASK"); u != "" {
		n, _ := strconv.ParseInt(u, 8, 32)
		setUmask(int(n))
	}
	if mode == "opener" {
		// Try to Open in a loop for JQ_DUR_MS; report any success.
		dur, _ := strconv.Atoi(os.Getenv("JQ_DUR_MS"))
		end := time.Now().Add(time.Duration(dur) * time.Millisecond)
		locked, replaced, other := 0, 0, 0
		for time.Now().Before(end) {
			jj, err := Open(path)
			switch {
			case err == nil:
				say("WON")
				jj.Close()
			case errorsIs(err, ErrLocked):
				locked++
			case strings.Contains(err.Error(), "replaced repeatedly"):
				replaced++
			default:
				other++
				say("other %v", err)
			}
		}
		say("done %d %d %d", locked, replaced, other)
		return
	}
	j, err := Open(path, opts...)
	if err != nil {
		say("openerr %v", err)
		return
	}
	switch mode {
	case "crash": // stop inside a compaction and wait to be killed
		for i := 0; i < 50; i++ {
			j.Append(Entry{Op: OpWrite, Path: fmt.Sprintf("x%d", i)})
		}
		want := os.Getenv("JQ_STEP")
		compactStep = func(step string) {
			if step == want {
				say("at %s", step)
				io.Copy(io.Discard, os.Stdin)
			}
		}
		say("compact returned %v", j.Compact())
	case "compactloop":
		// Holder that compacts in a loop until stdin closes.
		stop := make(chan struct{})
		go func() { io.Copy(io.Discard, os.Stdin); close(stop) }()
		say("ready")
		n := 0
		for {
			select {
			case <-stop:
				say("compactions %d", n)
				j.Close()
				return
			default:
			}
			j.Append(Entry{Op: OpWrite, Path: "p"})
			if err := j.Compact(); err != nil {
				say("cerr %v", err)
				return
			}
			n++
		}
	case "damaged":
		say("opened")
		io.Copy(io.Discard, os.Stdin)
	case "append":
		tag := os.Getenv("JQ_TAG")
		var wg sync.WaitGroup
		for g := 0; g < 4; g++ {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for n := 0; ; n++ {
					s, err := j.Append(Entry{Time: time.Now(), Op: OpWrite, Path: fmt.Sprintf("%s/g%d/f%d", tag, g, n)})
					if err != nil {
						say("err %v", err)
						return
					}
					say("seq %d", s)
				}
			}(g)
		}
		if os.Getenv("JQ_ACK") != "" {
			go func() {
				for {
					m := j.Mark()
					if m == 0 {
						continue
					}
					if err := j.Ack(m); err != nil {
						say("err %v", err)
						return
					}
					say("ack %d", m)
					time.Sleep(time.Millisecond)
				}
			}()
		}
		wg.Wait()
	case "hold":
		for i := 0; i < 50; i++ {
			j.Append(Entry{Op: OpWrite, Path: fmt.Sprintf("x%d", i)})
		}
		if os.Getenv("JQ_COMPACT") != "" {
			j.Compact()
		}
		say("ready")
		io.Copy(io.Discard, os.Stdin) // block until parent closes stdin or kills us
		j.Close()
	case "umask":
		j.Append(Entry{Op: OpWrite, Path: "a"})
		j.Compact()
		j.Close()
		say("done")
	}
}

type child struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	lines chan string
	done  chan struct{}
}

func startChild(t *testing.T, mode string, env ...string) *child {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), append([]string{"JQ_HELPER=" + mode}, env...)...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	in, _ := cmd.StdinPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := &child{cmd: cmd, stdin: in, lines: make(chan string, 1<<20), done: make(chan struct{})}
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			c.lines <- sc.Text()
		}
		close(c.lines)
		close(c.done)
	}()
	return c
}

func (c *child) kill() {
	c.cmd.Process.Kill() // a hard kill on every system
	<-c.done
	c.cmd.Wait()
}

func (c *child) waitLine(t *testing.T, want string) {
	t.Helper()
	timeout := time.After(20 * time.Second)
	for {
		select {
		case l, ok := <-c.lines:
			if !ok {
				t.Fatalf("child exited before %q", want)
			}
			if strings.HasPrefix(l, want) {
				return
			}
			if strings.HasPrefix(l, "openerr") {
				t.Fatalf("child: %s", l)
			}
		case <-timeout:
			t.Fatalf("timeout waiting for %q", want)
		}
	}
}

func errorsIs(err, target error) bool { return errorsIsImpl(err, target) }
