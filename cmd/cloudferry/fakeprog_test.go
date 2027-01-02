package main

// A fake program is this test binary under the name of the program it stands in
// for (testutil.SelfAs), with <name>.fake beside it that says what it does, so
// that the tests need no shell and run on Windows too.

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

// fakeSpec is what a fake program does.
type fakeSpec struct {
	Kind string
	P    map[string]string `json:",omitempty"`
	// Steps are the actions of "script", and what a copy of "cloud" does;
	// Upload, if set, is what a copy to the cloud does instead.
	Steps, Upload [][]string `json:",omitempty"`
}

// fakeRun is one call of a fake program.
type fakeRun struct {
	fakeSpec
	dir  string // the folder of the program
	args []string
}

var fakeKinds = map[string]func(fakeRun){
	"answer2FA": fake2FARclone, "answerEncrypted": fakeEncryptedRclone, "cloud": fakeCloudRclone,
	"docList": fakeDocListRclone, "failWhen": fakeFailingRclone, "gate": fakeGatedRclone,
	"gdrive": fakeGdriveListRclone, "google": fakeGoogleRclone, "icloudType": fakeICloudTypeRclone,
	"list": fakeListRclone, "loginFails": fake503Rclone, "noDirMove": fakeNoDirMoveRclone,
	"oneDrive": fakeOneDriveRclone, "oneDriveQA": fakeQAOneDriveRclone, "record": fakeRecordingRclone,
	"script": func(f fakeRun) { f.run(f.Steps) }, "slow": fakeSlowRclone, "stuck": fakeStuckRclone,
	"twin": fakeTwinRclone,
}

// fakeProgram puts a program that does spec at dir/name and returns its path.
func fakeProgram(t testing.TB, dir, name string, spec fakeSpec) string {
	t.Helper()
	path := testutil.SelfAs(t, dir, name)
	setFake(t, path, spec)
	return path
}

// setFake changes what the program at path does, also while it is in use.
func setFake(t testing.TB, path string, spec fakeSpec) {
	t.Helper()
	b, err := json.Marshal(spec)
	if err == nil {
		file := strings.TrimSuffix(path, ".exe") + ".fake"
		if err = os.WriteFile(file+".new", b, 0o600); err == nil {
			err = fsutil.Replace(file+".new", file)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}

func readFake(path string) (spec fakeSpec, ok bool) {
	b, err := os.ReadFile(strings.TrimSuffix(path, ".exe") + ".fake")
	return spec, err == nil && json.Unmarshal(b, &spec) == nil
}

// runFake plays the fake program this process was started as, if it is one.
func runFake() bool {
	spec, ok := readFake(os.Args[0])
	if !ok {
		return false
	}
	kind := fakeKinds[spec.Kind]
	if kind == nil {
		die(99, "no fake of kind "+spec.Kind)
	}
	kind(fakeRun{spec, filepath.Dir(os.Args[0]), os.Args[1:]})
	return true
}

// cmd is the arguments as one line, as "$*" of a shell.
func (f fakeRun) cmd() string { return strings.Join(f.args, " ") }

func (f fakeRun) has(parts ...string) bool {
	for _, p := range parts {
		if strings.Contains(f.cmd(), p) {
			return true
		}
	}
	return false
}

// arg is the n-th argument, counted from 1, or "".
func (f fakeRun) arg(n int) string {
	if n > len(f.args) {
		return ""
	}
	return f.args[n-1]
}

// op is the command of rclone, also behind --config <file>.
func (f fakeRun) op() string {
	if f.arg(1) == "--config" {
		return f.arg(3)
	}
	return f.arg(1)
}

// path is name in the folder of the program; read is its text, "" without it.
func (f fakeRun) path(name string) string { return filepath.Join(f.dir, name) }

func (f fakeRun) read(name string) string {
	b, _ := os.ReadFile(f.path(name))
	return string(b)
}

// logCall appends the arguments as one line to file.
func (f fakeRun) logCall(file string) { appendFile(file, f.cmd()+"\n") }

// passOn runs the program P["real"] with the same arguments in the place of
// this one: a stop reaches it as if CloudFerry had started it.
func (f fakeRun) passOn() { execReal(f.P["real"], f.args) }

// run does what P["real"] does with the same arguments and returns its exit code.
func (f fakeRun) child() int {
	cmd := exec.Command(f.P["real"], f.args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		die(99, err.Error())
	}
	return 0
}

// run does the steps of a script, with "$3" and "$dir3" for the third argument
// and its folder.
func (f fakeRun) run(steps [][]string) {
	third := strings.NewReplacer("$3", f.arg(3), "$dir3", filepath.Dir(f.arg(3)))
	for _, s := range steps {
		a := third.Replace(s[1])
		switch s[0] {
		case "write":
			writeOrDie(a, s[2])
		case "mkdir":
			if err := os.Mkdir(a, 0o700); err != nil {
				die(99, err.Error())
			}
		case "out":
			fmt.Println(a)
		case "err":
			fmt.Fprintln(os.Stderr, a)
		case "sleep":
			time.Sleep(30 * time.Second)
		case "waitFor":
			for !exists(a) {
				time.Sleep(50 * time.Millisecond)
			}
		case "exit":
			code, _ := strconv.Atoi(a)
			os.Exit(code)
		default:
			die(99, "no step "+s[0])
		}
	}
}

func die(code int, msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(code)
}

func writeOrDie(path, text string) {
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		die(99, err.Error())
	}
}

func appendFile(path, text string) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err == nil {
		_, err = io.WriteString(f, text)
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		die(99, err.Error())
	}
}

