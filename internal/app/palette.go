package app

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// The palette is a keyboard owner, not a shortcut dispatcher. Its scroll is
// independent of issue, Details and modal scroll positions.
func (m *model) updatePalette(key string) {
	if key == "esc" || key == "?" {
		m.paletteOpen = false
		m.paletteScroll = 0
		return
	}
	g := m.paletteGeometry()
	page := max(1, g.rows)
	switch key {
	case "j", "down":
		m.paletteScroll++
	case "k", "up":
		m.paletteScroll--
	case "d", "pgdown", "ctrl+d":
		m.paletteScroll += page
	case "u", "pgup", "ctrl+u":
		m.paletteScroll -= page
	case "home", "g":
		m.paletteScroll = 0
	case "end", "G":
		m.paletteScroll = max(0, len(m.paletteContent(g.contentWidth()))-g.rows)
		return
	default:
		return
	}
	m.paletteScroll = min(max(0, m.paletteScroll), max(0, len(m.paletteContent(g.contentWidth()))-g.rows))
}

func (m model) paletteGeometry() panelGeometry {
	height := max(1, m.height)
	if height >= 3 {
		height-- // Palette controls replace the normal footer, even when it wraps.
	}
	width, x, y := max(1, m.width), 0, 0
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

// Mode titles explain when keys become available without claiming that keys
// in another mode are simultaneously actionable. All entries come from the
// same catalog as input dispatch and CLI help.
var paletteModes = []struct {
	mode BindingMode
	when string
}{
	{ModeNormal, "active outside prompts"},
	{ModeStatus, "after c · 1 second"},
	{ModeFilter, "after f · 1 second"},
	{ModeCreation, "after n · field jump letters"},
	{ModeCreationField, "inside a creation field"},
	{ModeSearch, "after / · printable keys edit query"},
	{ModeMetadata, "after m · selected issue"},
	{ModeLabels, "after l · printable keys edit labels"},
	{ModeDelete, "after D · printable keys edit ID"},
	{ModeEditor, "after e · external editor owns keys"},
}

func (m model) paletteContent(width int) []string {
	width = max(1, width)
	var lines []string
	add := func(text string) {
		lines = append(lines, strings.Split(ansi.Wrap(text, width, " "), "\n")...)
	}
	for _, section := range paletteModes {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		when := section.when
		if m.selectedIssue() == nil || m.loading {
			switch section.mode {
			case ModeStatus, ModeMetadata, ModeLabels, ModeDelete, ModeEditor:
				when += " · select a loaded issue first"
			}
		} else if section.mode == ModeStatus && m.statusPending {
			when += " · update pending"
		}
		add(string(section.mode) + " — " + when)
		group := ""
		for _, binding := range Bindings(section.mode) {
			if binding.Group != group {
				group = binding.Group
				add("  " + group)
			}
			label := binding.Label
			if section.mode == ModeNormal && (m.selectedIssue() == nil || m.loading) {
				switch binding.Action {
				case "status", "metadata", "labels", "delete", "edit":
					label += " (needs loaded issue)"
				}
			}
			add("    " + binding.Key + "  " + label)
		}
	}
	return lines
}

func (m model) renderPalette() string {
	g := m.paletteGeometry()
	content := m.paletteContent(g.contentWidth())
	start := min(max(0, m.paletteScroll), max(0, len(content)-g.rows))
	heading := "KEY PALETTE · NORMAL"
	if g.rows > 0 && len(content) > g.rows {
		heading = fmt.Sprintf("KEY PALETTE · %d-%d/%d", start+1, min(start+g.rows, len(content)), len(content))
	}
	panel := renderPanel(g, heading, content[start:])
	background := strings.Split(m.renderPanels(), "\n")
	y := g.rowY - 1
	if g.border {
		y = g.rowY - 3
	}
	for i, overlay := range panel {
		if row := y + i; row >= 0 && row < len(background) {
			background[row] = ansi.Cut(background[row], 0, g.x) + overlay + ansi.Cut(background[row], g.x+g.width, max(1, m.width))
		}
	}
	if m.height >= 3 {
		footer := "Esc/? close · ↑/↓ j/k scroll · PgUp/PgDn page · Home/End"
		if m.width < 40 {
			footer = "Esc/? close · ↑/↓ scroll"
		}
		background[len(background)-1] = fit(footer, max(1, m.width))
	}
	return strings.Join(background, "\n")
}
