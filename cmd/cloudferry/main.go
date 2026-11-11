// Command cloudferry carries your files between your cloud and your desktop, both ways.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
)

// version is injected at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

const usageText = `Usage: cloudferry <command>

Commands:
  version   print the version
  help      show this help
`

func usage(w io.Writer) {
	fmt.Fprint(w, usageText)
}

// newFlagSet returns a FlagSet that prints nothing by itself; callers print
// the parse error with the command name in front.
func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	return fs
}

// parseNoArgs parses args for a command that takes no flags or arguments.
// It returns done=true with the exit code when the command must stop.
func parseNoArgs(name string, args []string, stdout, stderr io.Writer) (code int, done bool) {
	fs := newFlagSet("cloudferry " + name)
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			fmt.Fprintf(stdout, "Usage: cloudferry %s\n", name)
			return 0, true
		}
		fmt.Fprintf(stderr, "cloudferry %s: %v\n", name, err)
		return 2, true
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "cloudferry %s: unexpected argument %q\n", name, fs.Arg(0))
		return 2, true
	}
	return 0, false
}

func cmdVersion(args []string, stdout, stderr io.Writer) int {
	if code, done := parseNoArgs("version", args, stdout, stderr); done {
		return code
	}
	fmt.Fprintf(stdout, "cloudferry %s\n", version)
	return 0
}

func cmdHelp(args []string, stdout, stderr io.Writer) int {
	if code, done := parseNoArgs("help", args, stdout, stderr); done {
		return code
	}
	usage(stdout)
	return 0
}

// run dispatches the subcommand in args and returns the process exit code.
func run(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("cloudferry")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			usage(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "cloudferry: %v\n\n", err)
		usage(stderr)
		return 2
	}
	rest := fs.Args()
	if len(rest) == 0 {
		usage(stderr)
		return 2
	}
	switch rest[0] {
	case "version":
		return cmdVersion(rest[1:], stdout, stderr)
	case "help":
		return cmdHelp(rest[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "cloudferry: unknown command %q\n\n", rest[0])
		usage(stderr)
		return 2
	}
}
