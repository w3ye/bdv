package app

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func assertMarked(t *testing.T, m model, want ...string) {
	t.Helper()
	var got []string
	for id, marked := range m.markedIDs {
		if marked {
			got = append(got, id)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("marked IDs = %v; want %v", got, want)
	}
}

func markCursor(m model) model {
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeySpace})
	return next.(model)
}

func TestMarkBranchesIncludeHiddenDescendantsAndAllowExclusions(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "a", Status: "open"},
		{ID: "b", Parent: "a", Status: "open"},
		{ID: "c", Parent: "b", Status: "closed"},
		{ID: "d", Status: "open"},
	})
	m = navigate(m, "z")
	m.setFilter(filterOpen)
	m = markCursor(m)
	assertMarked(t, m, "a", "b", "c")
	m = navigate(m, "j")
	m = markCursor(m)
	assertMarked(t, m, "a", "b", "c", "d")
	m = navigate(m, "k")
	m = markCursor(m)
	assertMarked(t, m, "d")
	m = markCursor(m)
	m.setFilter(filterAll)
	m = navigate(m, "z")
	m = navigate(navigate(m, "j"), "j")
	if m.selectedID() != "c" {
		t.Fatalf("expected grandchild cursor, got %q", m.selectedID())
	}
	m = markCursor(m)
	assertMarked(t, m, "a", "b", "d")
	m = navigate(navigate(m, "k"), "k")
	m = markCursor(m)
	assertMarked(t, m, "a", "b", "c", "d")
}

func TestMarkUsesNormalizedParentsInsteadOfIDPrefixes(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "a", Parent: "b"}, {ID: "b", Parent: "a"},
		{ID: "a.1", Parent: "missing"}, {ID: "orphan-child", Parent: "a.1"},
	})
	m = markCursor(m)
	assertMarked(t, m, "a", "b")
	m = navigate(m, "j")
	m = markCursor(m)
	assertMarked(t, m, "a")
	m = navigate(m, "j")
	m = markCursor(m)
	assertMarked(t, m, "a", "a.1", "orphan-child")
}

func TestMarksSurviveProjectionAndRefreshAsExplicitSnapshots(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "a", Status: "open"}, {ID: "b", Parent: "a", Status: "closed"},
		{ID: "c", Status: "open"},
	})
	m = markCursor(m)
	m = navigate(navigate(m, "w"), "w")
	m.setFilter(filterClosed)
	m = navigate(navigate(m, "/"), "absent")
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(model)
	assertMarked(t, m, "a", "b")
	m.loadPending = true
	next, _ = m.Update(loadedMsg{err: errors.New("offline")})
	m = next.(model)
	assertMarked(t, m, "a", "b")
	m.loadPending = true
	next, _ = m.Update(loadedMsg{issues: []beads.Issue{
		{ID: "a", Status: "open"}, {ID: "c", Parent: "a", Status: "closed"},
		{ID: "new", Parent: "a", Status: "closed"},
	}})
	m = next.(model)
	assertMarked(t, m, "a")
	m.setFilter(filterAll)
	m.selectRow(0)
	m = markCursor(m)
	assertMarked(t, m, "a", "c", "new")
}

func TestMarkRenderingKeepsCursorAndCountsHiddenMarks(t *testing.T) {
	m := navigationModel([]beads.Issue{{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "c"}})
	m = markCursor(m)
	m = navigate(navigate(m, "z"), "j")
	lines := m.issueLines(10, 40)
	if !strings.Contains(ansi.Strip(lines[0]), "  [x]") || !strings.Contains(ansi.Strip(lines[1]), "▸ [ ]") {
		t.Fatalf("marks and cursor are not distinct: %v", lines)
	}
	if !strings.Contains(ansi.Strip(m.View()), "2 marked") {
		t.Fatal("heading must include collapsed marks")
	}
	for _, width := range []int{1, 5, 12, 40} {
		for _, line := range m.issueLines(10, width) {
			if ansi.StringWidth(line) != width {
				t.Fatalf("row does not fit width %d: %q", width, line)
			}
		}
	}
}