// stopSignal is how CloudFerry asks a program to end: Ctrl+Break arrives as
// os.Interrupt on Windows.
func stopSignal() os.Signal {
	if runtime.GOOS == "windows" {
		return os.Interrupt
	}
	return syscall.SIGTERM
}

const encryptedHead = "# Encrypted rclone configuration File\n\nRCLONE_ENCRYPT_V0:\n"

func isEncrypted(cfg string) bool {
	b, _ := os.ReadFile(cfg)
	return strings.Contains(string(b), "RCLONE_ENCRYPT_V0")
}

// encryptFake and decryptFake stand in for rclone's encryption of its config,
// with a reversible body. Like a shell script, they fail in silence when the
// file cannot be written.
func encryptFake(cfg string) {
	b, _ := os.ReadFile(cfg)
	replaceText(cfg, encryptedHead+base64.StdEncoding.EncodeToString(b)+"\n")
}

func decryptFake(cfg string) { replaceText(cfg, decrypted(cfg)) }

// decrypted is the text of cfg after the three lines of the head.
func decrypted(cfg string) string {
	b, _ := os.ReadFile(cfg)
	parts := strings.SplitN(string(b), "\n", 4)
	text, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(parts[len(parts)-1]))
	return string(text)
}

func replaceText(path, text string) {
	if os.WriteFile(path+".new", []byte(text), 0o600) == nil {
		_ = os.Rename(path+".new", path)
	}
}

// withoutSection is the config text without the section [name].
func withoutSection(text, name string) string {
	var out strings.Builder
	skip := false
	for _, line := range strings.SplitAfter(text, "\n") {
		if strings.HasPrefix(line, "[") {
			skip = strings.TrimRight(line, "\r\n") == "["+name+"]"
		}
		if !skip {
			out.WriteString(line)
		}
	}
	return out.String()
}

// lockConfig makes cfg a file that cannot be written again, also after the
// process that locks it has ended: by a folder that is read-only, or on Windows
// by rules that deny to write it. unlockConfig, for the end of the test, undoes
// it.
func lockConfig(cfg string) {
	if runtime.GOOS == "windows" {
		icacls(filepath.Dir(cfg), "/deny", "*S-1-1-0:(WD,AD,DC)")
		icacls(cfg, "/deny", "*S-1-1-0:(WD,AD,DE)")
		return
	}
	_ = os.Chmod(filepath.Dir(cfg), 0o500)
}

func unlockConfig(cfg string) {
	if runtime.GOOS == "windows" {
		icacls(filepath.Dir(cfg), "/remove:d", "*S-1-1-0")
		icacls(cfg, "/remove:d", "*S-1-1-0")
		return
	}
	_ = os.Chmod(filepath.Dir(cfg), 0o700)
}

// icacls changes the rules of a file of Windows. One that fails shows in the
// test: the config is written all the same.
func icacls(path string, args ...string) {
	_ = exec.Command("icacls", append([]string{path}, args...)...).Run()
}

// deniedText is what the system says about a file that cannot be written.
func deniedText() string {
	if runtime.GOOS == "windows" {
		return "Access is denied"
	}
	return "permission denied"
}
