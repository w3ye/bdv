package app

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
)

func tabView(m model) model {
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyTab})
	return next.(model)
}

func TestViewCycleRestoresIndependentContexts(t *testing.T) {
	long := strings.Repeat("paragraph\n\n", 80)
	m := filteredModel([]beads.Issue{
		{ID: "a", Status: "open", Description: long},
		{ID: "b", Parent: "a", Status: "closed", Description: long},
		{ID: "c", Status: "open", Description: long},
	})
	m.width, m.height = 160, 8
	m.selectScopedIssue("b")
	m.detailsScroll, m.searchQuery = 3, "list query"
	listScroll := m.scroll
	m = markCursor(m)
	m = navigate(m, "w")
	m.setFilter(filterAll)
	m.detailsScroll, m.searchQuery = 5, "focus query"
	m = navigate(m, "W")
	generation, tick := m.watchGeneration, m.watchTickID
	for range 3 {
		m = tabView(m)
		if m.focusActive() || m.filter != filterOpenTrees || m.selectedID() != "b" || m.detailsScroll != 3 || m.scroll != listScroll || m.searchQuery != "list query" {
			t.Fatalf("List context not restored: filter=%v id=%s details=%d search=%q", m.filter, m.selectedID(), m.detailsScroll, m.searchQuery)
		}
		m = tabView(m)
		if !m.focusActive() || m.filter != filterAll || m.selectedID() != "b" || m.detailsScroll != 5 || m.searchQuery != "focus query" {
			t.Fatal("Focused context not restored")
		}
		if !m.watchEnabled || m.watchGeneration != generation || m.watchTickID != tick {
			t.Fatal("view cycling changed the session watcher")
		}
	}
}

func TestViewCycleRetainsRevealCollapseAndSnapshot(t *testing.T) {
	m := navigationModel([]beads.Issue{{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "x"}})
	m = navigate(m, "P")
	m = navigate(m, "z")
	m = markCursor(m)
	m = navigate(m, "w")
	m = navigate(m, "j")
	m = navigate(m, "P")
	if m.isCollapsed("a") {
		t.Fatal("reveal did not expand")
	}
	m = tabView(m)
	if m.treeRootID != "a" || !m.isCollapsed("a") {
		t.Fatal("List reveal/collapse leaked")
	}
	m = markCursor(m) // clear global marks, but retain the other workspace
	m = tabView(m)
	if m.treeRootID != "a" || m.isCollapsed("a") {
		t.Fatal("Focused reveal was not retained")
	}
	m = tabView(m)
	m.reconcileIssues([]beads.Issue{{ID: "b"}, {ID: "x"}})
	m = navigate(m, "j") // dismiss active-view feedback before resuming the other view
	m = tabView(m)
	if m.treeRootID != "" || m.selectedIssue() == nil {
		t.Fatal("deleted reveal root left stale scope")
	}
	if !strings.Contains(m.feedback, "Tree root a") {
		t.Fatal("inactive reveal deletion lost explanation")
	}
}

func TestViewCycleNoFocusAndInputOwnership(t *testing.T) {
	m := navigationModel([]beads.Issue{{ID: "a"}, {ID: "b"}})
	m = tabView(m)
	if !strings.Contains(m.feedback, "No retained focus") {
		t.Fatal("missing first-Tab guidance")
	}
	m = navigate(m, "w")
	for _, owner := range []string{"search", "metadata", "creation", "labels", "delete", "palette", "editor", "filter"} {
		t.Run(owner, func(t *testing.T) {
			n := m
			switch owner {
			case "search":
				n.searching = true
			case "metadata":
				n.metadataOpen = true
			case "creation":
				n.creationOpen = true
				n.creation = newCreationForm()
			case "labels":
				n.labelsOpen = true
			case "delete":
				n.deleteOpen = true
			case "palette":
				n.paletteOpen = true
			case "editor":
				n.editing = true
			case "filter":
				n = navigate(n, "f")
			}
			n = tabView(n)
			if !n.focusActive() || n.selectedID() != "a" {
				t.Fatal("Tab escaped input owner")
			}
		})
	}
}

func TestViewCycleReconcilesInactiveMembership(t *testing.T) {
	m := navigationModel([]beads.Issue{{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "x"}})
	m = navigate(markCursor(m), "w")
	m = navigate(m, "j")
	m = tabView(m)
	m.reconcileIssues([]beads.Issue{{ID: "b", Parent: "x"}, {ID: "new", Parent: "b"}, {ID: "x"}})
	m = tabView(m)
	assertFilterIDs(t, m.rows, "b")
	if m.selectedID() != "b" {
		t.Fatal("surviving selected ID lost")
	}
	m = tabView(m)
	m.reconcileIssues([]beads.Issue{{ID: "x"}})
	m = tabView(m)
	if m.focusActive() || m.selectedID() != "x" || !strings.Contains(m.feedback, "No retained focus") {
		t.Fatal("deleted focus resumed")
	}
}

