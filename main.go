// Command teabag installs AppImages as launcher entries and manages them.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	tea "charm.land/bubbletea/v2"

	"teabag/internal/apps"
	"teabag/internal/config"
	"teabag/internal/ui"
	"teabag/internal/xdg"
)

// version is set by GoReleaser (-X main.version=...).
var version = "dev"

const usage = `teabag: install AppImages into your app launcher and manage them

Usage:
  teabag                      browse for an AppImage to install
  teabag <file.AppImage>      install an AppImage (interactive)
  teabag manage               edit or remove apps installed with teabag
  teabag list                 list apps installed with teabag
  teabag install [flags] <file.AppImage>
                              install without prompts (needs --name)
      --name NAME             launcher name (required)
      --comment TEXT          description
      --icon PATH|NAME        icon image (copied) or icon theme name
      --categories LIST       e.g. "Development;IDE;" (default "Utility;")
      --force                 overwrite or hide existing entries if needed
  teabag remove [--delete-appimage] <name|id>
                              remove an app from the launcher
  teabag cleanup              delete old system-wide entries made by older
                              teabag versions (asks for your password)
  teabag version

Entries are written to ~/.local/share/applications, which GNOME, KDE,
Vicinae and other launchers pick up without root or a logout.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return runTUI(ui.Options{Start: ui.StartBrowse}, stdout, stderr)
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	case "-v", "--version", "version":
		fmt.Fprintln(stdout, "teabag", version)
		return 0
	case "manage":
		return runTUI(ui.Options{Start: ui.StartManage}, stdout, stderr)
	case "list", "ls":
		return cmdList(stdout, stderr)
	case "install":
		return cmdInstall(args[1:], stdout, stderr)
	case "remove", "rm", "uninstall":
		return cmdRemove(args[1:], stdout, stderr)
	case "cleanup":
		return cmdCleanup(stdout, stderr)
	}
	if strings.HasPrefix(args[0], "-") || len(args) > 1 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	if _, err := os.Stat(args[0]); err != nil {
		fmt.Fprintf(stderr, "teabag: file not found: %s\n", args[0])
		return 1
	}
	return runTUI(ui.Options{Start: ui.StartFile, File: args[0]}, stdout, stderr)
}

// setup loads the config and builds a manager. Without a config file the
// default AppImage directory is used.
func setup() (config.Config, bool, *apps.Manager, error) {
	cfg, exists, err := config.Load(config.Path())
	if err != nil {
		return cfg, exists, nil, err
	}
	if !exists {
		cfg.AppImageDir = config.DefaultAppImageDir()
	}
	return cfg, exists, apps.New(cfg.AppImageDir), nil
}

func runTUI(opts ui.Options, stdout, stderr io.Writer) int {
	cfg, exists, mgr, err := setup()
	if err != nil {
		fmt.Fprintln(stderr, "teabag:", err)
		return 1
	}
	opts.Config, opts.HaveConfig, opts.Manager, opts.ConfigPath = cfg, exists, mgr, config.Path()
	final, err := tea.NewProgram(ui.New(opts)).Run()
	if err != nil {
		fmt.Fprintln(stderr, "teabag:", err)
		return 1
	}
	if m, ok := final.(ui.Model); ok && m.Summary != "" {
		fmt.Fprintln(stdout, m.Summary)
	}
	return 0
}

// parseInterspersed lets flags appear before or after positional arguments.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

func cmdInstall(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "")
	comment := fs.String("comment", "", "")
	icon := fs.String("icon", "", "")
	cats := fs.String("categories", "Utility;", "")
	force := fs.Bool("force", false, "")
	pos, err := parseInterspersed(fs, args)
	if err != nil || len(pos) != 1 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	if *name == "" {
		if _, err := os.Stat(pos[0]); err != nil {
			fmt.Fprintf(stderr, "teabag: file not found: %s\n", pos[0])
			return 1
		}
		return runTUI(ui.Options{Start: ui.StartFile, File: pos[0]}, stdout, stderr)
	}
	cfg, exists, mgr, err := setup()
	if err != nil {
		fmt.Fprintln(stderr, "teabag:", err)
		return 1
	}
	plan, err := mgr.Plan(apps.Request{Name: *name, Comment: *comment, Icon: *icon, Categories: *cats, AppImage: pos[0]})
	if err != nil {
		fmt.Fprintln(stderr, "teabag:", err)
		return 1
	}
	for _, n := range plan.Notes {
		fmt.Fprintln(stderr, "note:", n)
	}
	if len(plan.Warnings) > 0 && !*force {
		for _, w := range plan.Warnings {
			fmt.Fprintln(stderr, "warning:", w)
		}
		fmt.Fprintln(stderr, "teabag: nothing changed; rerun with --force to go ahead")
		return 1
	}
	if !exists {
		if err := config.Save(config.Path(), cfg); err != nil {
			fmt.Fprintln(stderr, "teabag: saving config:", err)
			return 1
		}
		fmt.Fprintf(stderr, "note: AppImages go to %s (change it in %s)\n", xdg.Tilde(cfg.AppImageDir), xdg.Tilde(config.Path()))
	}
	a, err := mgr.Apply(plan)
	if err != nil {
		fmt.Fprintln(stderr, "teabag:", err)
		return 1
	}
	fmt.Fprintf(stdout, "Installed %s → %s\n", a.Name, xdg.Tilde(a.EntryPath))
	return 0
}

func cmdList(stdout, stderr io.Writer) int {
	_, _, mgr, err := setup()
	if err != nil {
		fmt.Fprintln(stderr, "teabag:", err)
		return 1
	}
	list, err := mgr.List()
	if err != nil {
		fmt.Fprintln(stderr, "teabag:", err)
		return 1
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "No apps installed with teabag yet.")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tID\tAPPIMAGE\tSTATUS")
	for _, a := range list {
		var status []string
		if a.Missing {
			status = append(status, "AppImage missing (hidden in GNOME)")
		}
		if a.Kind == apps.Legacy {
			status = append(status, "old system entry")
		} else if len(a.SystemCopies) > 0 {
			status = append(status, "hides old system copy")
		}
		if len(status) == 0 {
			status = []string{"ok"}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", a.Name, a.ID, xdg.Tilde(a.AppImage), strings.Join(status, "; "))
	}
	tw.Flush()
	if n := len(mgr.Leftovers()); n > 0 {
		fmt.Fprintf(stdout, "\n%d old system entr%s can be deleted with `teabag cleanup`.\n", n, map[bool]string{true: "y", false: "ies"}[n == 1])
	}
	return 0
}

func cmdRemove(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("remove", flag.ContinueOnError)
	fs.SetOutput(stderr)
	deleteAppImage := fs.Bool("delete-appimage", false, "")
	pos, err := parseInterspersed(fs, args)
	if err != nil || len(pos) != 1 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	_, _, mgr, err := setup()
	if err != nil {
		fmt.Fprintln(stderr, "teabag:", err)
		return 1
	}
	a, err := mgr.Find(pos[0])
	if err != nil {
		fmt.Fprintln(stderr, "teabag:", err)
		return 1
	}
	res, err := mgr.Remove(a, *deleteAppImage)
	if err != nil {
		fmt.Fprintln(stderr, "teabag:", err)
		return 1
	}
	fmt.Fprintf(stdout, "Removed %s (%s) from your launcher\n", a.Name, a.ID)
	if res.DeletedAppImage {
		fmt.Fprintf(stdout, "Deleted %s\n", xdg.Tilde(a.AppImage))
	}
	if res.Masked {
		fmt.Fprintf(stdout, "Its old system entry is hidden for you; run `teabag cleanup` to delete it\n")
	}
	return 0
}

func cmdCleanup(stdout, stderr io.Writer) int {
	_, _, mgr, err := setup()
	if err != nil {
		fmt.Fprintln(stderr, "teabag:", err)
		return 1
	}
	files := mgr.Leftovers()
	if len(files) == 0 {
		fmt.Fprintln(stdout, "Nothing to clean up.")
		return 0
	}
	fmt.Fprintln(stdout, "Deleting old system entries that your per-user entries already replace:")
	for _, f := range files {
		fmt.Fprintln(stdout, "  "+f)
	}
	cmd := mgr.CleanupCommand(files)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	if err := cmd.Run(); err != nil {
		var ee interface{ ExitCode() int }
		if errors.As(err, &ee) {
			fmt.Fprintln(stderr, "teabag: cleanup was cancelled or failed; nothing else changed")
		} else {
			fmt.Fprintln(stderr, "teabag:", err)
		}
		return 1
	}
	mgr.FinishCleanup()
	fmt.Fprintln(stdout, "Done.")
	return 0
}
