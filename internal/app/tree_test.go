package app

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
)

func TestBuildTreeNestedOrphansAndDependencies(t *testing.T) {
	issues := []beads.Issue{
		{ID: "child-b", Parent: "root-b"},
		{ID: "orphan", Parent: "absent"},
		{ID: "grandchild", Parent: "child-a"},
		{ID: "root-b", Dependencies: []beads.Edge{{DependsOnID: "root-a", Type: "blocks"}}},
		{ID: "child-a", Parent: "root-b", Dependencies: []beads.Edge{{DependsOnID: "orphan", Type: "blocks"}}},
		{ID: "root-a", Dependencies: []beads.Edge{{DependsOnID: "child-a", Type: "blocks"}}},
	}
	want := []treeShape{
		{"orphan", 0, nil, false},
		{"root-a", 0, nil, false},
		{"root-b", 0, nil, true},
		{"child-a", 1, []bool{false}, false},
		{"grandchild", 2, []bool{false, true}, true},
		{"child-b", 1, []bool{false}, true},
	}
	assertTreeShape(t, buildTree(issues), want)
	// A refresh can return the same issues in an arbitrary different order.
	for left, right := 0, len(issues)-1; left < right; left, right = left+1, right-1 {
		issues[left], issues[right] = issues[right], issues[left]
	}
	assertTreeShape(t, buildTree(issues), want)
}

func TestBuildTreeCyclesKeepEveryIssueReachable(t *testing.T) {
	issues := []beads.Issue{
		{ID: "z", Parent: "m"},
		{ID: "m", Parent: "a"},
		{ID: "a", Parent: "z"},
		{ID: "branch", Parent: "m"},
		{ID: "self", Parent: "self"},
		{ID: "missing", Parent: "unknown"},
		{ID: "outside", Parent: "branch"},
	}
	want := []treeShape{
		{"a", 0, nil, false},
		{"m", 1, []bool{true}, true},
		{"branch", 2, []bool{true, false}, false},
		{"outside", 3, []bool{true, false, true}, true},
		{"z", 2, []bool{true, false}, true},
		{"missing", 0, nil, false},
		{"self", 0, nil, true},
	}
	assertTreeShape(t, buildTree(issues), want)
	// Starting at another point in the cycle must cut the same edge.
	issues[0], issues[2] = issues[2], issues[0]
	assertTreeShape(t, buildTree(issues), want)
}

func priorityPtr(p int) *int { return &p }

func createdTime(t *testing.T, value string) *time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatal(err)
	}
	return &parsed
}

// Sibling ordering is priority ascending, then creation instant descending,
// then ID ascending; missing values sort after known ones at each step.
func TestBuildTreeSiblingOrderingPriorityThenCreation(t *testing.T) {
	issues := []beads.Issue{
		{ID: "no-priority"},
		{ID: "p2-root", Priority: priorityPtr(2), CreatedAt: createdTime(t, "2025-01-01T00:00:00Z")},
		{ID: "p2-child-low", Parent: "p2-root", Priority: priorityPtr(4)},
		{ID: "p2-child-high", Parent: "p2-root", Priority: priorityPtr(1)},
		{ID: "p0-no-date", Priority: priorityPtr(0)},
		{ID: "p0-old", Priority: priorityPtr(0), CreatedAt: createdTime(t, "2024-01-01T00:00:00Z")},
		{ID: "p0-new", Priority: priorityPtr(0), CreatedAt: createdTime(t, "2024-01-02T12:00:00+02:00")},
		{ID: "p0-tie-b", Priority: priorityPtr(0), CreatedAt: createdTime(t, "2024-06-01T02:00:00+02:00")},
		{ID: "p0-tie-a", Priority: priorityPtr(0), CreatedAt: createdTime(t, "2024-06-01T00:00:00Z")},
	}
	want := []treeShape{
		{"p0-tie-a", 0, nil, false}, // equal instant across zones, ID tie-break
		{"p0-tie-b", 0, nil, false},
		{"p0-new", 0, nil, false}, // 2024-01-02T10:00:00Z
		{"p0-old", 0, nil, false},
		{"p0-no-date", 0, nil, false}, // missing date after known dates
		{"p2-root", 0, nil, false},    // newer creation never outranks priority
		{"p2-child-high", 1, []bool{true}, false},
		{"p2-child-low", 1, []bool{true}, true},
		{"no-priority", 0, nil, true}, // missing priority after known priorities
	}
	assertTreeShape(t, buildTree(issues), want)
}

