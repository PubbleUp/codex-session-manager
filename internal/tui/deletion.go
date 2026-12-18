package tui

import (
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/sunlock/codex-session-manager/internal/app"
	"github.com/sunlock/codex-session-manager/internal/domain"
)

type deletePrompt struct {
	plan  app.DeletionPlan
	scope string
	purge bool
}

func (m Model) promptDeletion(purge bool) (tea.Model, tea.Cmd) {
	scope := "全部未隐藏的 Codex 项目"
	records := m.inventory.Sessions

	if m.page == pageSessions {
		project, ok := m.currentProject()
		if !ok {
			return m, nil
		}
		scope = project.CWD
		records = m.projectSessions()

	}
	plan := app.PlanDeletion(records, purge)
	m.err = nil
	if plan.Count() == 0 {
		m.status = "没有可处理的会话"
		return m, nil
	}
	m.deletion = &deletePrompt{plan: plan, scope: scope, purge: purge}
	return m, nil
}

func (m Model) promptSinglePurge(session domain.SessionRecord) (tea.Model, tea.Cmd) {
	var copies []domain.SessionRecord
	for _, s := range m.projectSessions() {
		if s.ID == session.ID {
			copies = append(copies, s)
		}
	}
	m.deletion = &deletePrompt{plan: app.PlanDeletion(copies, true), scope: session.CWD + " / " + session.ID, purge: true}
	return m, nil
}

func (d deletePrompt) view() string {
	scope := fmt.Sprintf("%s\n共 %d 个会话", d.scope, d.plan.Count())
	if d.purge {
		return errorStyle.Render("永久删除，无法恢复") + "\n" + scope + "\n清理删除区所有版本及没有原件的备份。\nEnter 确认   N / Esc 取消"
	}
	return titleStyle.Render("确认删除全部会话？") + "\n" + scope + "\n可见、不可见和归档会话将移入删除区，可按 r 恢复。\nEnter 确认   N / Esc 取消"
}

func (m Model) handleDeleteKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := *m.deletion
	key := msg.String()
	switch key {
	case "esc", "ctrl+c", "n", "N":
		m.deletion = nil
		m.status = "已取消"
		return m, nil
	}
	if msg.Type != tea.KeyEnter {
		return m, nil
	}
	m.capturePendingSelection()
	m.pendingSession = ""
	m.pendingSessionPath = ""
	m.returnToProjectsIfProjectAbsent = m.page == pageSessions
	m.deletion = nil
	m.deleting = true
	return m, func() tea.Msg {
		result := m.app.ExecuteDeletion(d.plan)
		inventory, err := m.app.Scan()
		return scanMsg{provider: providerCodex, inventory: inventory, err: err, deletionResult: result}
	}
}
