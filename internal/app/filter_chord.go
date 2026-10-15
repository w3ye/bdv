package app

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func filterChordChoice(key string) (issueFilter, bool) {
	switch BindingAction(ModeFilter, key) {
	case "all":
		return filterAll, true
	case "open":
		return filterOpen, true
	case "blocked":
		return filterBlocked, true
	case "closed":
		return filterClosed, true
	case "in_progress":
		return filterInProgress, true
	default:
		return filterOpenTrees, false
	}
}

func (m *model) cancelFilterChord() {
	m.filterGeneration++
	m.filterArmed = false
	m.filterDeadline = time.Time{}
}

func (m *model) armFilterChord() tea.Cmd {
	m.filterGeneration++
	generation := m.filterGeneration
	m.filterArmed = true
	m.filterDeadline = time.Now().Add(time.Second)
	return tea.Tick(time.Second, func(time.Time) tea.Msg {
		return filterTickMsg{generation: generation}
	})
}