// Status filtering preserves hierarchy and sibling ordering even when only
// descendants match the selected status.
func TestFilterProjectionSiblingOrdering(t *testing.T) {
	m := filteredModel([]beads.Issue{
		{ID: "hidden-parent", IssueType: "epic", Status: "closed"},
		{ID: "promoted-old", Parent: "hidden-parent", IssueType: "task", Status: "open",
			Priority: priorityPtr(1), CreatedAt: createdTime(t, "2024-01-01T00:00:00Z")},
		{ID: "promoted-new", Parent: "hidden-parent", IssueType: "task", Status: "open",
			Priority: priorityPtr(1), CreatedAt: createdTime(t, "2024-02-01T00:00:00Z")},
		{ID: "parent", IssueType: "epic", Status: "open"},
		{ID: "child-low", Parent: "parent", IssueType: "task", Status: "open", Priority: priorityPtr(3)},
		{ID: "child-high", Parent: "parent", IssueType: "task", Status: "open", Priority: priorityPtr(0)},
	})
	m.setFilter(filterOpen)
	assertTreeShape(t, m.scopeRows, []treeShape{
		{"hidden-parent", 0, nil, false},
		{"promoted-new", 1, []bool{true}, false},
		{"promoted-old", 1, []bool{true}, true},
		{"parent", 0, nil, true},
		{"child-high", 1, []bool{false}, false},
		{"child-low", 1, []bool{false}, true},
	})
	if m.scopeRows[1].Issue.Parent != "hidden-parent" {
		t.Fatal("projection changed the real parent of a matching issue")
	}
}

// A refresh that reprioritizes issues reorders rows but keeps selection by
// issue ID. Scroll anchoring is covered by
// TestCollapsedRefreshReparentSelectionAndScroll.
func TestRefreshReorderKeepsSelection(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "a", Priority: priorityPtr(0)},
		{ID: "b", Priority: priorityPtr(1)},
		{ID: "c", Parent: "b", Priority: priorityPtr(2)},
		{ID: "d", Priority: priorityPtr(3)},
	})
	m.height = 5
	m.selectRow(3) // d, last before the refresh
	m.reconcileIssues([]beads.Issue{
		{ID: "a", Priority: priorityPtr(3)},
		{ID: "b", Priority: priorityPtr(2)},
		{ID: "c", Parent: "b", Priority: priorityPtr(1)},
		{ID: "d", Priority: priorityPtr(0)},
	})
	assertFilterIDs(t, m.rows, "d", "b", "c", "a")
	if m.selectedID() != "d" {
		t.Fatalf("reorder lost selection by ID: selected=%q row=%d", m.selectedID(), m.selected)
	}
}

// Missing parents and deterministic cycle cuts decide root status before
// eligibility: an open normalized root keeps its whole tree, a non-open one
// loses every descendant, including open ones.
func TestOpenTreeScopeMissingParentsAndCycles(t *testing.T) {
	issues := []beads.Issue{
		{ID: "orphan-open", Parent: "absent", Status: "open"},
		{ID: "orphan-kid", Parent: "orphan-open", Status: "closed"},
		{ID: "orphan-shut", Parent: "gone", Status: "closed"},
		{ID: "orphan-shut-kid", Parent: "orphan-shut", Status: "open"},
		{ID: "cyc-a", Parent: "cyc-b", Status: "open"},
		{ID: "cyc-b", Parent: "cyc-a", Status: "closed"},
		{ID: "shut-cyc-a", Parent: "shut-cyc-b", Status: "closed"},
		{ID: "shut-cyc-b", Parent: "shut-cyc-a", Status: "open"},
	}
	full := buildTree(issues)
	got := openTreeScope(full, full)
	assertTreeShape(t, got, []treeShape{
		{"cyc-a", 0, nil, false},
		{"cyc-b", 1, []bool{true}, true},
		{"orphan-open", 0, nil, true},
		{"orphan-kid", 1, []bool{false}, true},
	})
	if got[3].Issue.Parent != "orphan-open" || len(got) != 4 {
		t.Fatal("projection changed raw parents or dropped eligible rows")
	}
}

type treeShape struct {
	id        string
	depth     int
	ancestors []bool
	last      bool
}

