package tui_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/uttejg/newbox/internal/adapter/input/tui"
	"github.com/uttejg/newbox/internal/adapter/input/tui/screens"
	"github.com/uttejg/newbox/internal/adapter/output/catalogprovider"
	"github.com/uttejg/newbox/internal/core/domain"
	"github.com/uttejg/newbox/internal/core/service"
	"github.com/uttejg/newbox/internal/testutil"
)

type setupManager struct{ testutil.FakePackageManager }

func (m *setupManager) IsInstalled(_ context.Context, ref domain.PackageRef) (bool, error) {
	if ref.Formula == "optional" {
		return false, errors.New("missing helper")
	}
	return ref.Formula == "jq", nil
}

func TestReviewBeforeExecutionAndFailureResult(t *testing.T) {
	manager := &setupManager{}
	manager.InstallErr = errors.New("download failed")
	svc := service.NewInstallService(manager, nil, nil, false)
	catalog := service.NewCatalogService(&catalogprovider.EmbeddedProvider{})
	app := tui.NewApp(&domain.Platform{OS: domain.OSMacOS}, catalog, svc, false)
	app.Update(screens.WelcomeDone{})
	app.Update(screens.ProfileSelected{Profile: domain.Profile{ID: "custom"}})
	tools := []domain.Tool{
		{Name: "git", MacOS: &domain.PackageRef{Formula: "git"}},
		{Name: "jq", MacOS: &domain.PackageRef{Formula: "jq"}},
		{Name: "optional", MacOS: &domain.PackageRef{Formula: "optional"}},
	}
	app.Update(screens.CategoriesDone{Selected: []domain.Category{{ID: "cli", Tools: tools}}})
	_, plan := app.Update(screens.ToolsDone{ByCategory: map[string][]domain.Tool{"cli": tools}})
	app.Update(plan())
	for _, want := range []string{"brew install git", "1 already installed", "1 unavailable", "missing helper"} {
		if !strings.Contains(app.View(), want) {
			t.Fatalf("missing %q in %s", want, app.View())
		}
	}
	if len(manager.InstallCalls) != 0 {
		t.Fatal("installation started before confirmation")
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	_, proceed := app.Update(enter)
	_, next := app.Update(proceed())
	if _, cmd := app.Update(enter); cmd != nil {
		t.Fatal("Enter interrupted installation")
	}
	for next != nil {
		_, next = app.Update(next())
	}
	summary, err := app.Result()
	if err == nil || !strings.Contains(summary, "1 failed") || !strings.Contains(app.View(), "download failed") {
		t.Fatalf("unexpected result: %q, %v, %s", summary, err, app.View())
	}
	if len(manager.InstallCalls) != 1 || manager.InstallCalls[0].Formula != "git" {
		t.Fatalf("executed outside reviewed plan: %v", manager.InstallCalls)
	}
}
