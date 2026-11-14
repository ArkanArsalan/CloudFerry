package main

import (
	"fmt"
	"io"

	nautilusext "github.com/ArkanArsalan/CloudFerry/integrations/nautilus"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// newFileManager is replaced in tests.
var newFileManager = func() (platform.FileManager, error) { return platform.Current().FileManager() }

const integrationUsageText = `Usage: cloudferry integration <install|uninstall|status>

  install     add sync status emblems, a "Sync status" column and right-click actions to Nautilus
  uninstall   remove them (only files CloudFerry wrote)
  status      show whether the Nautilus extension is installed and up to date
`

func embeddedExt() platform.FileManagerExt {
	return platform.FileManagerExt{Script: nautilusext.Script(), Icons: nautilusext.Icons()}
}

func cmdIntegration(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, integrationUsageText)
		return 2
	}
	switch args[0] {
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, integrationUsageText)
		return 0
	case "install", "uninstall", "status":
		name := args[0]
		if code, done := parseNoArgs("integration "+name, args[1:], stdout, stderr); done {
			return code
		}
		fm, err := newFileManager()
		if err != nil {
			fmt.Fprintf(stderr, "cloudferry integration %s: %v\n", name, err)
			return 1
		}
		ext := embeddedExt()
		switch name {
		case "install":
			if p := firstExisting(systemNautilusPaths); p != "" {
				fmt.Fprintf(stdout, "Not needed: the CloudFerry package already provides the Nautilus extension (%s).\n", p)
				fmt.Fprintln(stdout, "Run \"nautilus -q\" and open Nautilus again if it does not show the emblems yet.")
				return 0
			}
			steps, err := fm.Install(ext)
			if err != nil {
				fmt.Fprintf(stderr, "cloudferry integration install: %v\n", err)
				return 1
			}
			fmt.Fprintln(stdout, "The CloudFerry Nautilus extension is installed. Next:")
			for i, s := range steps {
				fmt.Fprintf(stdout, "  %d. %s\n", i+1, s)
			}
			fmt.Fprintln(stdout, "CloudFerry does not install packages or restart Nautilus for you.")
		case "uninstall":
			removed, skipped, err := fm.Uninstall(ext)
			if err != nil {
				fmt.Fprintf(stderr, "cloudferry integration uninstall: %v\n", err)
				return 1
			}
			for _, p := range removed {
				fmt.Fprintf(stdout, "removed %s\n", p)
			}
			for _, p := range skipped {
				fmt.Fprintf(stdout, "left alone (not written by CloudFerry): %s\n", p)
			}
			if len(removed) == 0 {
				fmt.Fprintln(stdout, "Nothing to remove.")
			} else {
				fmt.Fprintln(stdout, "Run \"nautilus -q\" and open Nautilus again to unload it.")
			}
		default:
			st, err := fm.Status(ext)
			if err != nil {
				fmt.Fprintf(stderr, "cloudferry integration status: %v\n", err)
				return 1
			}
			fmt.Fprintf(stdout, "Nautilus extension: %s\n", st.State)
			if st.Host {
				fmt.Fprintln(stdout, "nautilus-python: present")
			} else {
				fmt.Fprintln(stdout, "nautilus-python: not found (sudo dnf install nautilus-python)")
			}
			if p := firstExisting(systemNautilusPaths); p != "" {
				fmt.Fprintf(stdout, "System-wide copy: %s (provided by the package)\n", p)
				if st.State != "not installed" {
					fmt.Fprintln(stdout, "A per-user copy is installed as well, so Nautilus may load the extension twice (duplicate emblems). Remove it with \"cloudferry integration uninstall\".")
				}
			}
			for _, p := range st.Foreign {
				fmt.Fprintf(stdout, "Not ours, never touched: %s\n", p)
			}
			if st.State == "outdated" {
				fmt.Fprintln(stdout, "Run \"cloudferry integration install\" to update it.")
			}
		}
		return 0
	}
	fmt.Fprintf(stderr, "cloudferry integration: unknown command %q\n\n%s", args[0], integrationUsageText)
	return 2
}
