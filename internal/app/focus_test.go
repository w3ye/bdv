package app

import (
	"errors"
	"strings"
	"testing"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
)

// Existing subtree tests cannot catch excluded descendants being reintroduced
// or promoted selected rows being admitted by their own status in open-trees.
func TestMarkedFocusProjectsExactMembershipBeforeFiltering(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "a", Status: "open"},
		{ID: "b", Parent: "a", Status: "open"},
		{ID: "c", Parent: "b", Status: "closed"},
		{ID: "d", Parent: "a", Status: "closed"},
		{ID: "x", Status: "closed"},
		{ID: "y", Parent: "x", Status: "open"},
	})
	m = markCursor(m) // a, b, c, d
	m.selectScopedIssue("b")
	m = markCursor(m) // exclude b and c
	m.selectScopedIssue("c")
	m = markCursor(m) // select c past excluded b
	m.selectScopedIssue("y")
	m = markCursor(m)
	m.setFilter(filterOpenTrees)
	m = navigate(m, "w")
	assertFilterIDs(t, m.rows, "a", "c", "d")
	assertTreeShape(t, m.rows, []treeShape{
		{"a", 0, nil, true},
		{"c", 1, []bool{false}, false},
		{"d", 1, []bool{false}, true},
	})
	if m.rows[1].Issue.Parent != "b" {
		t.Fatal("focus rewrote source parent")
	}
	m.setFilter(filterAll)
	assertFilterIDs(t, m.rows, "a", "c", "d", "y")
	m.selectScopedIssue("c")
	m = markCursor(m) // mutable marks must not change this focus
	assertFilterIDs(t, m.rows, "a", "c", "d", "y")
	m = navigate(m, "w")
	if m.selectedID() != "c" || m.focusActive() {
		t.Fatal("focus exit lost current issue")
	}
	assertMarked(t, m, "a", "d", "y")
	m = navigate(m, "w")
	assertFilterIDs(t, m.rows, "a", "d") // restored List filter still excludes y's closed-root tree
	if !strings.Contains(m.View(), "FOCUS 3 issues") {
		t.Fatal("marked focus heading must count snapshot members")
	}
}

func TestMarkedFocusRefreshRetainsSurvivingIDsAndRejectsNewChildren(t *testing.T) {
	m := navigationModel([]beads.Issue{{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "x"}})
	m = navigate(markCursor(m), "w")
	m = navigate(m, "r")
	next, _ := m.Update(loadedMsg{err: errors.New("offline"), generation: m.watchGeneration})
	m = next.(model)
	assertFilterIDs(t, m.rows, "a", "b")
	m = navigate(m, "r")
	next, _ = m.Update(loadedMsg{issues: []beads.Issue{
		{ID: "b", Parent: "x"}, {ID: "new", Parent: "b"}, {ID: "x"},
	}, generation: m.watchGeneration})
	m = next.(model)
	assertFilterIDs(t, m.rows, "b")
	if !m.focusActive() || m.rows[0].Depth != 0 || m.rows[0].Issue.Parent != "x" {
		t.Fatal("surviving reparented member must remain focused as a projected root")
	}
	m.setFilter(filterOpen) // no visible members, but b still belongs to focus
	assertFilterIDs(t, m.rows)
	m = navigate(m, "w")
	if m.focusActive() {
		t.Fatal("w must exit even when filters hide every member")
	}
	m = navigate(m, "w") // marks can enter focus with no cursor
	m.setFilter(filterAll)
	assertFilterIDs(t, m.rows, "b")
	m = navigate(navigate(m, "/"), "b")
	m.startLoad() // watcher refresh while search owns the keyboard
	next, _ = m.Update(loadedMsg{issues: []beads.Issue{{ID: "x"}}, generation: m.watchGeneration})
	m = next.(model)
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	assertFilterIDs(t, m.rows, "x")
	if m.focusActive() || !strings.Contains(m.feedback, "Focused issues are no longer") {
		t.Fatal("losing every member must exit focus with feedback")
	}
}

func TestMarkedFocusParentNavigationHonorsMembership(t *testing.T) {
	for _, key := range []string{"p", "@", "P"} {
		t.Run(key, func(t *testing.T) {
			m := navigationModel([]beads.Issue{
				{ID: "a", Status: "closed"}, {ID: "b", Parent: "a", Status: "open"}, {ID: "x", Status: "open"},
			})
			m.selectScopedIssue("b")
			m = navigate(markCursor(m), "w")
			m.setFilter(filterOpen)
			m = navigate(m, key)
			if key == "p" {
				assertFilterIDs(t, m.rows, "b")
				if m.selectedID() != "b" || !strings.Contains(m.feedback, "outside the focused selection") {
					t.Fatal("p escaped marked membership")
				}
			} else {
				if m.focusActive() || m.selectedID() != "a" {
					t.Fatal("parent reveal failed to leave marked focus")
				}
				if key == "P" {
					assertFilterIDs(t, m.rows, "a", "b")
				}
			}
			assertMarked(t, m, "b")
		})
	}
}

func TestMarkedFocusCollapseSearchAndRefreshUseIndependentScopes(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "a"}, {ID: "b", Parent: "a", Title: "needle"}, {ID: "x"},
		{ID: `["a","b","x"]`}, {ID: "collision-child", Parent: `["a","b","x"]`},
	})
	// A valid issue ID that equals the serialized snapshot must stay independent.
	m.selectScopedIssue(`["a","b","x"]`)
	m = navigate(navigate(m, "w"), "z")
	m = navigate(m, "w")
	m.selectScopedIssue("a")
	m = markCursor(m)
	m.selectScopedIssue("x")
	m = markCursor(m)
	m = navigate(m, "w")
	assertFilterIDs(t, m.rows, "a", "b", "x")
	m = navigate(m, "z")
	assertFilterIDs(t, m.rows, "a", "x")
	m = navigate(m, "w")
	m.selectScopedIssue("a")
	if m.isCollapsed("a") {
		t.Fatal("snapshot collapse leaked into unfocused view")
	}
	m = navigate(m, "w")
	assertFilterIDs(t, m.rows, "a", "x")
	m = navigate(navigate(m, "/"), "needle")
	if m.selectedID() != "b" {
		t.Fatal("search did not expand snapshot branch")
	}
	m.startLoad()
	next, _ := m.Update(loadedMsg{issues: []beads.Issue{
		{ID: "a"}, {ID: "b", Parent: "a", Title: "needle"},
		{ID: `["a","b","x"]`}, {ID: "collision-child", Parent: `["a","b","x"]`},
	}, generation: m.watchGeneration})
	m = next.(model)
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	assertFilterIDs(t, m.rows, "a")
	if !m.isCollapsed("a") {
		t.Fatal("partial deletion lost the snapshot's search restoration scope")
	}
	m = navigate(m, "w")
	// Clear remaining marks through Space before checking single-root state.
	m.selectScopedIssue("a")
	m = markCursor(m)
	m.selectScopedIssue(`["a","b","x"]`)
	m = navigate(m, "w")
	assertFilterIDs(t, m.rows, `["a","b","x"]`)
}
