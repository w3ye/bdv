package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type issueDeleter interface {
	PreviewDelete(context.Context, string) ([]string, error)
	Delete(context.Context, string, []string) error
	Show(context.Context, string) (beads.Issue, error)
}

type deletePreview struct {
	ids      []string
	incoming []string
	outgoing []string
	// Edge types matter even when the same IDs remain impacted.
	relations []string
}

type deletePreviewMsg struct {
	generation uint64
	preview    deletePreview
	err        error
	confirm    bool
}

type deletedMsg struct {
	generation uint64
	err        error
}

func readDeletePreview(ctx context.Context, deleter issueDeleter, id string) (deletePreview, error) {
	ids, err := deleter.PreviewDelete(ctx, id)
	if err != nil {
		return deletePreview{}, err
	}
	issue, err := deleter.Show(ctx, id)
	if err != nil {
		return deletePreview{}, err
	}
	p := deletePreview{ids: ids}
	actual := make(map[string]struct{}, len(issue.Dependencies)+len(issue.Dependents))
	for _, edge := range issue.Dependencies {
		actual[edge.DependsOnID] = struct{}{}
		p.outgoing = append(p.outgoing, edge.DependsOnID)
		p.relations = append(p.relations, "out:"+edge.DependsOnID+":"+edge.Type)
	}
	for _, edge := range issue.Dependents {
		actual[edge.IssueID] = struct{}{}
		p.incoming = append(p.incoming, edge.IssueID)
		p.relations = append(p.relations, "in:"+edge.IssueID+":"+edge.Type)
	}
	if len(actual) != len(ids) {
		return deletePreview{}, fmt.Errorf("relationships changed while previewing %s; retry preview", id)
	}
	for _, impacted := range ids {
		if _, ok := actual[impacted]; !ok {
			return deletePreview{}, fmt.Errorf("relationships changed while previewing %s; retry preview", id)
		}
	}
	slices.Sort(p.incoming)
	p.incoming = slices.Compact(p.incoming)
	slices.Sort(p.outgoing)
	p.outgoing = slices.Compact(p.outgoing)
	slices.Sort(p.relations)
	return p, nil
}

func (m *model) openDelete() tea.Cmd {
	issue := m.selectedIssue()
	if issue == nil || m.loading {
		m.feedback = "Select a loaded issue before pressing D to delete."
		return nil
	}
	if _, ok := m.loader.(issueDeleter); !ok {
		m.feedback = "Deletion unavailable: this project loader does not support bd delete."
		return nil
	}
	m.deleteGeneration++
	m.deleteOpen = true
	m.deleteID, m.deleteTitle = issue.ID, issue.Title
	m.deleteInput, m.deleteStage, m.deleteError = "", 0, ""
	m.deleteScroll = 0
	m.deletePreview = deletePreview{}
	m.deleteSaved, m.deletePending, m.deleteWriting = false, false, false
	m.deleteNextID, m.deletePreviousID = "", ""
	if m.selected+1 < len(m.rows) {
		m.deleteNextID = m.rows[m.selected+1].Issue.ID
	}
	if m.selected > 0 {
		m.deletePreviousID = m.rows[m.selected-1].Issue.ID
	}
	m.feedback = ""
	m.pendingG = false
	m.cancelStatusChord()
	return m.startDeletePreview(false)
}

func (m *model) startDeletePreview(confirm bool) tea.Cmd {
	deleter := m.loader.(issueDeleter)
	id, generation, ctx := m.deleteID, m.deleteGeneration, m.ctx
	m.deletePending = true
	return func() tea.Msg {
		preview, err := readDeletePreview(ctx, deleter, id)
		return deletePreviewMsg{generation: generation, preview: preview, err: err, confirm: confirm}
	}
}

func (m *model) closeDelete() {
	m.deleteGeneration++
	m.deleteOpen = false
	m.deletePending = false
	m.deleteWriting = false
	m.deleteSaved = false
	m.deleteInput = ""
	m.deleteError = ""
}