func TestRevealNormalizedTreeFromDescendant(t *testing.T) {
	for _, tc := range []struct {
		name, selected, root string
		issues               []beads.Issue
		want                 []treeShape
	}{
		{"cycle", "z", "a", []beads.Issue{
			{ID: "z", Parent: "m", Status: "open"}, {ID: "m", Parent: "a", Status: "blocked"}, {ID: "a", Parent: "z", Status: "closed"},
			{ID: "branch", Parent: "m", Status: "deferred", Priority: priorityPtr(0)}, {ID: "unrelated", Status: "open"},
		}, []treeShape{{"a", 0, nil, true}, {"m", 1, []bool{false}, true}, {"branch", 2, []bool{false, false}, false}, {"z", 2, []bool{false, false}, true}}},
		{"missing parent", "leaf", "orphan", []beads.Issue{
			{ID: "orphan", Parent: "missing", Status: "closed"}, {ID: "leaf", Parent: "orphan", Status: "open"},
			{ID: "orphan.1", Status: "open"}, {ID: "dependency", Status: "open", Dependencies: []beads.Edge{{DependsOnID: "orphan", Type: "blocks"}}},
		}, []treeShape{{"orphan", 0, nil, true}, {"leaf", 1, []bool{false}, true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := filteredModel(tc.issues)
			m.setFilter(filterOpen)
			if !m.selectScopedIssue(tc.selected) {
				t.Fatal("fixture descendant unavailable")
			}
			m = navigate(m, "P")
			assertTreeShape(t, m.rows, tc.want)
			if m.selectedID() != tc.root || len(m.fullRows) != len(tc.issues) {
				t.Fatal("reveal lost normalized root or source")
			}
			for _, row := range m.rows {
				for _, issue := range tc.issues {
					if row.Issue.ID == issue.ID && row.Issue.Parent != issue.Parent {
						t.Fatal("reveal rewrote raw parent")
					}
				}
			}
		})
	}
}

func assertTreeShape(t *testing.T, rows []treeRow, want []treeShape) {
	t.Helper()
	got := make([]treeShape, 0, len(rows))
	for _, row := range rows {
		got = append(got, treeShape{row.Issue.ID, row.Depth, row.AncestorHasNext, row.IsLast})
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tree rows:\n got: %#v\nwant: %#v", got, want)
	}
}

func TestCollapsedProjectionNestedGuidesAndSource(t *testing.T) {
	issues := []beads.Issue{
		{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "c", Parent: "b"},
		{ID: "d", Parent: "b"}, {ID: "e", Parent: "a"}, {ID: "f"},
	}
	m := navigationModel(issues)
	m.selectRow(1) // b
	m.toggleCollapse()
	assertTreeShape(t, m.rows, []treeShape{
		{"a", 0, nil, false}, {"b", 1, []bool{true}, false},
		{"e", 1, []bool{true}, true}, {"f", 0, nil, true},
	})
	if len(m.issues) != len(issues) || len(m.fullRows) != len(issues) || !m.isCollapsed("b") {
		t.Fatal("collapse changed source tree or state")
	}
	m.selectRow(2) // e, a leaf
	m.toggleCollapse()
	if m.isCollapsed("e") || len(m.rows) != 4 {
		t.Fatal("leaf was collapsed")
	}
	m.selectRow(1)
	m.toggleCollapse()
	assertTreeShape(t, m.rows, []treeShape{
		{"a", 0, nil, false}, {"b", 1, []bool{true}, false},
		{"c", 2, []bool{true, true}, false}, {"d", 2, []bool{true, true}, true},
		{"e", 1, []bool{true}, true}, {"f", 0, nil, true},
	})
	m.selectRow(2)
	m.toggleCollapse() // leaf c
	m.selectRow(1)
	m.toggleCollapse()
	m.selectRow(0)
	m.toggleCollapse()
	m.toggleCollapse()
	if len(m.rows) != 4 || !m.isCollapsed("b") {
		t.Fatal("nested collapsed branch did not survive ancestor expansion")
	}
	m.selectRow(1)
	m.toggleCollapse()
	if len(m.rows) != len(issues) {
		t.Fatal("expansion lost hidden source descendants")
	}
}

func TestCollapsedRefreshReparentSelectionAndScroll(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "c", Parent: "b"},
		{ID: "d", Parent: "a"}, {ID: "e"}, {ID: "f"},
	})
	m.height = 7
	m.selectRow(2) // c
	m.collapsed = map[string]map[string]bool{"": {"b": true}}
	m.reconcileIssues(m.issues)
	if m.selectedID() != "c" || m.isCollapsed("b") || m.visibleIssueStart() > m.selected {
		t.Fatalf("hidden selection was not revealed by ID: %q", m.selectedID())
	}
	m.selectRow(4)              // e
	m.collapsed[""]["b"] = true // user collapses b after moving selection away
	m.reconcileIssues(m.issues)
	m.reconcileIssues([]beads.Issue{
		{ID: "f"}, {ID: "e"}, {ID: "d", Parent: "a"},
		{ID: "c", Parent: "d"}, {ID: "b", Parent: "a"}, {ID: "a"},
	})
	if m.selectedID() != "e" || !m.collapsed[""]["b"] || m.isCollapsed("b") || len(m.rows) != 6 {
		t.Fatalf("reparent lost selection, branch state or visible issue: %q", m.selectedID())
	}
	m.reconcileIssues([]beads.Issue{{ID: "b", Parent: "gone"}, {ID: "c", Parent: "b"}, {ID: "e"}})
	if !m.isCollapsed("b") || len(m.rows) != 2 || m.selectedID() != "e" {
		t.Fatalf("orphaned branch did not retain its collapse: %q", m.selectedID())
	}
	m.reconcileIssues([]beads.Issue{{ID: "c", Parent: "b"}, {ID: "e"}})
	if m.collapsed[""]["b"] || m.selectedID() != "e" || len(m.rows) != 2 {
		t.Fatal("removed collapsed ID not pruned or surviving issue hidden")
	}
}

