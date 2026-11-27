package app

import (
	"slices"
	"strings"
	"testing"

	"bdv/internal/beads"
	"github.com/charmbracelet/x/ansi"
)

func dependencyViewFixture() []beads.Issue {
	return []beads.Issue{
		{ID: "a", IssueType: "epic", Status: "open"},
		{ID: "a-task", Parent: "a", Title: "match dependent", Status: "open", Dependencies: []beads.Edge{{IssueID: "a-task", DependsOnID: "z-task", Type: "blocks"}}},
		{ID: "z", IssueType: "epic", Status: "closed"},
		{ID: "z-task", Parent: "z", Title: "match prerequisite", Status: "closed"},
	}
}

func dependencyVisibleIDs(m model) []string {
	var ids []string
	for _, row := range m.rows {
		ids = append(ids, row.Issue.ID)
	}
	return ids
}

// These exercise input-to-render behavior, not the graph helper's sorting
// contract: stale projections, scope loss and stale detail caches are the risks.
func TestDependencyViewToggleScopeAndRefresh(t *testing.T) {
	m := navigationModel(dependencyViewFixture())
	m.width, m.height = 300, 40
	m = navigate(m, "z") // collapse a in the default hierarchy
	m = navigate(m, "o")
	want := []string{"a", "z", "z-task", "a-task"}
	if got := dependencyVisibleIDs(m); !slices.Equal(got, want) {
		t.Fatalf("flat dependency order: %v", got)
	}
	m = navigate(m, "z") // collapse is inactive, not a hidden hierarchy edit
	m.selectScopedIssue("a-task")
	rendered := ansi.Strip(strings.Join(m.issueLines(20, 300), "\n"))
	for _, text := range []string{"epic: a", "prerequisites: z-task"} {
		if !strings.Contains(rendered, text) {
			t.Fatalf("missing row context %q: %s", text, rendered)
		}
	}
	if !strings.Contains(ansi.Strip(m.View()), "Dependency") {
		t.Fatal("mode not displayed")
	}
	m.reconcileIssues(dependencyViewFixture())
	if m.selectedID() != "a-task" || !slices.Equal(dependencyVisibleIDs(m), want) {
		t.Fatal("refresh lost ordering or selection")
	}
	m.setFilter(filterOpenTrees)
	if slices.Contains(dependencyVisibleIDs(m), "z-task") {
		t.Fatal("filter unexpectedly admitted prerequisite tree")
	}
	if details := strings.Join(m.detailContent(300), "\n"); !strings.Contains(details, "z-task (outside scope)") {
		t.Fatalf("hidden prerequisite not explained: %s", details)
	}
	m = navigate(m, "o")
	if got := dependencyVisibleIDs(m); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("hierarchy collapse not restored: %v", got)
	}
}

func TestDependencyViewCyclesAndDetailInvalidation(t *testing.T) {
	issues := []beads.Issue{
		{ID: "a", Parent: "epic", Dependencies: []beads.Edge{{IssueID: "a", DependsOnID: "b", Type: "blocks"}}},
		{ID: "b", Dependencies: []beads.Edge{{IssueID: "b", DependsOnID: "a", Type: "blocks"}}},
		{ID: "c", Dependencies: []beads.Edge{{IssueID: "c", DependsOnID: "a", Type: "blocks"}, {IssueID: "c", DependsOnID: "missing", Type: "blocks"}}},
		{ID: "epic", IssueType: "epic"},
	}
	m := navigate(navigationModel(issues), "o")
	m.width, m.height = 300, 40
	rows := ansi.Strip(strings.Join(m.issueLines(20, 300), "\n"))
	if !strings.Contains(rows, " · cycle") || !strings.Contains(rows, "waiting on cycle") {
		t.Fatalf("cycle warnings not visible on rows: %s", rows)
	}
	m.detailsCache = &detailRenderCache{}
	m.selectScopedIssue("c")
	details := strings.Join(m.detailContent(300), "\n")
	if !strings.Contains(details, "waiting on cycle") || !strings.Contains(details, "missing (missing)") {
		t.Fatalf("downstream/missing context absent: %s", details)
	}
	m.width, m.height = 80, 8
	_, panel := m.panelLayout()
	for _, line := range m.detailContent(panel.contentWidth()) {
		if ansi.StringWidth(line) > panel.contentWidth() {
			t.Fatalf("dependency context overflowed Details: %q", line)
		}
	}
	m = navigate(m, "d")
	if m.detailsScroll == 0 {
		t.Fatal("wrapped dependency context cannot be scrolled")
	}
	m.selectScopedIssue("a")
	if text := strings.Join(m.detailContent(300), "\n"); !strings.Contains(text, "epic: epic") || !strings.Contains(text, " · cycle") {
		t.Fatalf("cycle context absent: %s", text)
	}
	issues[3].IssueType = "task" // selected issue itself is unchanged
	m.reconcileIssues(issues)
	if text := strings.Join(m.detailContent(300), "\n"); !strings.Contains(text, "epic: none") {
		t.Fatalf("stale membership cache: %s", text)
	}
	issues[1].Dependencies = nil // selected issue's edge is unchanged
	m.reconcileIssues(issues)
	if text := strings.Join(m.detailContent(300), "\n"); strings.Contains(text, " · cycle") {
		t.Fatalf("stale cycle cache: %s", text)
	}
}