func TestCreationOutsideViewReportsSavedIDWithoutChangingScope(t *testing.T) {
	for _, scope := range []string{"filter", "focus", "reveal"} {
		t.Run(scope, func(t *testing.T) {
			issues := []beads.Issue{{ID: "a", Status: "open"}, {ID: "new", Status: "closed"}}
			m := filteredModel(issues[:1])
			if scope == "focus" {
				m = navigate(m, "w")
			}
			if scope == "reveal" {
				m = navigate(m, "P")
			}
			root, tree, filter := m.focusRootID, m.treeRootID, m.filter
			m.creationOpen, m.creationCreatedID, m.creationReloadID = true, "new", "new"
			m.startLoad()
			next, _ := m.Update(loadedMsg{issues: issues, generation: m.watchGeneration})
			m = next.(model)
			if m.creationOpen || m.selectedID() != "a" || m.focusRootID != root || m.treeRootID != tree || m.filter != filter || !strings.Contains(m.feedback, "new") || !strings.Contains(m.feedback, "outside the current view") {
				t.Fatalf("creation changed scope or hid saved-ID explanation: %s", m.feedback)
			}
		})
	}
}

func TestViewCycleParentEscapeUsesRestoredListFilter(t *testing.T) {
	m := filteredModel([]beads.Issue{{ID: "a", Status: "closed"}, {ID: "b", Parent: "a", Status: "open"}, {ID: "x", Status: "open"}})
	m = navigate(m, "w") // save startup List, focus x
	m = navigate(m, "P")
	m.setFilter(filterAll)
	m.selectScopedIssue("b")
	m = navigate(m, "w") // focus b inside this workspace, without replacing List
	m = navigate(m, "@")
	if m.focusActive() || m.selectedID() != "a" || m.filter != filterAll || !strings.Contains(m.feedback, "Showing all") {
		t.Fatal("parent escape did not reveal parent excluded by saved List filter")
	}
}

func TestViewCycleRefreshAndEmptyFocus(t *testing.T) {
	issues := []beads.Issue{{ID: "a", Status: "open"}, {ID: "b", Parent: "a", Status: "open"}, {ID: "x", Status: "closed"}}
	m := filteredModel(issues)
	m = navigate(markCursor(m), "w")
	m.setFilter(filterClosed)
	assertFilterIDs(t, m.rows)
	m = tabView(m)
	m = tabView(m)
	if !m.focusActive() || len(m.rows) != 0 {
		t.Fatal("empty filtered focus was discarded")
	}
	m = navigate(m, "r")
	m = tabView(m)
	next, _ := m.Update(loadedMsg{err: errors.New("offline"), generation: m.watchGeneration})
	m = next.(model)
	m = tabView(m)
	if !m.focusActive() || m.filter != filterClosed {
		t.Fatal("failed reload changed saved view")
	}
	m = navigate(m, "r")
	m = tabView(m)
	issues[1].Status = "closed"
	next, _ = m.Update(loadedMsg{issues: issues, generation: m.watchGeneration})
	m = tabView(next.(model))
	assertFilterIDs(t, m.rows, "a", "b")
	m = navigate(navigate(m, "/"), "a")
	m.reconcileIssues([]beads.Issue{{ID: "x", Status: "open"}})
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.focusActive() || m.filter != filterOpenTrees || m.selectedID() != "x" || !strings.Contains(m.feedback, "Focused issues are no longer") || !strings.Contains(m.feedback, "showing open trees") {
		t.Fatal("active deletion did not restore List safely through search")
	}
}

func TestTerminalTabRestoresList(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	m := navigationModel([]beads.Issue{{ID: "a"}, {ID: "b"}})
	m = navigate(m, "w")
	p := tea.NewProgram(spaceInputProgram{m}, tea.WithContext(ctx), tea.WithInput(strings.NewReader("\t")), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	final, err := p.Run()
	if err != nil {
		t.Fatal(err)
	}
	m = final.(spaceInputProgram).model
	if m.focusActive() || len(m.rows) != 2 || !strings.Contains(m.View(), "List") {
		t.Fatal("terminal Tab did not restore List")
	}
}

func TestViewCycleInactiveRevealFollowsNormalizedRoot(t *testing.T) {
	issues := []beads.Issue{{ID: "a", Status: "open"}, {ID: "b", Parent: "a", Status: "closed"}, {ID: "x", Status: "closed"}}
	m := filteredModel(issues)
	m = navigate(navigate(m, "w"), "P")
	m = tabView(m)
	issues[0].Parent = "x"
	m.reconcileIssues(issues)
	assertFilterIDs(t, m.rows) // saved List still applies global open-root eligibility
	m = tabView(m)
	assertFilterIDs(t, m.rows, "x", "a", "b")
	if m.treeRootID != "x" || m.selectedID() != "a" {
		t.Fatal("inactive reveal failed to reanchor while retaining selection")
	}
	m = tabView(m)
	m.reconcileIssues(issues[:2])
	m = tabView(m)
	if m.treeRootID != "" || !strings.Contains(m.feedback, "Tree root x") {
		t.Fatal("reanchored root deletion did not retire reveal")
	}
}
