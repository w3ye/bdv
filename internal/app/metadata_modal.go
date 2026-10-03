package app

import (
	"context"
	"fmt"
	"strings"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type issueShower interface {
	Show(context.Context, string) (beads.Issue, error)
}

func (m *model) openMetadata() tea.Cmd {
	if m.selectedIssue() == nil {
		return nil
	}
	m.metadataOpen = true
	m.metadataScroll = 0
	return m.refreshMetadata()
}

func (m *model) closeMetadata() {
	if m.metadataCancel != nil {
		m.metadataCancel()
		m.metadataCancel = nil
	}
	m.metadataGeneration++
	m.metadataOpen = false
	m.metadataID = ""
	m.metadataShown = nil
	m.metadataError = ""
	m.metadataPending = false
	m.metadataScroll = 0
}

// A request generation prevents responses from a closed modal, a different
// selection, or an older refresh from replacing the current issue's details.
func (m *model) refreshMetadata() tea.Cmd {
	id := m.selectedID()
	if id == "" {
		m.closeMetadata()
		return nil
	}
	if m.metadataCancel != nil {
		m.metadataCancel()
		m.metadataCancel = nil
	}
	m.metadataGeneration++
	m.metadataID = id
	m.metadataShown = nil
	m.metadataError = ""
	m.metadataPending = false
	m.clampMetadataScroll()
	shower, ok := m.loader.(issueShower)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.metadataCancel = cancel
	m.metadataPending = true
	generation := m.metadataGeneration
	return func() tea.Msg {
		issue, err := shower.Show(ctx, id)
		return metadataMsg{id: id, generation: generation, issue: issue, err: err}
	}
}

// The panel inset exposes the underlying view without giving it keyboard or
// mouse focus. In small terminals it fills the usable area instead.
func (m model) metadataGeometry() panelGeometry {
	height := max(1, m.height) - m.footerHeight()
	width := max(1, m.width)
	x, y := 0, 0
	if width >= 24 {
		width = min(88, width-4)
		x = (m.width - width) / 2
	}
	if height >= 8 {
		height -= 2
		y = 1
	}
	g := newPanel(x, width, height)
	g.rowY += y
	return g
}

func (m model) metadataContent(width int) []string {
	selected := m.selectedIssue()
	if selected == nil {
		return nil
	}
	lines := []string{printable(selected.ID) + " · " + printable(selected.Title), ""}
	if m.metadataError != "" {
		lines = append(lines, "Show unavailable: "+printable(m.metadataError), "")
	} else if m.metadataPending {
		lines = append(lines, "Loading additional metadata…", "")
	}
	lines = append(lines, metadataLines(*selected, m.issues, m.metadataShown)...)
	wrapped := make([]string, 0, len(lines))
	for _, line := range lines {
		wrapped = append(wrapped, strings.Split(ansi.Wrap(line, max(1, width), " "), "\n")...)
	}
	return wrapped
}

func (m *model) clampMetadataScroll() {
	if !m.metadataOpen {
		return
	}
	g := m.metadataGeometry()
	m.metadataScroll = min(max(0, m.metadataScroll), max(0, len(m.metadataContent(g.contentWidth()))-g.rows))
}

func (m *model) scrollMetadata(delta int) {
	m.metadataScroll += delta
	m.clampMetadataScroll()
}

func (m model) renderMetadata(background string) string {
	g := m.metadataGeometry()
	content := m.metadataContent(g.contentWidth())
	start := min(max(0, m.metadataScroll), max(0, len(content)-g.rows))
	heading := "METADATA"
	if g.rows > 0 && len(content) > g.rows {
		heading = fmt.Sprintf("METADATA %d-%d/%d", start+1, min(start+g.rows, len(content)), len(content))
	}
	panel := renderPanel(g, heading, content[start:])
	lines := strings.Split(background, "\n")
	y := g.rowY - 1
	if g.border {
		y = g.rowY - 3
	}
	for i, overlay := range panel {
		if row := y + i; row >= 0 && row < len(lines) {
			lines[row] = ansi.Cut(lines[row], 0, g.x) + overlay + ansi.Cut(lines[row], g.x+g.width, max(1, m.width))
		}
	}
	if m.footerHeight() > 0 {
		lines[len(lines)-1] = fit("METADATA · j/k or ↑/↓ line · d/u or PgDn/PgUp half page · m/Esc close · Ctrl+C quit", max(1, m.width))
	}
	return strings.Join(lines, "\n")
}
