package screens_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/uttejg/newbox/internal/adapter/input/tui/screens"
	"github.com/uttejg/newbox/internal/core/domain"
)

func testPlan() *domain.InstallPlan {
	return &domain.InstallPlan{
		Steps: []domain.ExecutionStep{
			{Tool: domain.Tool{Name: "git"}, Status: domain.StatusPending, Command: "brew install git"},
			{Tool: domain.Tool{Name: "jq"}, Status: domain.StatusSkipped},
		},
	}
}

func TestDryRunReviewCanScrollButNotInstall(t *testing.T) {
	plan := testPlan()
	plan.DryRun = true
	m := screens.NewConfirm(plan, 10)
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if !strings.Contains(updated.View(), "jq") {
		t.Fatal("second step not reachable")
	}
	if _, cmd := updated.Update(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil {
		t.Fatal("dry run must not proceed to installation")
	}
}

func TestConfirmModel_ViewContainsInstall(t *testing.T) {
	m := screens.NewConfirm(testPlan(), 24)
	if !strings.Contains(m.View(), "Install") {
		t.Error("expected 'Install' in confirm view")
	}
}

func TestConfirmModel_ViewContainsToolNames(t *testing.T) {
	m := screens.NewConfirm(testPlan(), 24)
	view := m.View()
	for _, name := range []string{"brew install git", "jq", "already installed"} {
		if !strings.Contains(view, name) {
			t.Errorf("expected tool name %q in confirm view", name)
		}
	}
}

func TestConfirmModel_EnterEmitsConfirmProceed(t *testing.T) {
	m := screens.NewConfirm(testPlan(), 24)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected command on Enter with non-empty selection")
	}
	msg := cmd()
	_, ok := msg.(screens.ConfirmProceed)
	if !ok {
		t.Fatalf("expected ConfirmProceed, got %T", msg)
	}
}

func TestConfirmModel_EmptySelectionEnterNoCmd(t *testing.T) {
	m := screens.NewConfirm(&domain.InstallPlan{}, 24)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		t.Error("expected no command on Enter with empty selection")
	}
}

func TestConfirmModel_EscEmitsConfirmBack(t *testing.T) {
	m := screens.NewConfirm(testPlan(), 24)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if cmd == nil {
		t.Fatal("expected command on Esc")
	}
	msg := cmd()
	if _, ok := msg.(screens.ConfirmBack); !ok {
		t.Errorf("expected ConfirmBack, got %T", msg)
	}
}
