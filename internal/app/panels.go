package app

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"bdv/internal/beads"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var typeColors = map[string]lipgloss.Color{
	"epic": "#A855F7", "feature": "#22C55E", "chore": "#F97316",
	"bug": "#EF4444", "task": "#9CA3AF",
}

// Geometry is shared by rendering and input hit-testing. Coordinates are
// zero-based screen cells; rowY is the first issue row, not the panel heading.
type panelGeometry struct {
	x, width, height, rowY, rows int
	border                       bool
}

func newPanel(x, width, height int) panelGeometry {
	g := panelGeometry{x: x, width: width, height: height, rowY: 1, rows: max(0, height-1)}
	if width >= 4 && height >= 5 {
		g.border, g.rowY, g.rows = true, 3, height-4
	}
	return g
}

func (g panelGeometry) contentWidth() int {
	if g.border {
		return g.width - 2
	}
	return g.width
}

// issueViewport returns the clickable, visible issue cells. Compact layouts
// still expose only the Issues panel, never the Details panel or footer.
func (m model) issueViewport() (x, y, width, height int) {
	g, _ := m.panelLayout()
	if g.border {
		return g.x + 1, g.rowY, g.contentWidth(), g.rows
	}
	return g.x, g.rowY, g.contentWidth(), g.rows
}

func (m model) issueViewportHeight() int {
	_, _, _, height := m.issueViewport()
	return height
}

// visibleIssueStart uses the same scroll clamp as rendering. Mouse hit tests
// must use this index after a resize, when the previous scroll may be too high.
func (m model) visibleIssueStart() int {
	return min(max(0, m.scroll), max(0, len(m.rows)-m.issueViewportHeight()))
}

func (m model) selectedIssue() *beads.Issue {
	if m.selected < 0 || m.selected >= len(m.rows) {
		return nil
	}
	return &m.rows[m.selected].Issue
}

func (m model) selectedID() string {
	if issue := m.selectedIssue(); issue != nil {
		return issue.ID
	}
	return ""
}

func (m model) panelLayout() (panelGeometry, panelGeometry) {
	w, h := max(1, m.width), max(1, m.height)
	h -= m.footerHeight()
	if w < 52 {
		return newPanel(0, w, h), panelGeometry{}
	}
	left := w * 55 / 100
	return newPanel(0, left, h), newPanel(left+1, w-left-1, h)
}

func (m model) footerHeight() int {
	if m.height < 3 {
		return 0
	}
	if m.editError == "" && (m.searching || m.statusArmed) {
		return 1
	}
	message := m.editError
	if message == "" {
		message = m.statusMessage
	}
	if message == "" {
		return 1
	}
	lines := strings.Count(ansi.Hardwrap(printable(message), max(1, m.width), false), "\n") + 1
	return min(lines, max(1, m.height-2))
}

