package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/ArkanArsalan/CloudFerry/api"
)

const cloudFolderSynopsis = `cloudferry cloud-folder rename [--config file] <pair> "<new name>"
       cloudferry cloud-folder switch [--config file] <pair> "<name>"`

// cmdCloudFolder renames the pair's iCloud folder, or makes the pair use
// another one (D-054). Both need the running daemon. Neither deletes a file.
func cmdCloudFolder(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintf(stdout, "Usage: %s\n\n"+
			"rename: the folder is renamed in the cloud (only when the cloud can do it in one step);\n"+
			"        your files stay inside it and nothing is compared again.\n"+
			"switch: use another folder (created if missing, merged after a check if it exists).\n"+
			"        The old folder stays in the cloud untouched. Every switched-on folder is checked again.\n", cloudFolderSynopsis)
		return 0
	}
	cmd := args[0]
	if cmd != "rename" && cmd != "switch" {
		fmt.Fprintf(stderr, "cloudferry cloud-folder: unknown subcommand %q\nUsage: %s\n", cmd, cloudFolderSynopsis)
		return 2
	}
	fs, cfgFlag := cmdFlags("cloud-folder " + cmd)
	rest, code, done := parseArgs(fs, "cloud-folder "+cmd, cloudFolderSynopsis, args[1:], 2, 2, stdout, stderr)
	if done {
		return code
	}
	s, code := loadSetup("cloud-folder", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	p, err := s.pair(rest[0])
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry cloud-folder: %v\n", err)
		return 1
	}
	cl := &api.Client{SocketPath: api.SocketPath(s.env.Dirs.Runtime)}
	call := cl.CloudFolderRename
	if cmd == "switch" {
		call = cl.CloudFolderSwitch
	}
	res, err := call(p.Name, rest[1])
	if err != nil {
		switch {
		case errors.Is(err, api.ErrNoDaemon):
			fmt.Fprintln(stderr, "cloudferry cloud-folder: cloudferry is not running; start it with `cloudferry run` or `cloudferry service install`")
		case errors.Is(err, api.ErrRenameUnsupported):
			fmt.Fprintf(stderr, "cloudferry cloud-folder: %v\n(Try: cloudferry cloud-folder switch %s %q)\n", err, p.Name, rest[1])
		default:
			fmt.Fprintf(stderr, "cloudferry cloud-folder: %v\n", err)
		}
		return 1
	}
	if cmd == "rename" {
		fmt.Fprintf(stdout, "pair %s: the %s folder is now %q; your files and sync records moved with it\n", p.Name, cloudName(p.Provider), res.CloudFolder)
	} else {
		fmt.Fprintf(stdout, "pair %s now uses the %[2]s folder %[3]q. Every folder that was on is checked again; nothing is deleted and the old %[2]s folder is untouched\n", p.Name, cloudName(p.Provider), res.CloudFolder)
	}
	return 0
}
