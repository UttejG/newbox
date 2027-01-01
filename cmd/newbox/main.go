package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/uttejg/newbox/internal/adapter/input/tui"
	"github.com/uttejg/newbox/internal/adapter/output/catalogprovider"
	"github.com/uttejg/newbox/internal/adapter/output/checker"
	"github.com/uttejg/newbox/internal/adapter/output/detector"
	"github.com/uttejg/newbox/internal/adapter/output/pkgmgr"
	"github.com/uttejg/newbox/internal/adapter/output/runner"
	"github.com/uttejg/newbox/internal/adapter/output/statestore"
	"github.com/uttejg/newbox/internal/core/domain"
	"github.com/uttejg/newbox/internal/core/port"
	"github.com/uttejg/newbox/internal/core/service"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

// Prefer native Homebrew for both detection and execution, even before the
// user has loaded brew shellenv or when Intel Homebrew is first on PATH.
func preferHomebrew(bin string) error {
	if _, err := exec.LookPath(filepath.Join(bin, "brew")); err != nil {
		return nil
	}
	path := os.Getenv("PATH")
	if path == "" {
		return os.Setenv("PATH", bin)
	}
	return os.Setenv("PATH", bin+string(os.PathListSeparator)+path)
}

func main() {
	// Parse all global flags first so --version is always honoured, even when
	// followed by a subcommand (e.g. "newbox --version list").
	dryRun := flag.Bool("dry-run", false, "Simulate installation without executing commands")
	summary := flag.Bool("summary", false, "Print a text summary of the install plan (requires --dry-run)")
	jsonOutput := flag.Bool("json", false, "Output as JSON (use with --dry-run)")
	showVersion := flag.Bool("version", false, "Print version information")
	flag.Parse()

	if *showVersion {
		fmt.Printf("newbox %s (commit: %s, built: %s)\n", version, commit, date)
		return
	}

	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		if err := preferHomebrew("/opt/homebrew/bin"); err != nil {
			fmt.Fprintf(os.Stderr, "Error configuring Homebrew: %v\n", err)
			os.Exit(1)
		}
	}

	// Check for 'list' subcommand in the remaining (non-flag) arguments.
	if args := flag.Args(); len(args) > 0 && args[0] == "list" {
		d := &detector.SystemDetector{}
		platform, err := d.Detect()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error detecting platform: %v\n", err)
			os.Exit(1)
		}
		if err := runList(platform, args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *summary && !*dryRun {
		fmt.Fprintln(os.Stderr, "Error: --summary requires --dry-run")
		os.Exit(2)
	}
	if *jsonOutput && !*dryRun {
		fmt.Fprintln(os.Stderr, "Error: --json requires --dry-run")
		os.Exit(2)
	}

	d := &detector.SystemDetector{}
	platform, err := d.Detect()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error detecting platform: %v\n", err)
		os.Exit(1)
	}

	// Choose CommandRunner based on dry-run flag.
	var cmdRunner port.CommandRunner
	if *dryRun {
		cmdRunner = &runner.DryRunRunner{}
	} else {
		cmdRunner = &runner.ExecRunner{}
	}

	// Wire state store for resume support (only when not doing a dry-run).
	var store port.StateStore
	if !*dryRun {
		if fs, err := statestore.NewFileStore(); err != nil {
			fmt.Fprintf(os.Stderr, "warning: state store unavailable: %v\n", err)
		} else {
			store = fs
		}
	}

	// Offer resume if stdin is a TTY and a previous install was interrupted.
	if !*dryRun {
		if fi, stdinErr := os.Stdin.Stat(); stdinErr == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
			if store != nil && store.Exists() {
				savedState, _ := store.Load()
				if savedState != nil && len(savedState.CompletedIDs) > 0 {
					fmt.Fprintf(os.Stderr, "\nPrevious install found (%d tools completed). Resume? [Y/n]: ",
						len(savedState.CompletedIDs))
					scanner := bufio.NewScanner(os.Stdin)
					scanner.Scan()
					answer := strings.TrimSpace(scanner.Text())
					if strings.EqualFold(answer, "n") {
						_ = store.Clear()
					}
				}
			}
		}
	}

	// Wire adapters.
	syschecker := &checker.SystemChecker{Runner: cmdRunner}
	catalogSvc := service.NewCatalogService(&catalogprovider.EmbeddedProvider{})

	// Select package manager based on the detected platform; leave installSvc nil
	// (disabling the install flow) for platforms not yet supported.
	var installSvc port.InstallService
	switch platform.OS {
	case domain.OSMacOS, domain.OSWindows, domain.OSLinux:
		mgr := pkgmgr.NewForPlatform(platform, cmdRunner)
		installSvc = service.NewInstallService(mgr, syschecker, store, *dryRun)
	}

	// Non-interactive summary mode.
	if *dryRun && (*summary || *jsonOutput) {
		runSummary(platform, catalogSvc, installSvc, *jsonOutput)
		return
	}

	// Launch TUI.
	app := tui.NewApp(platform, catalogSvc, installSvc, *dryRun)

	p := tea.NewProgram(app, tea.WithAltScreen())
	finalModel, err := p.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error running TUI: %v\n", err)
		os.Exit(1)
	}

	appModel := finalModel.(*tui.AppModel)
	sel := appModel.FinalSelection()
	if sel != nil && sel.TotalCount() > 0 {
		fmt.Printf("\nSelected %d tools:\n", sel.TotalCount())
		catIDs := make([]string, 0, len(sel.ToolsByCategory))
		for catID := range sel.ToolsByCategory {
			catIDs = append(catIDs, catID)
		}
		sort.Strings(catIDs)
		for _, catID := range catIDs {
			fmt.Printf("  %s:\n", catID)
			for _, t := range sel.ToolsByCategory[catID] {
				fmt.Printf("    • %s\n", t.Name)
			}
		}
	}
}

