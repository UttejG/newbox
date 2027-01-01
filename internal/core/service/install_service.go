package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/uttejg/newbox/internal/core/domain"
	"github.com/uttejg/newbox/internal/core/port"
)

// InstallService orchestrates preflight checks, planning, and package installation.
type InstallService struct {
	pkgMgr  port.PackageManager
	checker port.SystemChecker
	store   port.StateStore // may be nil for no-resume mode
	dryRun  bool
}

// NewInstallService creates an InstallService. Pass nil for store to disable resume support.
func NewInstallService(pkgMgr port.PackageManager, checker port.SystemChecker, store port.StateStore, dryRun bool) *InstallService {
	return &InstallService{pkgMgr: pkgMgr, checker: checker, store: store, dryRun: dryRun}
}

func (s *InstallService) Preflight(ctx context.Context) (*domain.PreflightResult, error) {
	result := &domain.PreflightResult{}

	if err := s.checker.CheckInternet(ctx); err != nil {
		result.Errors = append(result.Errors, err.Error())
	} else {
		result.InternetOK = true
	}

	if err := s.checker.CheckDiskSpace(ctx, 5); err != nil {
		result.Errors = append(result.Errors, err.Error())
	} else {
		result.DiskSpaceOK = true
	}

	// Use the package manager's own availability check rather than shelling out
	// "<name> --version", which fails for composite managers that have no binary.
	if s.pkgMgr.IsAvailable(ctx) {
		result.PackageManagerOK = true
	} else {
		result.Errors = append(result.Errors, fmt.Sprintf("package manager %q not available", s.pkgMgr.Name()))
	}

	// Sudo check: on Linux, apt/dnf/pacman require root; on macOS brew does not;
	// on Windows winget handles elevation. CheckSudo is a no-op on Windows and
	// on macOS; on Linux it runs `sudo -n true` (non-interactive). A failure is
	// non-fatal — it is reported as a warning so callers can surface it without
	// blocking installation.
	if err := s.checker.CheckSudo(ctx); err != nil {
		result.Warnings = append(result.Warnings, err.Error())
	} else {
		result.SudoOK = true
	}

	return result, nil
}

func (s *InstallService) Plan(ctx context.Context, selection *domain.UserSelection) (*domain.InstallPlan, error) {
	plan := &domain.InstallPlan{DryRun: s.dryRun}

	var targetOS domain.OS
	if selection.Platform != nil {
		targetOS = selection.Platform.OS
	}

	for _, tool := range selection.AllTools() {
		ref := tool.PackageRefFor(targetOS)
		if ref == nil || ref.IsEmpty() {
			continue
		}

		step := domain.ExecutionStep{
			Tool:    tool,
			Ref:     *ref,
			Command: s.pkgMgr.BuildCommand(*ref),
		}

		if step.Command == "" {
			step.Status = domain.StatusUnavailable
			step.Error = fmt.Errorf("no compatible package manager")
		} else if s.dryRun {
			// In dry-run mode mark everything as "would install" — we can't
			// reliably query real install status through a dry-run runner.
			step.Status = domain.StatusDryRun
		} else {
			installed, err := s.pkgMgr.IsInstalled(ctx, *ref)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil {
				step.Status = domain.StatusUnavailable
				step.Error = fmt.Errorf("cannot check installation: %w", err)
			} else if installed {
				step.Status = domain.StatusSkipped
			} else {
				step.Status = domain.StatusPending
			}
		}

		plan.Steps = append(plan.Steps, step)
	}

	return plan, nil
}

func (s *InstallService) Execute(ctx context.Context, plan *domain.InstallPlan, progress chan<- domain.ProgressEvent) error {
	if plan.DryRun || s.dryRun || len(plan.PendingSteps()) == 0 {
		return nil
	}
	// Load or initialise state for resume tracking.
	var state *domain.InstallState
	if s.store != nil {
		loaded, err := s.store.Load()
		if err == nil && loaded != nil {
			state = loaded
		}
	}
	if state == nil {
		state = &domain.InstallState{
			StartedAt: time.Now(),
			UpdatedAt: time.Now(),
		}
	}

	steps := plan.PendingSteps()
	total := len(steps)
	var failedTools []string
	var saveWarnings []string

	for i := range steps {
		// Honour context cancellation between steps.
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		step := &steps[i]

		if progress != nil {
			step.Status = domain.StatusInstalling
			progress <- domain.ProgressEvent{Step: *step, Index: i, Total: total}
		}

		res, err := s.pkgMgr.Install(ctx, step.Ref)
		if res != nil {
			step.Output = res.Stdout
			step.Command = res.Command
		}
		if err != nil {
			step.Status = domain.StatusFailed
			step.Error = err
			failedTools = append(failedTools, step.Tool.Name)
			state.FailedIDs = append(state.FailedIDs, step.Tool.Name)
			if s.store != nil {
				if saveErr := s.store.Save(state); saveErr != nil {
					saveWarnings = append(saveWarnings, saveErr.Error())
				}
			}
		} else {
			step.Status = domain.StatusDone
			state.MarkCompleted(step.Tool.Name)
			if s.store != nil {
				if saveErr := s.store.Save(state); saveErr != nil {
					saveWarnings = append(saveWarnings, saveErr.Error())
				}
			}
		}

		if progress != nil {
			progress <- domain.ProgressEvent{Step: *step, Index: i, Total: total}
		}
	}

	// Only clear persisted state when everything succeeded; preserve it on
	// partial failure so the user can resume.
	if s.store != nil && len(failedTools) == 0 {
		_ = s.store.Clear()
	}

	if len(failedTools) > 0 {
		return fmt.Errorf("%d tool(s) failed to install: %s", len(failedTools), strings.Join(failedTools, ", "))
	}
	if len(saveWarnings) > 0 {
		return fmt.Errorf("warning: resume state could not be persisted: %s", strings.Join(saveWarnings, "; "))
	}
	return nil
}
