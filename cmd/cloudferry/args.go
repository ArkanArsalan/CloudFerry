package main

import (
	"flag"
	"fmt"
	"io"
	"strings"
)

// newFlagSet returns a FlagSet that prints nothing by itself; callers print
// the parse error with the command name in front.
func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	return fs
}

// parseArgs parses args for one command (D-020). The number of positional
// arguments must be between minArgs and maxArgs, and none may look like a
// flag: Go stops flag parsing at the first positional argument, so a flag
// after it would otherwise be taken silently as a name. Help goes to stdout
// with code 0, errors to stderr with code 2.
func parseArgs(fs *flag.FlagSet, name, synopsis string, args []string, minArgs, maxArgs int, stdout, stderr io.Writer) (rest []string, code int, done bool) {
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			fmt.Fprintf(stdout, "Usage: %s\n", synopsis)
			fs.SetOutput(stdout)
			fs.PrintDefaults()
			fs.SetOutput(io.Discard)
			return nil, 0, true
		}
		fmt.Fprintf(stderr, "cloudferry %s: %v\n", name, err)
		return nil, 2, true
	}
	rest = fs.Args()
	flagLike := func(a string) bool { return strings.HasPrefix(a, "-") && a != "-" }
	if len(rest) > maxArgs {
		if extra := rest[maxArgs]; !flagLike(extra) {
			fmt.Fprintf(stderr, "cloudferry %s: unexpected argument %q\nUsage: %s\n", name, extra, synopsis)
			return nil, 2, true
		}
	}
	for _, a := range rest {
		if flagLike(a) {
			fmt.Fprintf(stderr, "cloudferry %s: flags must come before arguments (got %q after an argument)\nUsage: %s\n", name, a, synopsis)
			return nil, 2, true
		}
	}
	if len(rest) < minArgs {
		fmt.Fprintf(stderr, "cloudferry %s: missing argument\nUsage: %s\n", name, synopsis)
		return nil, 2, true
	}
	return rest, 0, false
}

// parseNoArgs parses args for a command that takes no flags or arguments.
func parseNoArgs(name string, args []string, stdout, stderr io.Writer) (code int, done bool) {
	_, code, done = parseArgs(newFlagSet("cloudferry "+name), name, "cloudferry "+name, args, 0, 0, stdout, stderr)
	return code, done
}