func TestCollapsedScopesSurviveFocusAndRootRemoval(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "c", Parent: "b"},
		{ID: "d", Parent: "a"}, {ID: "e"},
	})
	m.selectRow(1)
	m.toggleCollapse()
	m.toggleFocus()
	if len(m.rows) != 2 || m.isCollapsed("b") {
		t.Fatal("focused scope inherited full-tree collapse")
	}
	m.toggleCollapse()
	if len(m.rows) != 1 || !m.isCollapsed("b") {
		t.Fatal("focused scope collapse failed")
	}
	m.toggleFocus()
	if m.selectedID() != "b" || len(m.rows) != 4 || !m.isCollapsed("b") {
		t.Fatal("exiting focus lost full-scope collapse")
	}
	m.toggleCollapse()
	if len(m.rows) != 5 {
		t.Fatal("full-scope expansion did not restore children")
	}
	m.toggleFocus()
	if !m.isCollapsed("b") || len(m.rows) != 1 {
		t.Fatal("focused collapse was lost on re-entry")
	}
	m.reconcileIssues([]beads.Issue{{ID: "a"}, {ID: "c", Parent: "a"}, {ID: "d", Parent: "a"}, {ID: "e"}})
	if m.focusRootID != "" || m.selectedID() != "a" || m.collapsed["b"] != nil {
		t.Fatal("deleted focused root did not restore and prune scope")
	}
}

