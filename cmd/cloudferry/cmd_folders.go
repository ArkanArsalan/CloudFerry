package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
)

const foldersUsageText = `Usage: cloudferry folders <list|enable|disable|on|off>

  <pair>                               list the top-level folders and whether each syncs
  enable [--yes] [--off a,b] <pair>   sync folder by folder; the folders named by --off stay off
  disable [--yes] [--include-off a,b] <pair>
                                       sync the whole pair again; every folder that is off must be
                                       named by --include-off (it is compared first, both versions kept)
  on [--yes] <pair> <folder>           switch a folder on (shows what will happen first)
  off [--remove-local] <pair> <folder> stop syncing a folder; the cloud copy is not touched,
                                       --remove-local moves the local copy into the trash
  home <pair>                          list the folders of your home folder (e.g. Documents) and whether each syncs
  home on [--yes] <pair> <folder>      sync ` + usageHomeFolder + ` two-way with <cloud folder>/<folder>, in place
  home off <pair> <folder>             stop syncing it; ` + usageHomeFolder + ` and the cloud copy are never touched
  home files on|off [--yes] <pair>     (home mode pairs) sync only the visible files directly in your home folder

These commands need the running CloudFerry. A pair that is named like one of
the words above can be listed with the app. Every command takes --config <file>.
`

const (
	foldersListSynopsis    = "cloudferry folders [--config file] <pair>"
	foldersEnableSynopsis  = "cloudferry folders enable [--yes] [--off a,b] [--config file] <pair>"
	foldersDisableSynopsis = "cloudferry folders disable [--yes] [--include-off a,b] [--config file] <pair>"
	foldersOnSynopsis      = "cloudferry folders on [--yes] [--config file] <pair> <folder>"
	foldersOffSynopsis     = "cloudferry folders off [--remove-local] [--config file] <pair> <folder>"
	homeListSynopsis       = "cloudferry folders home [--config file] <pair>"
	homeOnSynopsis         = "cloudferry folders home on [--yes] [--config file] <pair> <folder>"
	homeOffSynopsis        = "cloudferry folders home off [--config file] <pair> <folder>"
	homeFilesSynopsis      = "cloudferry folders home files on|off [--yes] [--config file] <pair>"
)

func cmdFolders(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = io.WriteString(stderr, foldersUsageText) // not Fprint: vet reads "%USERPROFILE%" as a directive
		return 2
	}
	switch args[0] {
	case "help":
		_, _ = io.WriteString(stdout, foldersUsageText)
		return 0
	case "enable":
		return foldersEnable(args[1:], stdout, stderr)
	case "disable":
		return foldersDisable(args[1:], stdout, stderr)
	case "on":
		return foldersOn(args[1:], stdout, stderr)
	case "off":
		return foldersOff(args[1:], stdout, stderr)
	case "home":
		return foldersHome(args[1:], stdout, stderr)
	}
	return foldersList(args, stdout, stderr)
}

// foldersClient finds the pair in the config and returns the API client.
func foldersClient(cmd, cfgFlag, pair string, stderr io.Writer) (*api.Client, config.Pair, int) {
	s, code := loadSetup(cmd, cfgFlag, stderr)
	if s == nil {
		return nil, config.Pair{}, code
	}
	p, err := s.pair(pair)
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry %s: %v\n", cmd, err)
		return nil, config.Pair{}, 1
	}
	return &api.Client{SocketPath: api.SocketPath(s.env.Dirs.Runtime)}, p, 0
}

func foldersFail(cmd string, err error, stderr io.Writer) int {
	if errors.Is(err, api.ErrNoDaemon) {
		fmt.Fprintf(stderr, "cloudferry %s: cloudferry is not running; start it with `cloudferry run` or `cloudferry service install`\n", cmd)
	} else {
		fmt.Fprintf(stderr, "cloudferry %s: %v\n", cmd, err)
	}
	return 1
}

