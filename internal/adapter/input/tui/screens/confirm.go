package screens

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/uttejg/newbox/internal/adapter/input/tui/styles"
	"github.com/uttejg/newbox/internal/core/domain"
)

type ConfirmProceed struct{}
type ConfirmBack struct{}

type ConfirmModel struct {
	plan         *domain.InstallPlan
	offset, rows int
}

func NewConfirm(plan *domain.InstallPlan, height int) ConfirmModel {
	return ConfirmModel{plan: plan, rows: max(1, height-9)}
}

func (m ConfirmModel) Init() tea.Cmd { return nil }

func (m ConfirmModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.rows = max(1, msg.Height-9)
	case tea.KeyMsg:
		switch msg.String() {
		case "down", "j":
			m.offset++
		case "up", "k":
			m.offset--
		case "enter":
			if !m.plan.DryRun && len(m.plan.PendingSteps()) > 0 {
				return m, func() tea.Msg { return ConfirmProceed{} }
			}
		case "esc":
			return m, func() tea.Msg { return ConfirmBack{} }
		case "q", "ctrl+c":
			return m, tea.Quit
		}
	}
	m.offset = max(0, min(m.offset, len(m.plan.Steps)-m.rows))
	return m, nil
}

func (m ConfirmModel) View() string {
	total := len(m.plan.Steps)
	pending, skipped := len(m.plan.PendingSteps()), len(m.plan.SkippedSteps())
	title, action := "Review installation", "Enter: Install"
	if m.plan.DryRun {
		title, action = "Dry run", "Preview only. Installed status not checked."
	} else if pending == 0 {
		action = "Nothing to install."
	}
	end := min(total, m.offset+m.rows)
	var body strings.Builder
	for _, step := range m.plan.Steps[m.offset:end] {
		detail := step.Command
		switch step.Status {
		case domain.StatusSkipped:
			detail = "already installed"
		case domain.StatusUnavailable:
			detail = styles.WarningTextStyle.Render(fmt.Sprintf("unavailable: %v", step.Error))
		}
		fmt.Fprintf(&body, "  %s  %s\n", step.Tool.Name, detail)
	}
	if total > m.rows {
		fmt.Fprintf(&body, "  %d-%d of %d  (up/down to scroll)\n", m.offset+1, end, total)
	}
	return fmt.Sprintf("\n%s\n  %d to install, %d already installed, %d unavailable\n\n%s\n  %s\n  Esc: edit  •  q: quit\n",
		styles.TitleStyle.Render(title), pending, skipped, total-pending-skipped, body.String(), action)
}