func (m model) renderPanels() string {
	issues, details := m.panelLayout()
	heading := "List"
	if m.focusedView {
		heading = "Focused"
	}
	if m.dependencyView {
		heading += " · Dependency"
	}
	if len(m.markedIDs) > 0 {
		heading += fmt.Sprintf(" · %d marked", len(m.markedIDs))
	}
	if m.focusIDs != nil {
		heading += fmt.Sprintf(" · FOCUS %d issues", len(m.focusIDs))
	} else if m.focusRootID != "" {
		heading += " · FOCUS " + printable(m.focusRootID)
	}
	watch := "watch off"
	if m.watchEnabled {
		switch {
		case m.watchPaused:
			watch = "watch paused"
		case m.loadPending:
			watch = "watch on"
		case m.err != nil:
			watch = "watch error"
		default:
			watch = "watch on"
		}
	}
	heading += " · " + watch
	scope := m.filter.name()
	if m.treeRootID != "" {
		scope = "tree " + printable(m.treeRootID)
	}
	heading += fmt.Sprintf(" · %s (%d)", scope, len(m.scopeRows))
	issueLines := renderPanel(issues, heading, m.issueLines(issues.rows, issues.contentWidth()))
	var lines []string
	if details.width > 0 {
		content := m.detailContent(details.contentWidth())
		start := min(max(0, m.detailsScroll), max(0, len(content)-details.rows))
		heading := "Details"
		if len(content) > details.rows && details.rows > 0 {
			heading = fmt.Sprintf("Details %d-%d/%d", start+1, min(start+details.rows, len(content)), len(content))
		}
		detailLines := renderPanel(details, heading, content[start:])
		for i := range issueLines {
			lines = append(lines, issueLines[i]+" "+detailLines[i])
		}
	} else {
		lines = issueLines
	}
	footerHeight := max(1, m.height) - issues.height
	if footerHeight > 0 {
		footer := normalBindingFooter
		if m.editError != "" {
			footer = printable(m.editError)
		} else if m.searching {
			footer = "/" + printable(m.searchInput)
			if m.searchInput != "" {
				count := m.searchMatchCount(m.searchInput)
				if count == 0 {
					footer += " · No matches"
				} else {
					footer += fmt.Sprintf(" · %d matches", count)
				}
			}
			if m.searchScopeFeedback != "" {
				footer += " · " + printable(m.searchScopeFeedback)
			}
		} else if m.statusArmed {
			footer = string(ModeStatus) + " " + printable(m.statusID) + statusBindingFooter
		} else if m.filterArmed {
			footer = filterBindingFooter
		} else if m.statusMessage != "" {
			footer = m.statusMessage
		} else if m.err != nil && m.hasLoaded {
			label, retry := "Reload failed: ", " · r reload"
			if m.watchEnabled {
				label, retry = "Watch refresh failed: ", " · retrying; r reload"
			}
			footer = label + printable(m.err.Error()) + retry
		} else if m.feedback != "" {
			footer = m.feedback
		}
		if m.editError != "" || (m.statusMessage != "" && !m.searching && !m.statusArmed) {
			wrapped := strings.Split(ansi.Hardwrap(footer, max(1, m.width), false), "\n")
			for _, line := range wrapped[:min(len(wrapped), footerHeight)] {
				lines = append(lines, fit(line, max(1, m.width)))
			}
		} else {
			lines = append(lines, fit(footer, max(1, m.width)))
		}
	}
	return strings.Join(lines, "\n")
}

func renderPanel(g panelGeometry, heading string, content []string) []string {
	if g.height == 0 {
		return nil
	}
	lines := make([]string, 0, g.height)
	if !g.border {
		lines = append(lines, fit(heading, g.width))
		for row := range g.rows {
			if row < len(content) {
				lines = append(lines, fit(content[row], g.width))
			} else {
				lines = append(lines, fit("", g.width))
			}
		}
		return lines
	}
	inner := g.contentWidth()
	lines = append(lines, "╭"+strings.Repeat("─", inner)+"╮")
	lines = append(lines, "│"+fit(heading, inner)+"│")
	lines = append(lines, "├"+strings.Repeat("─", inner)+"┤")
	for row := range g.rows {
		if row < len(content) {
			lines = append(lines, "│"+fit(content[row], inner)+"│")
		} else {
			lines = append(lines, "│"+strings.Repeat(" ", inner)+"│")
		}
	}
	lines = append(lines, "╰"+strings.Repeat("─", inner)+"╯")
	return lines
}

// fit measures terminal cells rather than bytes or runes, keeping panel edges
// aligned even for emoji, combining characters and colored issue titles.
func fit(text string, width int) string {
	if width <= 0 {
		return ""
	}
	text = ansi.Truncate(text, width, "…")
	return text + strings.Repeat(" ", max(0, width-lipgloss.Width(text)))
}

// CLI fields are untrusted display text: never allow control characters to
// inject a new line, terminal escape, or an extra panel border.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

func statusIcon(status string) string {
	switch status {
	case "open":
		return "\uf10c" // nf-fa-circle_o
	case "in_progress":
		return "\uf110" // nf-fa-spinner
	case "blocked":
		return "\uf023" // nf-fa-lock
	case "closed":
		return "\uf00c" // nf-fa-check
	case "deferred":
		return "\uf017" // nf-fa-clock_o
	default:
		return "\uf128" // nf-fa-question
	}
}