func foldersList(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("folders")
	rest, code, done := parseArgs(fs, "folders", foldersListSynopsis, args, 1, 1, stdout, stderr)
	if done {
		return code
	}
	cl, p, code := foldersClient("folders", *cfgFlag, rest[0], stderr)
	if cl == nil {
		return code
	}
	l, err := cl.Folders(p.Name)
	if err != nil {
		return foldersFail("folders", err, stderr)
	}
	if l.Mode != "units" {
		fmt.Fprintf(stdout, "Pair %s syncs as a whole: every folder below is synced. Run \"cloudferry folders enable %s\" to choose folders.\n", p.Name, p.Name)
	} else {
		fmt.Fprintf(stdout, "Pair %s syncs folder by folder.\n", p.Name)
	}
	if len(l.Folders) == 0 {
		fmt.Fprintln(stdout, "  no folders")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "  FOLDER\tWHERE\tSTATE\tNOTE")
	for _, f := range l.Folders {
		note := f.Reason
		if note == "" && f.Outcome != "" && f.Outcome != "OK" {
			note = "last sync: " + f.Outcome
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", f.Name, f.Where, f.State, note)
	}
	tw.Flush()
	return 0
}

func foldersEnable(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("folders enable")
	offFlag := fs.String("off", "", "comma-separated folders to leave off")
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	rest, code, done := parseArgs(fs, "folders enable", foldersEnableSynopsis, args, 1, 1, stdout, stderr)
	if done {
		return code
	}
	var off []string
	for _, n := range strings.Split(*offFlag, ",") {
		if n = strings.TrimSpace(n); n != "" {
			off = append(off, n)
		}
	}
	cl, p, code := foldersClient("folders enable", *cfgFlag, rest[0], stderr)
	if cl == nil {
		return code
	}
	if !*yes {
		fmt.Fprintf(stdout, "Pair %s will sync folder by folder. You can go back with: cloudferry folders disable.\nIt is synced once first, then every folder is checked on both sides. Continue? [y/N] ", p.Name)
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(stdout, "Not changed. The pair still syncs as a whole.")
			return 1
		}
	}
	fmt.Fprintf(stdout, "Syncing pair %s once, then checking every folder on both sides ...\n", p.Name)
	r, err := cl.FoldersEnable(p.Name, off)
	if err != nil {
		return foldersFail("folders enable", err, stderr)
	}
	fmt.Fprintf(stdout, "Pair %s now syncs folder by folder. Nothing was copied, renamed or deleted.\n", p.Name)
	fmt.Fprintf(stdout, "  on:  %s\n", orNone(r.Linked))
	fmt.Fprintf(stdout, "  off: %s\n", orNone(r.Off))
	fmt.Fprintf(stdout, "New folders are not synced until you switch them on (\"cloudferry folders on %s <folder>\").\n", p.Name)
	return 0
}

func foldersDisable(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("folders disable")
	incFlag := fs.String("include-off", "", "comma-separated off or new folders that become part of the whole sync")
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	rest, code, done := parseArgs(fs, "folders disable", foldersDisableSynopsis, args, 1, 1, stdout, stderr)
	if done {
		return code
	}
	var inc []string
	for _, n := range strings.Split(*incFlag, ",") {
		if n = strings.TrimSpace(n); n != "" {
			inc = append(inc, n)
		}
	}
	cl, p, code := foldersClient("folders disable", *cfgFlag, rest[0], stderr)
	if cl == nil {
		return code
	}
	if !*yes {
		fmt.Fprintf(stdout, "Pair %s will sync as a whole again: every folder in it is synced.\n", p.Name)
		if len(inc) > 0 {
			fmt.Fprintf(stdout, "The folders that are off now (%s) are compared with the cloud first. Files that differ keep both versions (your copy is renamed); nothing is deleted.\n", strings.Join(inc, ", "))
		}
		fmt.Fprint(stdout, "The pair is synced once first. Continue? [y/N] ")
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(stdout, "Not changed. The pair still syncs folder by folder.")
			return 1
		}
	}
	fmt.Fprintf(stdout, "Syncing pair %s once, then comparing both sides ...\n", p.Name)
	r, err := cl.FoldersDisable(p.Name, inc)
	if err != nil {
		return foldersFail("folders disable", err, stderr)
	}
	fmt.Fprintf(stdout, "Pair %s syncs as a whole again.\n", p.Name)
	if len(r.Included) > 0 {
		fmt.Fprintf(stdout, "  now part of the sync: %s\n", strings.Join(r.Included, ", "))
	}
	return 0
}

func orNone(l []string) string {
	if len(l) == 0 {
		return "(none)"
	}
	return strings.Join(l, ", ")
}

func foldersOn(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("folders on")
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	rest, code, done := parseArgs(fs, "folders on", foldersOnSynopsis, args, 2, 2, stdout, stderr)
	if done {
		return code
	}
	cl, p, code := foldersClient("folders on", *cfgFlag, rest[0], stderr)
	if cl == nil {
		return code
	}
	folder := rest[1]
	fmt.Fprintf(stdout, "Checking what differs in folder %s ...\n", folder)
	pv, err := cl.FolderPreview(p.Name, folder)
	if err != nil {
		return foldersFail("folders on", err, stderr)
	}
	printFolderPreview(stdout, folder, pv)
	if !*yes {
		fmt.Fprint(stdout, "Switch on now? [y/N] ")
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintf(stdout, "Not switched on. No files were uploaded, downloaded, renamed or deleted (the small marker file .cloudferry-marker was added to the folder).\n")
			return 1
		}
	}
	if _, err := cl.FolderApply(p.Name, folder, pv.Token); err != nil {
		return foldersFail("folders on", err, stderr)
	}
	fmt.Fprintf(stdout, "Folder %s is on; the pair syncs it now.\n", folder)
	return 0
}