func TestCollapsedSearchPreviewCancelAndMatchNavigation(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "a", Title: "root"}, {ID: "b", Parent: "a", Title: "left"},
		{ID: "c", Parent: "b", Title: "needle one"},
		{ID: "d", Parent: "a", Title: "right"}, {ID: "e", Parent: "d", Title: "needle two"},
		{ID: "f", Title: "other root"}, {ID: "g", Parent: "f", Title: "unrelated"},
	})
	m.width, m.height = 30, 7
	m = navigate(m, "j") // b
	m = navigate(m, "z")
	m = navigate(m, "j") // d
	m = navigate(m, "z")
	m = navigate(m, "G") // g
	m = navigate(m, "k") // f
	m = navigate(m, "z")
	m = navigate(navigate(m, "g"), "g") // a
	m = navigate(m, "z")
	if len(m.rows) != 2 {
		t.Fatalf("initial projection = %d rows", len(m.rows))
	}
	m.detailsScroll = 2
	m = navigate(m, "/")
	for _, key := range "needle" {
		m = navigate(m, string(key))
	}
	if m.selectedID() != "c" || m.isCollapsed("a") || m.isCollapsed("b") || !m.isCollapsed("d") || !m.isCollapsed("f") ||
		m.searchMatchCount("needle") != 2 || m.selected < m.visibleIssueStart() || m.selected >= m.visibleIssueStart()+m.issueViewportHeight() {
		t.Fatalf("search failed to reveal only matching path: selected=%q collapsed=%v rows=%v", m.selectedID(), m.collapsed[""], m.rows)
	}
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.selectedID() != "a" || m.detailsScroll != 2 || len(m.rows) != 2 || !m.isCollapsed("a") || !m.isCollapsed("b") || !m.isCollapsed("d") || !m.isCollapsed("f") {
		t.Fatalf("cancel did not restore selection and collapse state: selected=%q collapsed=%v", m.selectedID(), m.collapsed[""])
	}
	m = navigate(m, "/")
	for _, key := range "needle" {
		m = navigate(m, string(key))
	}
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = navigate(m, "]")
	if m.selectedID() != "e" || m.isCollapsed("d") || !m.isCollapsed("f") {
		t.Fatalf("next hidden match did not reveal its path: %q %+v", m.selectedID(), m.collapsed[""])
	}
	m = navigate(m, "[")
	if m.selectedID() != "c" {
		t.Fatalf("previous match did not return to hidden descendant: %q", m.selectedID())
	}
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 18, Height: 6})
	m = updated.(model)
	if m.selected < m.visibleIssueStart() || m.selected >= m.visibleIssueStart()+m.issueViewportHeight() {
		t.Fatalf("narrow resize hid revealed match: row=%d scroll=%d", m.selected, m.scroll)
	}
	x, y, _, _ := m.issueViewport()
	m = moveMouse(m, x, y) // hover must hit the newly projected visible row
	if m.selectedID() != m.rows[m.visibleIssueStart()].Issue.ID {
		t.Fatal("hover used the stale pre-reveal row geometry")
	}
}

func TestCollapsedFocusedSearchWatchAndParentReveal(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "a"}, {ID: "b", Parent: "a"},
		{ID: "c", Parent: "b", Title: "needle"}, {ID: "d", Parent: "b"},
		{ID: "e", Parent: "d", Title: "needle"}, {ID: "x", Parent: "a", Title: "needle outside"},
	})
	m = navigate(m, "j")                                      // b
	m.collapsed = map[string]map[string]bool{"": {"a": true}} // saved List keeps its own collapse state
	m = navigate(m, "w")
	m = navigate(m, "z") // b collapsed only in focused scope
	m = navigate(m, "/")
	for _, key := range "outside" {
		m = navigate(m, string(key))
	}
	if m.searchMatchCount("outside") != 0 || m.selectedID() != "b" {
		t.Fatal("focused search leaked outside focused subtree")
	}
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	m = navigate(m, "/")
	for _, key := range "needle" {
		m = navigate(m, string(key))
	}
	if m.selectedID() != "c" || m.isCollapsed("b") || m.searchMatchCount("needle") != 2 {
		t.Fatalf("focused search failed to reveal descendant: selected=%q rows=%d", m.selectedID(), len(m.rows))
	}
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = navigate(m, "]") // e is inside d
	if m.selectedID() != "e" {
		t.Fatalf("focused repeat failed: %q", m.selectedID())
	}
	m = navigate(m, "r")
	updated, _ := m.Update(loadedMsg{issues: []beads.Issue{
		{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "c", Parent: "b", Title: "needle"},
		{ID: "d", Parent: "b"}, {ID: "e", Parent: "d", Title: "needle"},
		{ID: "h", Parent: "b", Title: "needle new"}, {ID: "x", Parent: "a", Title: "needle outside"},
	}, generation: m.watchGeneration})
	m = updated.(model)
	if m.selectedID() != "e" || m.focusRootID != "b" || m.searchMatchCount("needle") != 3 || !m.collapsed[""]["a"] {
		t.Fatal("refresh lost selected ID, focus boundary or unrelated full-scope collapse")
	}
	m = navigate(m, "g")
	m = navigate(m, "g")
	m = navigate(m, "@") // the parent a remains visible although its descendants are collapsed
	if m.focusRootID != "" || m.selectedID() != "a" || !m.isCollapsed("a") {
		t.Fatalf("@ did not exit focused root into preserved full scope: %q focus=%q", m.selectedID(), m.focusRootID)
	}
}