func priority(issue beads.Issue) string {
	if issue.Priority == nil {
		return "P?"
	}
	return fmt.Sprintf("P%d", *issue.Priority)
}

func branch(row treeRow) string {
	var b strings.Builder
	for _, next := range row.AncestorHasNext {
		if next {
			b.WriteString("│  ")
		} else {
			b.WriteString("   ")
		}
	}
	if row.Depth > 0 {
		if row.IsLast {
			b.WriteString("└─ ")
		} else {
			b.WriteString("├─ ")
		}
	}
	return b.String()
}

// highlightedField preserves the matched substring while styling only the
// literal span (rather than the whole row or a regex interpretation).
func highlightedField(text, query string, sensitive bool, color lipgloss.Color) string {
	start, end, ok := searchSpan(text, query, sensitive)
	if !ok {
		return lipgloss.NewStyle().Foreground(color).Render(printable(text))
	}
	return lipgloss.NewStyle().Foreground(color).Render(printable(text[:start])) +
		lipgloss.NewStyle().Foreground(lipgloss.Color("#FACC15")).Bold(true).Render(printable(text[start:end])) +
		lipgloss.NewStyle().Foreground(color).Render(printable(text[end:]))
}

func (m model) issueLines(height, width int) []string {
	lines := make([]string, 0, height)
	switch {
	case m.loading && !m.hasLoaded:
		return []string{m.spinner.View() + " Loading issues…"}
	case m.err != nil && !m.hasLoaded:
		lines = strings.Split(ansi.Wrap("Could not load issues: "+printable(m.err.Error()), max(1, width), " "), "\n")
		return append(lines, "Install bd and ensure it is on PATH.", "Open a beads project or run bd init there.", "Press r to retry.")
	case len(m.rows) == 0:
		if m.treeRootID != "" {
			return []string{"No issues in tree " + printable(m.treeRootID) + ".", "Switch filters to see other issues."}
		}
		if len(m.issues) == 0 {
			return []string{"No issues in this project.", "Press n to create one."}
		}
		return []string{"No " + m.filter.name() + " in this scope.", "Switch filters to see other issues."}
	}
	query := m.activeSearch()
	sensitive := strings.IndexFunc(query, unicode.IsUpper) >= 0
	start := m.visibleIssueStart()
	for i := start; i < len(m.rows) && len(lines) < height; i++ {
		row := m.rows[i]
		id := printable(row.Issue.ID)
		if id == "" {
			id = "?"
		}
		prefix := "  "
		if i == m.selected {
			prefix = "▸ "
		}
		if m.markedIDs[row.Issue.ID] {
			prefix += "✓ "
		} else {
			prefix += "  "
		}
		prefix += branch(row)
		if row.HasChildren {
			if m.collapseScope()[row.Issue.ID] {
				prefix += "▸ "
			} else {
				prefix += "▾ "
			}
		} else {
			prefix += "  "
		}
		prefix += statusIcon(row.Issue.Status) + " " + priority(row.Issue) + " "
		titleWidth := max(0, width-lipgloss.Width(prefix)-lipgloss.Width(id)-1)
		title := ansi.Truncate(printable(row.Issue.Title), titleWidth, "…")
		color, ok := typeColors[row.Issue.IssueType]
		if !ok {
			color = typeColors["task"]
		}
		text := prefix + highlightedField(id, query, sensitive, lipgloss.Color("#E2E8F0")) + " " +
			highlightedField(title, query, sensitive, color)
		if m.dependencyView {
			text += " · " + m.dependencyContexts[row.Issue.ID]
		}
		text = fit(text, width)
		if i == m.selected {
			text = lipgloss.NewStyle().Background(lipgloss.Color("#334155")).Bold(true).Render(text)
		}
		lines = append(lines, text)
	}
	return lines
}

// detailRenderCache is shared across model copies, so spinner ticks and repeated
// Views do not parse Markdown again. Keying on the complete source also handles
// reloads which retain an ID but change its description or metadata.
type detailRenderCache struct {
	dependencyContext string
	issue             beads.Issue
	width             int
	lines             []string
}

