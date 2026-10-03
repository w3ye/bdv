package app

import (
	"context"
	"time"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
)

func statusChordChoice(key string) (string, bool) {
	switch key {
	case "c":
		return "closed", true
	case "o":
		return "open", true
	case "i":
		return "in_progress", true
	case "b":
		return "blocked", true
	default:
		return "", false
	}
}

func (m *model) cancelStatusChord() {
	m.statusGeneration++
	m.statusArmed = false
	m.statusDeadline = time.Time{}
	if !m.statusPending {
		m.statusID = ""
	}
}

func (m *model) armStatusChord() tea.Cmd {
	if m.loading || m.selectedIssue() == nil {
		m.statusMessage = "Select a loaded issue before pressing c to change status."
		return nil
	}
	if _, ok := m.loader.(interface {
		SetStatus(context.Context, string, string) (beads.Issue, error)
	}); !ok {
		m.statusMessage = "Status changes unavailable: this project loader does not support bd update."
		return nil
	}
	m.statusGeneration++
	generation := m.statusGeneration
	m.statusArmed = true
	m.statusID = m.selectedID()
	m.statusDeadline = time.Now().Add(time.Second)
	m.statusMessage = ""
	return tea.Tick(time.Second, func(time.Time) tea.Msg {
		return statusTickMsg{generation: generation}
	})
}
