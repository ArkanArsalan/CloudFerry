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
  link [--yes] <pair>              first link of a pair: preview, confirm, then link
  run                              run the sync daemon in the foreground
  sync [--confirm-deletes] [pair]  sync now (asks the running daemon, or syncs once)
  login <pair>                     sign in to the cloud (CloudFerry's own rclone config)
  signout <pair>                   sign out of the cloud: stop syncing, keep every file and folder
  auth status [pair]               sign-in state and age
  keyring status                   is the rclone config encrypted, is its key readable
  status [pair]                    show the state of every pair
  pause <pair>                     stop syncing a pair (changes are still recorded)
  resume <pair>                    start syncing a pair again
  log [--pair p] [--kind k] [-n 50] [text]
                                   show what was synced, deleted, in conflict or failed
  watch                            print live events (for testing)
  folders <pair> | enable | on | off | home
                                   choose which folders sync (home: ~/Documents etc.)
  cloud-folder rename|switch <pair> <name>
                                   rename the cloud folder, or use another one
  cloud ls|get|put|mkdir|mv|cp|rm  list and manage files of your whole cloud drive
  trash list|restore|empty         look into the local trash, restore or empty it
  service install|uninstall|refresh|status
                                   run in the background (systemd user service)
  integration install|uninstall|status
                                   Nautilus emblems, column and right-click actions
  version                          print the version
  help                             show this help

Every command takes --config <file> (default ~/.config/cloudferry/config.toml).
Run "cloudferry <command> --help" for details.
`

func usage(w io.Writer) {
	fmt.Fprint(w, usageText)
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
	case "login":
		return cmdLogin(rest[1:], stdout, stderr)
	case "signout":
		return cmdSignOut(rest[1:], stdout, stderr)
	case "auth":
		return cmdAuth(rest[1:], stdout, stderr)
	case "keyring":
		return cmdKeyring(rest[1:], stdout, stderr)
	case "internal": // hidden: commands rclone runs
		return cmdInternal(rest[1:], stdout, stderr)
	case "link":
		return cmdLink(rest[1:], stdout, stderr)
	case "run":
		return cmdRun(rest[1:], stdout, stderr)
	case "sync":
		return cmdSync(rest[1:], stdout, stderr)
	case "status":
		return cmdStatus(rest[1:], stdout, stderr)
	case "pause":
		return cmdPause(rest[1:], stdout, stderr)
	case "resume":
		return cmdResume(rest[1:], stdout, stderr)
	case "log":
		return cmdLog(rest[1:], stdout, stderr)
	case "watch":
		return cmdWatch(rest[1:], stdout, stderr)
	case "trash":
		return cmdTrash(rest[1:], stdout, stderr)
	case "folders":
		return cmdFolders(rest[1:], stdout, stderr)
	case "cloud-folder":
		return cmdCloudFolder(rest[1:], stdout, stderr)
	case "cloud":
		return cmdCloud(rest[1:], stdout, stderr)
	case "service":
		return cmdService(rest[1:], stdout, stderr)
	case "integration":
		return cmdIntegration(rest[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "cloudferry: unknown command %q\n\n", rest[0])
		usage(stderr)
		return 2
	}
}