// runSummary prints a dry-run install plan for all tools on the current platform.
func runSummary(platform *domain.Platform, catalogSvc port.CatalogService, installSvc port.InstallService, asJSON bool) {
	if installSvc == nil {
		fmt.Fprintf(os.Stderr, "Error: installation is not supported on %s\n", platform.OS)
		os.Exit(1)
	}
	cats, err := catalogSvc.GetCategories(platform.OS)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading catalog: %v\n", err)
		os.Exit(1)
	}

	byCategory := make(map[string][]domain.Tool, len(cats))
	for _, cat := range cats {
		byCategory[cat.ID] = cat.Tools
	}
	selection := &domain.UserSelection{
		Platform:        platform,
		ToolsByCategory: byCategory,
	}

	plan, err := installSvc.Plan(context.Background(), selection)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error building plan: %v\n", err)
		os.Exit(1)
	}

	if asJSON {
		type jsonStep struct {
			Tool    string `json:"tool"`
			Command string `json:"command"`
			Status  string `json:"status"`
		}
		type jsonSummary struct {
			WouldInstall     int `json:"would_install"`
			AlreadyInstalled int `json:"already_installed"`
		}
		type jsonOut struct {
			Platform string      `json:"platform"`
			Profile  string      `json:"profile"`
			Steps    []jsonStep  `json:"steps"`
			Summary  jsonSummary `json:"summary"`
		}

		steps := make([]jsonStep, 0, len(plan.Steps))
		for _, step := range plan.Steps {
			status := "dry_run"
			if step.Status == domain.StatusSkipped {
				status = "already_installed"
			}
			steps = append(steps, jsonStep{
				Tool:    step.Tool.Name,
				Command: step.Command,
				Status:  status,
			})
		}

		out := jsonOut{
			Platform: platform.Summary(),
			Profile:  "all",
			Steps:    steps,
			Summary: jsonSummary{
				WouldInstall:     len(plan.PendingSteps()),
				AlreadyInstalled: len(plan.SkippedSteps()),
			},
		}

		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			fmt.Fprintf(os.Stderr, "Error encoding JSON: %v\n", err)
			os.Exit(1)
		}
		return
	}

	fmt.Printf("Dry-run install plan for %s\n\n", platform.Summary())
	for _, step := range plan.Steps {
		switch step.Status {
		case domain.StatusDryRun:
			fmt.Printf("  [ dry-run ] %s\n", step.Command)
		case domain.StatusSkipped:
			fmt.Printf("  [ skip    ] %s  (already installed)\n", step.Command)
		}
	}
	pending := plan.PendingSteps()
	skipped := plan.SkippedSteps()
	fmt.Printf("\n  Total: %d would install, %d would skip\n", len(pending), len(skipped))
}

func runList(platform *domain.Platform, args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	categoryFlag := fs.String("category", "", "Filter to a specific category ID")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	svc := service.NewCatalogService(&catalogprovider.EmbeddedProvider{})
	categories, err := svc.GetCategories(platform.OS)
	if err != nil {
		return fmt.Errorf("loading catalog: %w", err)
	}

	fmt.Printf("Available tools on %s\n\n", platform.Summary())

	for _, cat := range categories {
		if *categoryFlag != "" && cat.ID != *categoryFlag {
			continue
		}

		fmt.Printf("%s\n", cat.Name)
		fmt.Printf("%s\n", strings.Repeat("─", 40))
		for _, tool := range cat.Tools {
			marker := ""
			if tool.DotfilesDefault {
				marker = " ★"
			}
			fmt.Printf("  %-20s %s%s\n", tool.Name, tool.Description, marker)
		}
		fmt.Println()
	}
	return nil
}
