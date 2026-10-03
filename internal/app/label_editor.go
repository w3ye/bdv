package app

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type labelSetter interface {
	SetLabels(context.Context, string, string) error
}

func (m *model) openLabels() {
	issue := m.selectedIssue()
	if issue == nil || m.loading {
		m.feedback = "Select a loaded issue before pressing l to edit labels."
		return
	}
	m.labelsOpen = true
	m.labelsID = issue.ID
	m.labelsInput = strings.Join(issue.Labels, ", ")
	m.labelsCursor = utf8.RuneCountInString(m.labelsInput)
	m.labelsPending = false
	m.labelsSavedID = ""
	m.labelsReloadID = ""
	m.labelsError = ""
	m.feedback = ""
	m.pendingG = false
}

func (m *model) updateLabels(key tea.KeyMsg) tea.Cmd {
	name := key.String()
	if m.labelsPending {
		return nil
	}
	if name == "esc" {
		m.labelsOpen = false
		m.labelsSavedID = ""
		m.labelsReloadID = ""
		m.labelsError = ""
		return nil
	}
	if name == "enter" {
		if m.labelsSavedID != "" {
			m.labelsReloadID = m.labelsSavedID
			m.labelsError = ""
			m.invalidateWatch()
			if m.loadPending {
				m.pendingReload = true
				return m.scheduleWatch()
			}
			return tea.Batch(m.startLoad(), m.scheduleWatch())
		}
		setter, ok := m.loader.(labelSetter)
		if !ok {
			m.labelsError = "Editing labels unavailable: this project loader does not support bd update."
			return nil
		}
		m.labelsPending = true
		m.labelsError = ""
		m.pauseWatch()
		id, input, ctx := m.labelsID, m.labelsInput, m.ctx
		return func() tea.Msg {
			return labelsSavedMsg{id: id, err: setter.SetLabels(ctx, id, input)}
		}
	}
	if m.labelsSavedID != "" {
		return nil // A successful write must only be followed by a reload, not another write.
	}
	if key.Type == tea.KeySpace {
		m.replaceLabelInput(m.labelsCursor, m.labelsCursor, " ")
		m.labelsCursor++
		return nil
	}
	switch name {
	case "left":
		m.labelsCursor = max(0, m.labelsCursor-1)
	case "right":
		m.labelsCursor = min(utf8.RuneCountInString(m.labelsInput), m.labelsCursor+1)
	case "home", "ctrl+a":
		m.labelsCursor = 0
	case "end", "ctrl+e":
		m.labelsCursor = utf8.RuneCountInString(m.labelsInput)
	case "backspace", "ctrl+h":
		if m.labelsCursor > 0 {
			m.replaceLabelInput(m.labelsCursor-1, m.labelsCursor, "")
			m.labelsCursor--
		}
	case "delete":
		if m.labelsCursor < utf8.RuneCountInString(m.labelsInput) {
			m.replaceLabelInput(m.labelsCursor, m.labelsCursor+1, "")
		}
	default:
		if key.Type == tea.KeyRunes {
			var text strings.Builder
			for _, r := range key.Runes {
				if !unicode.IsControl(r) {
					text.WriteRune(r)
				}
			}
			if text.Len() > 0 {
				added := text.String()
				m.replaceLabelInput(m.labelsCursor, m.labelsCursor, added)
				m.labelsCursor += utf8.RuneCountInString(added)
			}
		}
	}
	return nil
}

func (m *model) replaceLabelInput(start, end int, text string) {
	runes := []rune(m.labelsInput)
	m.labelsInput = string(runes[:start]) + text + string(runes[end:])
	m.labelsError = ""
}

func (m model) renderLabels(background string) string {
	available := max(1, m.height) - m.footerHeight()
	width := min(76, max(1, m.width-4))
	if m.width < 24 {
		width = max(1, m.width)
	}
	height := min(8, available)
	if height < 5 {
		height = available
	}
	x, y := (max(1, m.width)-width)/2, (available-height)/2
	g := newPanel(x, width, height)
	contentWidth := max(1, g.contentWidth())
	before := string([]rune(m.labelsInput)[:m.labelsCursor])
	value := printable(m.labelsInput)
	cursor := ansi.StringWidth(printable(before))
	start := max(0, cursor-contentWidth+1)
	input := ansi.Cut(value, start, start+contentWidth-1)
	marker := max(0, cursor-start)
	input = ansi.Cut(input, 0, marker) + "│" + ansi.Cut(input, marker, contentWidth)
	content := []string{printable(m.labelsID) + " · edit labels", "Labels (comma-separated):", input}
	if m.labelsError != "" {
		content = append(content, "Error: "+printable(m.labelsError))
	} else if m.labelsPending {
		content = append(content, "Saving labels…")
	} else if m.labelsSavedID != "" {
		content = append(content, "Saved; refreshing issue…")
	}
	var wrapped []string
	for _, line := range content {
		wrapped = append(wrapped, strings.Split(ansi.Wrap(line, contentWidth, " "), "\n")...)
	}
	panel := renderPanel(g, "EDIT LABELS", wrapped)
	lines := strings.Split(background, "\n")
	for row, overlay := range panel {
		if index := y + row; index >= 0 && index < len(lines) {
			lines[index] = ansi.Cut(lines[index], 0, x) + overlay + ansi.Cut(lines[index], x+width, max(1, m.width))
		}
	}
	if m.footerHeight() > 0 {
		footer := "LABELS · comma-separated · Enter save · Esc cancel · ←/→ Home/End Backspace/Delete edit"
		if m.labelsPending {
			footer = "LABELS · saving… · Ctrl+C quit"
		} else if m.labelsSavedID != "" {
			footer = "LABELS · saved; Enter retries reload · Esc closes · Ctrl+C quit"
		}
		if m.labelsError != "" {
			footer = "LABELS · " + printable(m.labelsError) + " · Enter retry · Esc cancel"
		}
		lines[len(lines)-1] = fit(footer, max(1, m.width))
	}
	return strings.Join(lines, "\n")
}