func TestCollapsedWatchReparentsSelectedIssueAndRefreshesSearchPreview(t *testing.T) {
	issues := []beads.Issue{
		{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "c", Parent: "b", Title: "needle"},
		{ID: "d", Parent: "a"}, {ID: "e", Parent: "d"}, {ID: "x", Title: "outside"},
	}
	m := navigationModel(issues)
	m = navigate(m, "j") // b
	m = navigate(m, "z")
	m = navigate(m, "j") // d
	m = navigate(m, "z")
	m = navigate(m, "/")
	for _, key := range "needle" {
		m = navigate(m, string(key))
	}
	if m.selectedID() != "c" || m.isCollapsed("b") || !m.isCollapsed("d") {
		t.Fatal("initial preview did not reveal only its ancestor")
	}
	m.startLoad() // watcher finishes while search owns the keyboard
	updated, _ := m.Update(loadedMsg{issues: []beads.Issue{
		{ID: "aa", Title: "inserted"}, {ID: "a"}, {ID: "b", Parent: "a"},
		{ID: "c", Parent: "d", Title: "needle"}, {ID: "d", Parent: "a"},
		{ID: "e", Parent: "d"}, {ID: "x", Title: "outside"},
	}, generation: m.watchGeneration})
	m = updated.(model)
	if m.selectedID() != "c" || m.isCollapsed("d") || !m.collapsed[""]["b"] || m.searchMatchCount("needle") != 1 {
		t.Fatalf("preview refresh did not follow reparent by ID: selected=%q collapsed=%v", m.selectedID(), m.collapsed[""])
	}
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.selectedID() != "d" || !m.isCollapsed("d") || !m.collapsed[""]["b"] {
		t.Fatalf("cancel after refresh leaked preview expansion: selected=%q collapsed=%v", m.selectedID(), m.collapsed[""])
	}
	m = navigate(m, "/")
	for _, key := range "needle" {
		m = navigate(m, string(key))
	}
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = navigate(m, "@") // return to d before restoring its collapse
	m = navigate(m, "z")
	m = navigate(m, "r")
	updated, _ = m.Update(loadedMsg{issues: []beads.Issue{
		{ID: "aa", Title: "inserted"}, {ID: "a"}, {ID: "b", Parent: "a"},
		{ID: "c", Parent: "d", Title: "needle"}, {ID: "d", Parent: "a"},
		{ID: "new", Parent: "b", Title: "needle created"}, {ID: "x", Title: "outside"},
	}, generation: m.watchGeneration})
	m = updated.(model)
	if m.selectedID() != "d" || !m.isCollapsed("d") || !m.isCollapsed("b") || m.searchMatchCount("needle") != 2 {
		t.Fatalf("external create/delete expanded branches or lost selection: selected=%q collapsed=%v", m.selectedID(), m.collapsed[""])
	}
	m = navigate(m, "]") // first match c under collapsed d
	if m.selectedID() != "c" || m.isCollapsed("d") || !m.isCollapsed("b") {
		t.Fatalf("first hidden match not revealed: selected=%q collapsed=%v", m.selectedID(), m.collapsed[""])
	}
	m = navigate(m, "]") // then the externally created match under b
	if m.selectedID() != "new" || m.isCollapsed("b") {
		t.Fatalf("new hidden match not revealed: selected=%q collapsed=%v", m.selectedID(), m.collapsed[""])
	}
	m = navigate(m, "r")
	updated, _ = m.Update(loadedMsg{issues: []beads.Issue{
		{ID: "aa"}, {ID: "a"}, {ID: "b", Parent: "a"}, {ID: "c", Parent: "d", Title: "needle"},
		{ID: "d", Parent: "a"}, {ID: "x", Title: "outside"},
	}, generation: m.watchGeneration})
	m = updated.(model)
	if m.selectedID() != "a" || m.selected >= len(m.rows) || m.selected < 0 {
		t.Fatalf("deleted selection left stale index: selected=%q row=%d", m.selectedID(), m.selected)
	}
}

