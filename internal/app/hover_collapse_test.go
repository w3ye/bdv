package app

import (
	"strings"
	"testing"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func branchModel() model {
	m := navigationModel([]beads.Issue{
		{ID: "a", Title: "first parent"}, {ID: "b", Parent: "a", Title: "child"},
		{ID: "c", Title: "second parent"}, {ID: "d", Parent: "c", Title: "other child"},
		{ID: "e", Title: "leaf"},
	})
	m.width, m.height = 80, 14
	return m
}

func moveMouse(m model, x, y int) model {
	updated, _ := m.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionMotion})
	return updated.(model)
}

func TestHoverCollapsePriorityAndBranchAffordances(t *testing.T) {
	m := branchModel()
	x, y, _, _ := m.issueViewport()
	m = moveMouse(m, x, y+2) // c
	m.selected = 0          // unrelated keyboard selection, before another mouse motion
	m = navigate(m, "z")
	if m.selectedID() != "c" || !m.isCollapsed("c") || len(m.rows) != 4 {
		t.Fatalf("hovered branch did not take priority: selected=%s rows=%d", m.selectedID(), len(m.rows))
	}
	if view := ansi.Strip(m.View()); !strings.Contains(view, "▸ \uf128 P? c") || !strings.Contains(view, "▾ \uf128 P? a") {
		t.Fatalf("collapsed and expanded branch glyphs missing: %s", view)
	}
	m = navigate(m, "z")
	if m.selectedID() != "c" || m.isCollapsed("c") || len(m.rows) != 5 {
		t.Fatal("second z did not restore hovered branch")
	}
	m = moveMouse(m, x, y+4) // leaf e
	m.selected = 0
	m = navigate(m, "z")
	if m.isCollapsed("a") || len(m.rows) != 5 || !strings.Contains(ansi.Strip(m.View()), "no children") {
		t.Fatal("hovered leaf collapsed the selected parent instead of showing feedback")
	}
}

func TestHoverClearsOnInvalidCellsNavigationReloadAndResize(t *testing.T) {
	for _, width := range []int{80, 35} {
		m := branchModel()
		m.width = width
		x, y, w, h := m.issueViewport()
		invalid := [][2]int{{x - 1, y}, {x + w, y}, {x, y - 1}, {x, y + h}, {x, y + len(m.rows)}, {width - 1, m.height - 1}}
		for _, p := range invalid {
			m = moveMouse(m, x, y+2) // c
			m.selected = 0
			m = moveMouse(m, p[0], p[1])
			m = navigate(m, "z")
			if !m.isCollapsed("a") || m.isCollapsed("c") {
				t.Fatalf("%d-wide invalid cell %v toggled stale hover", width, p)
			}
			m = navigate(m, "z")
		}
		// An invalid cell cannot toggle the branch under that cell; if
		// keyboard selection is a leaf, z remains a no-op.
		m = moveMouse(m, x, y+2)
		m.selected = 1 // b is a leaf
		m = moveMouse(m, x, y+len(m.rows))
		m = navigate(m, "z")
		if len(m.rows) != 5 || m.isCollapsed("c") || m.isCollapsed("a") {
			t.Fatal("blank row collapsed a branch with leaf selected")
		}
		m = moveMouse(m, x, y+2)
		m = navigate(navigate(m, "g"), "g") // keyboard navigation clears hover
		m = navigate(m, "z")
		if !m.isCollapsed("a") || m.isCollapsed("c") {
			t.Fatal("keyboard navigation retained stale hover")
		}
		m = navigate(m, "z")
		m = moveMouse(m, x, y+2)
		m.reconcileIssues([]beads.Issue{{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "c"}, {ID: "e"}})
		m.selected = 0
		m = navigate(m, "z")
		if !m.isCollapsed("a") {
			t.Fatal("list refresh retained stale hover")
		}
		m = navigate(m, "z")
		m = moveMouse(m, x, y+2)
		updated, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 8})
		m = updated.(model)
		m.selected = 0
		m = navigate(m, "z")
		if !m.isCollapsed("a") {
			t.Fatal("resize retained stale hover")
		}
	}
}

func TestHoveredCollapseKeepsParentVisibleInCompactViewport(t *testing.T) {
	m := branchModel()
	m.height = 6 // one issue row
	m.selectRow(2)
	x, y, _, _ := m.issueViewport()
	m = moveMouse(m, x, y) // c is the scrolled visible row
	m.selected = 0          // unrelated prior selection
	m = navigate(m, "z")
	if m.selectedID() != "c" || !m.isCollapsed("c") || m.selected != m.visibleIssueStart() {
		t.Fatalf("collapsed parent not selected and visible: id=%s scroll=%d", m.selectedID(), m.visibleIssueStart())
	}
}

func TestCollapseKeyBelongsToInputModes(t *testing.T) {
	m := branchModel()
	m = navigate(m, "/")
	m = navigate(m, "z")
	if m.searchInput != "z" || len(m.rows) != 5 {
		t.Fatal("search did not consume z")
	}
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(model)
	m = navigate(m, "m")
	m = navigate(m, "z")
	if len(m.rows) != 5 || m.isCollapsed("a") {
		t.Fatal("modal let z toggle a branch")
	}
}