func (m *model) updateDelete(key tea.KeyMsg) tea.Cmd {
	name := key.String()
	if name == "esc" || (name == "n" && m.deleteInput == "" && (m.deleteStage != 0 || !strings.HasPrefix(m.deleteID, "n"))) {
		if !m.deleteWriting {
			m.closeDelete()
		}
		return nil
	}
	if m.deletePending {
		return nil
	}
	if m.deleteSaved {
		if name == "enter" {
			m.deleteError = ""
			return m.resumeWatch()
		}
		return nil
	}
	switch name {
	case "down", "pgdown":
		m.deleteScroll += max(1, m.metadataGeometry().rows/2)
		return nil
	case "up", "pgup":
		m.deleteScroll = max(0, m.deleteScroll-max(1, m.metadataGeometry().rows/2))
		return nil
	}
	if name == "enter" {
		if m.deleteStage == 0 {
			if m.deleteInput != m.deleteID {
				m.deleteError = "Type the exact issue ID to confirm."
				return nil
			}
			m.deleteError = ""
			if len(m.deletePreview.ids) > 0 {
				m.deleteStage, m.deleteInput = 1, ""
				return nil
			}
		} else if m.deleteInput != m.deleteAcknowledgment() {
			m.deleteError = "Type " + m.deleteAcknowledgment() + " to acknowledge lost relationships."
			return nil
		}
		m.deleteError = ""
		return m.startDeletePreview(true)
	}
	if name == "backspace" || name == "ctrl+h" {
		if m.deleteInput != "" {
			_, size := utf8.DecodeLastRuneInString(m.deleteInput)
			m.deleteInput = m.deleteInput[:len(m.deleteInput)-size]
		}
		m.deleteError = ""
	} else if key.Type == tea.KeySpace {
		m.deleteInput += " "
		m.deleteError = ""
	} else if key.Type == tea.KeyRunes {
		for _, r := range key.Runes {
			if !unicode.IsControl(r) {
				m.deleteInput += string(r)
			}
		}
		m.deleteError = ""
	}
	return nil
}

func (m model) deleteAcknowledgment() string {
	if len(m.deletePreview.incoming) > 0 {
		return "ORPHAN"
	}
	return "LINKS"
}

func (m model) renderDelete(background string) string {
	available := max(1, m.height) - m.footerHeight()
	width := max(1, m.width)
	x := 0
	if width >= 24 {
		width = min(88, width-4)
		x = (m.width - width) / 2
	}
	height := available
	y := 0
	if height >= 8 {
		height -= 2
		y = 1
	}
	g := newPanel(x, width, height)
	content := []string{printable(m.deleteID) + " · " + printable(m.deleteTitle), "Permanently delete ONLY this issue. No related issues are deleted."}
	if !m.deletePending || m.deleteSaved {
		if len(m.deletePreview.incoming) > 0 {
			content = append(content, "Orphaned children/dependents (lose parent/prerequisite): "+printable(strings.Join(m.deletePreview.incoming, ", ")))
		}
		if len(m.deletePreview.outgoing) > 0 {
			content = append(content, "Parents/prerequisites (lose this issue's link only): "+printable(strings.Join(m.deletePreview.outgoing, ", ")))
		}
		if len(m.deletePreview.ids) == 0 && m.deleteError == "" {
			content = append(content, "No related issue links will be lost.")
		}
	}
	if m.deleteError != "" {
		content = append(content, "Error: "+printable(m.deleteError))
	}
	switch {
	case m.deleteSaved:
		content = append(content, "Deleted; refreshing list. Enter retries reload only; Esc closes to inspect.")
	case m.deletePending:
		content = append(content, "Checking current relationships or deleting…")
	case m.deleteStage == 0:
		content = append(content, "Type exact ID "+printable(m.deleteID)+" then Enter: "+printable(m.deleteInput)+"│")
	default:
		content = append(content, "Type "+m.deleteAcknowledgment()+" then Enter to acknowledge lost links: "+printable(m.deleteInput)+"│")
	}
	wrapped := make([]string, 0, len(content))
	for _, line := range content {
		wrapped = append(wrapped, strings.Split(ansi.Wrap(line, max(1, g.contentWidth()), " "), "\n")...)
	}
	start := min(m.deleteScroll, max(0, len(wrapped)-g.rows))
	heading := "DELETE ISSUE"
	if len(wrapped) > g.rows && g.rows > 0 {
		heading = fmt.Sprintf("DELETE ISSUE %d-%d/%d", start+1, min(start+g.rows, len(wrapped)), len(wrapped))
	}
	panel := renderPanel(g, heading, wrapped[start:])
	lines := strings.Split(background, "\n")
	for row, overlay := range panel {
		if index := y + row; index >= 0 && index < len(lines) {
			lines[index] = ansi.Cut(lines[index], 0, x) + overlay + ansi.Cut(lines[index], x+width, max(1, m.width))
		}
	}
	if m.footerHeight() > 0 {
		footer := deleteBindingFooter + " · type exact ID, then ORPHAN or LINKS when prompted"
		if m.deletePending {
			footer = "DELETE · checking or deleting… · Ctrl+C quit"
		} else if m.deleteSaved {
			footer = "DELETE · deleted; refreshing · Enter retries reload only · Esc closes"
		}
		lines[len(lines)-1] = fit(footer, max(1, m.width))
	}
	return strings.Join(lines, "\n")
}