func printFolderPreview(w io.Writer, folder string, pv api.LinkPreview) {
	fmt.Fprintf(w, "\nSwitching on folder %s\n  This computer: %s\n  Cloud:         %s\n", folder, pv.Local, pv.Remote)
	fmt.Fprintf(w, "\n  %d file(s) will be uploaded to the cloud:\n", pv.UploadCount)
	printList(w, pv.Uploads)
	fmt.Fprintf(w, "  %d file(s) will be downloaded to this computer:\n", pv.DownloadCount)
	printList(w, pv.Downloads)
	fmt.Fprintf(w, "  %d file(s) exist on both sides with different content. Both versions are kept:\n", pv.RenameCount)
	for _, r := range pv.Renames {
		fmt.Fprintf(w, "    %s: your local copy becomes %s, the cloud copy keeps the name %s\n", r.Path, r.LocalBecomes, r.Path)
	}
	fmt.Fprintf(w, "  %d file(s) are identical on both sides.\n", pv.Identical)
	if pv.SizeOnly {
		fmt.Fprintln(w, "\n  WARNING: the cloud offers no checksums, so files were compared by size only.")
	}
	fmt.Fprintln(w, "\nFiles you deleted on one side while the folder was off come back from the other side. Nothing is deleted.")
}

func foldersOff(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("folders off")
	rm := fs.Bool("remove-local", false, "move the local folder into the trash")
	rest, code, done := parseArgs(fs, "folders off", foldersOffSynopsis, args, 2, 2, stdout, stderr)
	if done {
		return code
	}
	cl, p, code := foldersClient("folders off", *cfgFlag, rest[0], stderr)
	if cl == nil {
		return code
	}
	r, err := cl.FolderOff(p.Name, rest[1], *rm)
	if err != nil {
		return foldersFail("folders off", err, stderr)
	}
	fmt.Fprintf(stdout, "Folder %s is off. The cloud copy was not touched.\n", rest[1])
	if r.RemovedLocal {
		fmt.Fprintf(stdout, "The local folder was moved into the trash (run %s): \"cloudferry trash list %s\" shows it, \"cloudferry trash restore\" brings files back.\n", r.TrashRun, p.Name)
	} else {
		fmt.Fprintln(stdout, "The local copy was kept.")
	}
	if r.Unblocked {
		fmt.Fprintf(stdout, "Pair %s was blocked by the delete guard because of this folder; it is back to normal and a normal sync was requested.\n", p.Name)
	}
	if r.Warning != "" {
		fmt.Fprintf(stdout, "Note: %s\n", r.Warning)
	}
	return 0
}

// foldersHome handles "cloudferry folders home ..." (D-046).
func foldersHome(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "on":
			return homeOn(args[1:], stdout, stderr)
		case "off":
			return homeOff(args[1:], stdout, stderr)
		case "files":
			if len(args) > 1 && (args[1] == "on" || args[1] == "off") {
				return homeFiles(args[1] == "on", args[2:], stdout, stderr)
			}
		}
	}
	fs, cfgFlag := cmdFlags("folders home")
	rest, code, done := parseArgs(fs, "folders home", homeListSynopsis, args, 1, 1, stdout, stderr)
	if done {
		return code
	}
	cl, p, code := foldersClient("folders home", *cfgFlag, rest[0], stderr)
	if cl == nil {
		return code
	}
	l, err := cl.HomeFolders(p.Name)
	if err != nil {
		return foldersFail("folders home", err, stderr)
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "FOLDER\tSTATE\tNOTE")
	if l.RootFiles != nil {
		fmt.Fprintf(tw, "(files in your home folder)\t%s\t%d file(s)\n", l.RootFiles.State, l.RootFiles.Count)
	}
	for _, f := range l.Folders {
		note := f.Reason
		if note == "" && f.Outcome != "" && f.Outcome != "OK" {
			note = "last sync: " + f.Outcome
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", f.Name, f.State, note)
	}
	tw.Flush()
	return 0
}