// detailContent exposes the entire wrapped document before viewport clipping;
// Details scrolling uses these exact terminal lines.
func (m model) detailContent(width int) []string {
	if m.loading {
		return []string{"Waiting for issues…"}
	}
	if len(m.rows) == 0 {
		return []string{"Select an issue to view details."}
	}
	issue := m.selectedIssue()
	if issue == nil {
		return []string{"Select an issue to view details."}
	}
	dependencyContext := m.dependencyContexts[issue.ID]
	if cache := m.detailsCache; cache != nil && cache.lines != nil && cache.width == width &&
		cache.dependencyContext == dependencyContext &&
		cache.issue.ID == issue.ID && cache.issue.Title == issue.Title &&
		cache.issue.Description == issue.Description && cache.issue.Status == issue.Status &&
		cache.issue.IssueType == issue.IssueType && slices.Equal(cache.issue.Labels, issue.Labels) && samePriority(cache.issue.Priority, issue.Priority) {
		return cache.lines
	}
	typeName, status := printable(issue.IssueType), printable(issue.Status)
	if typeName == "" {
		typeName = "unknown"
	}
	if status == "" {
		status = "unknown"
	}
	lines := strings.Split(ansi.Wrap(printable(issue.ID)+" · "+printable(issue.Title), max(1, width), " "), "\n")
	lines = append(lines, strings.Split(ansi.Wrap("Type: "+typeName+" · Status: "+status+" · Priority: "+priority(*issue), max(1, width), " "), "\n")...)
	lines = append(lines, strings.Split(ansi.Wrap("Labels: "+labelDisplay(issue.Labels), max(1, width), " "), "\n")...)
	if dependencyContext != "" {
		lines = append(lines, strings.Split(ansi.Wrap("Dependency · "+dependencyContext, max(1, width), " "), "\n")...)
	}
	lines = append(lines, "")
	description := safeMarkdown(issue.Description)
	if strings.TrimSpace(description) == "" {
		lines = append(lines, "No description provided.")
	} else if width < 12 {
		// Glamour's list/table/code indents cannot fit in a few columns.
		lines = append(lines, strings.Split(ansi.Wrap(description, max(1, width), " "), "\n")...)
	} else {
		style := styles.DarkStyleConfig
		zero := uint(0)
		style.Document.Margin = &zero
		style.CodeBlock.Margin = &zero
		renderer, err := glamour.NewTermRenderer(glamour.WithStyles(style), glamour.WithWordWrap(width))
		if err == nil {
			var rendered string
			rendered, err = renderer.Render(description)
			if err == nil {
				rendered = strings.Trim(rendered, "\n")
				lines = append(lines, strings.Split(safeRenderedMarkdown(rendered), "\n")...)
			}
		}
		if err != nil {
			lines = append(lines, strings.Split(ansi.Wrap(description, width, " "), "\n")...)
		}
	}
	if cache := m.detailsCache; cache != nil {
		*cache = detailRenderCache{issue: *issue, width: width, lines: lines, dependencyContext: dependencyContext}
	}
	return lines
}

func samePriority(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// Keep Markdown line structure while replacing arbitrary terminal controls.
// Format controls also include bidi overrides that could spoof issue text.
func safeMarkdown(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return ' '
		}
		return r
	}, text)
}

// Glamour emits SGR for its styles. Keep only well-formed numeric SGRs and
// printable text: decoded Markdown entities/HTML must not inject OSC, cursor
// commands, or escape controls after source sanitization.
func safeRenderedMarkdown(text string) string {
	var out strings.Builder
	out.Grow(len(text))
	for i := 0; i < len(text); {
		if text[i] == '\x1b' {
			end := i + 1
			if end < len(text) && text[end] == '[' {
				end++
				for end < len(text) && (text[end] >= '0' && text[end] <= '9' || text[end] == ';') {
					end++
				}
				if end < len(text) && text[end] == 'm' {
					out.WriteString(text[i : end+1])
					i = end + 1
					continue
				}
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == '\n' || !unicode.IsControl(r) && !unicode.In(r, unicode.Cf) {
			out.WriteRune(r)
		} else {
			out.WriteByte(' ')
		}
		i += size
	}
	return out.String()
}