func TestDependencyViewSearchRevealAndRetainedViews(t *testing.T) {
	m := navigate(navigationModel(dependencyViewFixture()), "o")
	m.width, m.height = 300, 40
	m = navigate(m, "/")
	m = navigate(m, "match")
	m = navigate(m, "enter")
	if m.selectedID() != "z-task" {
		t.Fatalf("search used preorder: %s", m.selectedID())
	}
	m = navigate(m, "]")
	if m.selectedID() != "a-task" {
		t.Fatal("next match did not follow flat order")
	}
	m = navigate(m, "[")
	m = navigate(m, "/")
	m = navigate(m, "dependent")
	m = navigate(m, "esc")
	if m.selectedID() != "z-task" {
		t.Fatal("search cancellation lost original flat selection")
	}
	m = navigate(m, "j")
	if m.selectedID() != "a-task" {
		t.Fatal("navigation did not follow flat order")
	}
	m = navigate(m, "w")
	m = navigate(m, "o") // Focused hierarchy, List dependency
	m = tabView(m)
	if !slices.Equal(dependencyVisibleIDs(m), []string{"a", "z", "z-task", "a-task"}) {
		t.Fatal("List ordering not retained")
	}
	m = tabView(m)
	if strings.Contains(ansi.Strip(m.View()), "Dependency") {
		t.Fatal("Focused ordering not retained")
	}
	m = tabView(m)
	m = navigate(m, "P")
	if !slices.Equal(dependencyVisibleIDs(m), []string{"a", "a-task"}) {
		t.Fatal("reveal lost scope")
	}
	if !strings.Contains(ansi.Strip(m.View()), "Dependency") {
		t.Fatal("reveal lost ordering mode")
	}
	// Parent navigation must not interpret a flat index as a preorder index.
	m.selectScopedIssue("a-task")
	m = navigate(m, "p")
	if m.selectedID() != "a" {
		t.Fatal("parent navigation selected the wrong flat row")
	}
	// Reveal must still order dependencies even within a single parent tree.
	n := navigationModel([]beads.Issue{
		{ID: "a", Dependencies: []beads.Edge{{IssueID: "a", DependsOnID: "b", Type: "blocks"}}},
		{ID: "b", Parent: "a"},
	})
	n = navigate(n, "o")
	n = navigate(n, "P")
	if !slices.Equal(dependencyVisibleIDs(n), []string{"b", "a"}) || n.selectedID() != "a" {
		t.Fatal("tree reveal reintroduced preorder")
	}
}

func TestDependencyViewShortcutRespectsInputOwners(t *testing.T) {
	for _, key := range []string{"/", "m", "n", "l", "D", "?", "f", "c"} {
		t.Run(key, func(t *testing.T) {
			m := navigationModel(dependencyViewFixture())
			switch key {
			case "D":
				m = deletionModel(&deleteLoader{issues: dependencyViewFixture()})
			case "c":
				m = readyStatusModel(&statusLoader{issues: dependencyViewFixture()})
			}
			m.width, m.height = 300, 40
			m = navigate(m, key)
			acquired := false
			switch key {
			case "/":
				acquired = m.searching
			case "m":
				acquired = m.metadataOpen
			case "n":
				acquired = m.creationOpen
			case "l":
				acquired = m.labelsOpen
			case "D":
				acquired = m.deleteOpen
			case "?":
				acquired = m.paletteOpen
			case "f":
				acquired = m.filterArmed
			case "c":
				acquired = m.statusArmed
			}
			if !acquired {
				t.Fatalf("%q did not acquire its input owner", key)
			}
			m = navigate(m, "o")
			if strings.Contains(ansi.Strip(m.renderPanels()), "Dependency") {
				t.Fatalf("%q input toggled browsing order", key)
			}
		})
	}
}