func homeOn(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("folders home on")
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	rest, code, done := parseArgs(fs, "folders home on", homeOnSynopsis, args, 2, 2, stdout, stderr)
	if done {
		return code
	}
	cl, p, code := foldersClient("folders home on", *cfgFlag, rest[0], stderr)
	if cl == nil {
		return code
	}
	folder := rest[1]
	fmt.Fprintf(stdout, "Checking what differs in %s ...\n", units.HomeName(folder))
	pv, err := cl.HomeFolderPreview(p.Name, folder)
	if err != nil {
		return foldersFail("folders home on", err, stderr)
	}
	printFolderPreview(stdout, folder, pv)
	if !*yes {
		fmt.Fprint(stdout, "Switch on now? [y/N] ")
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintf(stdout, "Not switched on. No files were uploaded, downloaded, renamed or deleted (the small marker file .cloudferry-marker was added to the folder).\n")
			return 1
		}
	}
	if _, err := cl.HomeFolderApply(p.Name, folder, pv.Token); err != nil {
		return foldersFail("folders home on", err, stderr)
	}
	fmt.Fprintf(stdout, "Setting up %s in the background (first sync); you can stop waiting with Ctrl-C, the daemon carries on.\n", units.HomeName(folder))
	if err := waitLink(cl, p.Name, folder); err != nil {
		return foldersFail("folders home on", err, stderr)
	}
	fmt.Fprintf(stdout, "%s is on; the pair syncs it now.\n", units.HomeName(folder))
	return 0
}

func homeOff(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("folders home off")
	rest, code, done := parseArgs(fs, "folders home off", homeOffSynopsis, args, 2, 2, stdout, stderr)
	if done {
		return code
	}
	cl, p, code := foldersClient("folders home off", *cfgFlag, rest[0], stderr)
	if cl == nil {
		return code
	}
	if _, err := cl.HomeFolderOff(p.Name, rest[1]); err != nil {
		return foldersFail("folders home off", err, stderr)
	}
	fmt.Fprintf(stdout, "%s is off. It and the cloud copy were not touched.\n", units.HomeName(rest[1]))
	return 0
}

// homeFiles handles "cloudferry folders home files on|off <pair>" (D-048).
func homeFiles(on bool, args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("folders home files")
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	rest, code, done := parseArgs(fs, "folders home files", homeFilesSynopsis, args, 1, 1, stdout, stderr)
	if done {
		return code
	}
	cl, p, code := foldersClient("folders home files", *cfgFlag, rest[0], stderr)
	if cl == nil {
		return code
	}
	if !on {
		if _, err := cl.HomeFilesOff(p.Name); err != nil {
			return foldersFail("folders home files", err, stderr)
		}
		fmt.Fprintln(stdout, "The files in your home folder are off. Nothing was touched on either side.")
		return 0
	}
	fmt.Fprintln(stdout, "Checking what differs in the files directly in your home folder ...")
	pv, err := cl.HomeFilesPreview(p.Name)
	if err != nil {
		return foldersFail("folders home files", err, stderr)
	}
	printFolderPreview(stdout, "(files in your home folder)", pv)
	if !*yes {
		fmt.Fprint(stdout, "Switch on now? [y/N] ")
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(stdout, "Not switched on. No files were uploaded, downloaded, renamed or deleted.")
			return 1
		}
	}
	if _, err := cl.HomeFilesApply(p.Name, pv.Token); err != nil {
		return foldersFail("folders home files", err, stderr)
	}
	fmt.Fprintln(stdout, "Setting up the files in your home folder in the background (first sync); you can stop waiting with Ctrl-C, the daemon carries on.")
	if err := waitLink(cl, p.Name, ""); err != nil {
		return foldersFail("folders home files", err, stderr)
	}
	fmt.Fprintln(stdout, "The files in your home folder are on; the pair syncs them now.")
	return 0
}

// waitLink waits until the first link of a home folder ("" = the files directly
// in the home folder) has ended: nil if it is on, otherwise the note why not.
func waitLink(cl *api.Client, pair, folder string) error {
	for {
		l, err := cl.HomeFolders(pair)
		if err != nil {
			return err
		}
		state, note := "off", ""
		if folder == "" && l.RootFiles != nil {
			state, note = l.RootFiles.State, l.RootFiles.Note
		}
		for _, f := range l.Folders {
			if folder != "" && f.Name == folder {
				state, note = f.State, f.Note
			}
		}
		switch state {
		case "on":
			return nil
		case "off":
			if note == "" {
				note = "it was not switched on"
			}
			return errors.New(note)
		}
		time.Sleep(time.Second)
	}
}
