package app

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func filterChordChoice(key string) (issueFilter, bool) {
	switch key {
	case "a":
		return filterAll, true
	case "b":
		return filterBlocked, true
	case "c":
		return filterClosed, true
	case "i":
		return filterInProgress, true
	default:
		return filterOpenTasks, false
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