func TestCollapsedParentJumpAndCreatedIssueReveal(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "g"}, {ID: "a", Parent: "g"}, {ID: "b", Parent: "a"},
		{ID: "c", Parent: "b"}, {ID: "d"}, {ID: "e", Parent: "d"},
	})
	m = navigate(m, "G") // c
	m = navigate(m, "k") // b
	m.collapsed = map[string]map[string]bool{"": {"g": true, "d": true}}
	m = navigate(m, "w") // focus b; save dormant List collapse choices
	m = navigate(m, "@") // a is hidden by collapsed grandparent g in full scope
	if m.focusRootID != "" || m.selectedID() != "a" || m.isCollapsed("g") || !m.isCollapsed("d") {
		t.Fatalf("parent jump failed to reveal ancestor path: selected=%q collapsed=%v", m.selectedID(), m.collapsed[""])
	}
	m = navigate(m, "z") // collapse a before the created descendant is reloaded
	m.creationOpen = true
	m.creationCreatedID, m.creationReloadID = "new", "new"
	m.startLoad()
	updated, _ := m.Update(loadedMsg{issues: []beads.Issue{
		{ID: "g"}, {ID: "a", Parent: "g"}, {ID: "b", Parent: "a"},
		{ID: "c", Parent: "b"}, {ID: "new", Parent: "c"}, {ID: "d"}, {ID: "e", Parent: "d"},
	}, generation: m.watchGeneration})
	m = updated.(model)
	if m.creationOpen || m.selectedID() != "new" || m.isCollapsed("a") || !m.isCollapsed("d") || m.selected >= len(m.rows) {
		t.Fatalf("created issue not revealed through collapsed path: selected=%q collapsed=%v", m.selectedID(), m.collapsed[""])
	}
}

type collapseSmokeProgram struct {
	model
	parent string
	ready  chan model
	keys   chan model
}

func (p collapseSmokeProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := p.model.Update(msg)
	p.model = next.(model)
	if _, ok := msg.(loadedMsg); ok {
		for i := range p.rows {
			if p.rows[i].Issue.ID == p.parent {
				p.selectRow(i)
				p.toggleCollapse()
				select {
				case p.ready <- p.model:
				default:
				}
				break
			}
		}
	}
	if _, ok := msg.(tea.KeyMsg); ok {
		p.keys <- p.model
	}
	return p, cmd
}

// Opt-in real-terminal projection smoke using an initialized disposable bd
// project; the z keyboard binding belongs to the subsequent interaction task.
func TestRealBDCollapsedProjectionProgram(t *testing.T) {
	dir := os.Getenv("BDV_TEST_ISOLATED_BEADS_PROJECT")
	if dir == "" {
		t.Skip("set BDV_TEST_ISOLATED_BEADS_PROJECT to a disposable initialized bd project")
	}
	if _, err := exec.LookPath("bd"); err != nil {
		t.Skip("bd is not installed")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	systemTemp, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(resolved, temp+string(os.PathSeparator)) && !strings.HasPrefix(resolved, systemTemp+string(os.PathSeparator)) {
		t.Fatal("real projection smoke requires a disposable project under a temporary directory")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	client := beads.NewClient(dir)
	parent, err := client.Create(ctx, beads.CreateRequest{Title: "TUI projection parent"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := client.Create(ctx, beads.CreateRequest{Title: "TUI projection child", Parent: parent})
	if err != nil {
		t.Fatal(err)
	}
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	ready, keys := make(chan model, 1), make(chan model, 2)
	program := tea.NewProgram(collapseSmokeProgram{model: newModel(ctx, client), parent: parent, ready: ready, keys: keys}, tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	finished := make(chan struct{})
	go func() { program.Run(); close(finished) }()
	defer program.Kill()
	wait := func(ch <-chan model) model {
		t.Helper()
		select {
		case m := <-ch:
			return m
		case <-ctx.Done():
			t.Fatal("TUI did not process projection or keyboard input")
			return model{}
		}
	}
	m := wait(ready)
	if !m.isCollapsed(parent) || len(m.fullRows) != len(m.issues) || visibleTreeIndex(m.scopeRows, m.rows, child) != m.selected || !m.rowContains(child) {
		t.Fatal("real bd descendant was lost from the complete tree or scope")
	}
	for _, wantFocus := range []string{parent, ""} {
		if _, err := writer.Write([]byte{'w'}); err != nil {
			t.Fatal(err)
		}
		m = wait(keys)
		if m.focusRootID != wantFocus || m.selectedID() != parent {
			t.Fatalf("focus transition lost selected collapsed issue: focus=%q selected=%q", m.focusRootID, m.selectedID())
		}
	}
	if !m.isCollapsed(parent) || len(m.issues) != len(m.fullRows) {
		t.Fatal("return from focus lost full-tree collapse or source issues")
	}
	if _, err := writer.Write([]byte{'q'}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
	case <-ctx.Done():
		t.Fatal("TUI did not exit")
	}
}
