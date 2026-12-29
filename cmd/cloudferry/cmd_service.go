package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// serviceOps is the platform's background-service control (FR-15).
type serviceOps = platform.ServiceManager

// newService is replaced in tests.
var newService = func() (serviceOps, error) { return platform.Current().Service() }

const serviceUsageText = `Usage: cloudferry service <install|uninstall|refresh|status>

  install     write and start the systemd user service "cloudferry.service"
  uninstall   stop and remove it
  refresh     rewrite its unit file after an update; start and enable nothing
  status      show whether it is enabled and running

Logs: journalctl --user -u cloudferry -f
`

func cmdService(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, serviceUsageText)
		return 2
	}
	switch args[0] {
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, serviceUsageText)
		return 0
	case "install", "uninstall", "refresh", "status":
		name := args[0]
		if code, done := parseNoArgs("service "+name, args[1:], stdout, stderr); done {
			return code
		}
		svc, err := newService()
		if err != nil {
			fmt.Fprintf(stderr, "cloudferry service %s: %v\n", name, err)
			return 1
		}
		return map[string]func(serviceOps, io.Writer, io.Writer) int{
			"install": serviceInstall, "uninstall": serviceUninstall, "refresh": serviceRefresh, "status": serviceStatus,
		}[name](svc, stdout, stderr)
	}
	fmt.Fprintf(stderr, "cloudferry service: unknown command %q\n\n%s", args[0], serviceUsageText)
	return 2
}

func serviceInstall(svc serviceOps, stdout, stderr io.Writer) int {
	if p := firstExisting(systemUnitPaths); p != "" {
		resetStartup(svc, stderr)
		fmt.Fprintf(stdout, "Not needed: the CloudFerry package already provides the user service (%s).\n", p)
		fmt.Fprintln(stdout, "Start it with: systemctl --user enable --now cloudferry.service")
		fmt.Fprintln(stdout, "(A per-user copy from an earlier \"service install\" would shadow it: remove that with \"cloudferry service uninstall\".)")
		return 0
	}
	// The unit runs plain "cloudferry run", so it uses the default config.
	s, code := loadSetupWith("service install", "", stderr, config.LoadDaemon)
	if s == nil {
		return code
	}
	if len(s.cfg.Pairs) == 0 {
		fmt.Fprintln(stdout, "No folders set up yet: open the CloudFerry app (cloudferry-app) to connect iCloud, OneDrive or Google Drive.")
	}
	linked := false
	for _, p := range s.cfg.Pairs {
		if st, err := readState(s.paths(p.Name).State); err == nil && st.Linked {
			linked = true
		}
	}
	exe, err := ownPath()
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry service install: cannot find this program's path: %v\n", err)
		return 1
	}
	resetStartup(svc, stderr) // before Install: the daemon it starts reads the choice
	if err := svc.Install(exe); err != nil {
		fmt.Fprintf(stderr, "cloudferry service install: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "CloudFerry now runs as the systemd user service cloudferry.service (%s run).\n", exe)
	fmt.Fprintln(stdout, "It starts at login and restarts if it fails.")
	if !linked && len(s.cfg.Pairs) > 0 {
		fmt.Fprintln(stdout, "Warning: no pair is linked yet, so nothing is synced. Run \"cloudferry link <pair>\", then \"systemctl --user restart cloudferry\".")
	}
	fmt.Fprintln(stdout, "See the logs with: journalctl --user -u cloudferry -f")
	return 0
}

func serviceUninstall(svc serviceOps, stdout, stderr io.Writer) int {
	if err := svc.Uninstall(); err != nil {
		fmt.Fprintf(stderr, "cloudferry service uninstall: %v\n", err)
		return 1
	}
	if err := svc.RemoveTrayAutostart(); err != nil {
		fmt.Fprintf(stderr, "cloudferry service uninstall: warning: cannot remove the autostart entry of the app: %v\n", err)
	}
	fmt.Fprintln(stdout, "The CloudFerry service is stopped and removed. Your files and config are untouched.")
	return 0
}

// serviceRefresh is what an update runs in place of "install": the start-at-login
// choice stays and nothing is started.
func serviceRefresh(svc serviceOps, stdout, stderr io.Writer) int {
	if p := firstExisting(systemUnitPaths); p != "" {
		fmt.Fprintf(stdout, "Nothing to do: the CloudFerry package provides the user service (%s).\n", p)
		return 0
	}
	exe, err := ownPath()
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry service refresh: cannot find this program's path: %v\n", err)
		return 1
	}
	written, err := svc.Refresh(exe)
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry service refresh: %v\n", err)
		return 1
	}
	if !written {
		fmt.Fprintln(stdout, "Nothing to do: there is no cloudferry.service unit written by CloudFerry; any other unit file is left as it is.")
		return 0
	}
	fmt.Fprintf(stdout, "Updated the unit file of cloudferry.service (%s run).\n", exe)
	return 0
}

// ownPath is the running program, with symlinks resolved.
func ownPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

func serviceStatus(svc serviceOps, stdout, stderr io.Writer) int {
	out, err := svc.Status()
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry service status: %v\n", err)
		return 1
	}
	fmt.Fprint(stdout, out)
	if p := firstExisting(systemUnitPaths); p != "" {
		fmt.Fprintf(stdout, "unit file: %s (provided by the package)\n", p)
	}
	return 0
}
