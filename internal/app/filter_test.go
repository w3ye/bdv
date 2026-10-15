package app

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"bdv/internal/beads"
)

func filterIDs(rows []treeRow) []string {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.Issue.ID)
	}
	return ids
}

func assertFilterIDs(t *testing.T, rows []treeRow, want ...string) {
	t.Helper()
	got := filterIDs(rows)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("visible IDs = %v; want %v", got, want)
	}
}

func filteredModel(issues []beads.Issue) model {
	m := newModel(context.Background(), loaderFunc(nil))
	updated, _ := m.Update(loadedMsg{issues: issues})
	return updated.(model)
}

func TestFilterDefaultProjectionAndRawStatusModes(t *testing.T) {
	issues := []beads.Issue{
		{ID: "epic", IssueType: "epic", Status: "open"},
		{ID: "hidden", Parent: "epic", IssueType: "feature", Status: "blocked"},
		{ID: "deep", Parent: "hidden", IssueType: "task", Status: "open"},
		{ID: "deep-child", Parent: "deep", IssueType: "task", Status: "open"},
		{ID: "other", Parent: "epic", IssueType: "task", Status: "open"},
		{ID: "bug", IssueType: "bug", Status: "open"},
		{ID: "blocked-epic", IssueType: "epic", Status: "blocked"},
		{ID: "blocked-open", Parent: "blocked-epic", IssueType: "task", Status: "open"},
		{ID: "closed-feature", IssueType: "feature", Status: "closed"},
		{ID: "doing", IssueType: "chore", Status: "in_progress"},
		{ID: "deferred", IssueType: "task", Status: "deferred"},
	}
	m := filteredModel(issues)
	// The default keeps complete trees whose root is open: mixed-type roots,
	// every descendant status, and open standalone issues; the blocked root's
	// tree is absent even though it contains an open descendant.
	assertFilterIDs(t, m.scopeRows, "bug", "epic", "hidden", "deep", "deep-child", "other")
	assertTreeShape(t, m.scopeRows, []treeShape{
		{"bug", 0, nil, false},
		{"epic", 0, nil, true},
		{"hidden", 1, []bool{false}, false},
		{"deep", 2, []bool{false, true}, true},
		{"deep-child", 3, []bool{false, true, false}, true},
		{"other", 1, []bool{false}, true},
	})
	if m.scopeRows[3].Issue.Parent != "hidden" || len(m.fullRows) != len(issues) || !strings.Contains(m.View(), "open trees (6)") {
		t.Fatal("projection changed the original parent/source or lost the filter indicator")
	}
	for _, tc := range []struct {
		filter issueFilter
		ids    []string
	}{
		{filterOpen, []string{"blocked-open", "bug", "epic", "deep", "deep-child", "other"}},
		{filterBlocked, []string{"blocked-epic", "hidden"}},
		{filterClosed, []string{"closed-feature"}},
		{filterInProgress, []string{"doing"}},
		{filterAll, []string{"blocked-epic", "blocked-open", "bug", "closed-feature", "deferred", "doing", "epic", "hidden", "deep", "deep-child", "other"}},
		{filterOpenTrees, []string{"bug", "epic", "hidden", "deep", "deep-child", "other"}},
	} {
		m.setFilter(tc.filter)
		assertFilterIDs(t, m.scopeRows, tc.ids...)
		if !strings.Contains(m.View(), tc.filter.name()) {
			t.Fatalf("active filter %s missing from heading", tc.filter.name())
		}
	}
	m.setFilter(filterOpen)
	if m.scopeRows[3].Issue.Parent != "hidden" || !strings.Contains(m.View(), "open (6)") {
		t.Fatal("all-open projection lost raw parent or filter indicator")
	}
}

func TestFilterReloadFocusCollapseAndSearch(t *testing.T) {
	m := filteredModel([]beads.Issue{
		{ID: "a", IssueType: "epic", Status: "open"},
		{ID: "b", Parent: "a", IssueType: "task", Status: "open", Title: "needle"},
		{ID: "c", Parent: "b", IssueType: "task", Status: "open", Title: "needle"},
		{ID: "d", IssueType: "feature", Status: "closed", Title: "needle"},
	})
	assertFilterIDs(t, m.rows, "a", "b", "c")
	if m.searchMatchCount("needle") != 2 {
		t.Fatal("default scope search included the closed root's tree")
	}
	m = navigate(m, "j") // b
	m.toggleCollapse()   // collapse b in the full scope
	assertFilterIDs(t, m.rows, "a", "b")
	m = navigate(m, "w")
	if m.focusRootID != "b" || m.isCollapsed("b") {
		t.Fatal("focus inherited unrelated collapse scope")
	}
	assertFilterIDs(t, m.rows, "b", "c")
	m = navigate(m, "j") // c
	m.reconcileIssues([]beads.Issue{
		{ID: "a", IssueType: "epic", Status: "open"},
		{ID: "b", Parent: "a", IssueType: "task", Status: "closed", Title: "needle"},
		{ID: "c", Parent: "b", IssueType: "task", Status: "open", Title: "needle"},
		{ID: "d", IssueType: "feature", Status: "closed", Title: "needle"},
	})
	// A closed child stays while its top-level root remains open.
	assertFilterIDs(t, m.rows, "b", "c")
	if m.focusRootID != "b" || m.selectedID() != "c" || m.searchMatchCount("needle") != 2 {
		t.Fatal("reload lost focus, selection, or filtered search")
	}
	m = navigate(m, "k") // b
	m = navigate(m, "w") // exit focus without revealing c over b's full-scope collapse
	assertFilterIDs(t, m.rows, "a", "b")
	m.setFilter(filterClosed)
	assertFilterIDs(t, m.rows, "b", "d")
	if m.selectedID() != "b" || !m.collapsed[""]["b"] {
		t.Fatal("filter change did not reconcile selection or preserve dormant collapse state")
	}
	m.setFilter(filterOpenTrees)
	m.reconcileIssues([]beads.Issue{
		{ID: "a", IssueType: "epic", Status: "open"},
		{ID: "b", Parent: "a", IssueType: "task", Status: "closed"},
		{ID: "c", Parent: "d", IssueType: "task", Status: "open", Title: "needle"},
		{ID: "d", IssueType: "feature", Status: "closed"},
	})
	// Open c left the scope with its non-open root d; selection stays on b.
	assertFilterIDs(t, m.rows, "a", "b")
	if m.selectedID() != "b" || m.scopeRows[1].Issue.Parent != "a" {
		t.Fatal("external reparent lost matching selection or real parent")
	}
	m.setFilter(filterInProgress)
	if len(m.rows) != 0 || m.selectedIssue() != nil || !strings.Contains(m.View(), "No in_progress in this scope") {
		t.Fatal("empty filter leaves stale selection or unhelpful empty state")
	}
}

func TestFilterParentJumpExplicitlyRevealsHiddenParent(t *testing.T) {
	m := filteredModel([]beads.Issue{
		{ID: "a", IssueType: "epic", Status: "closed"},
		{ID: "b", Parent: "a", IssueType: "task", Status: "open"},
		{ID: "c", Parent: "b", IssueType: "task", Status: "open"},
	})
	// The closed root excludes the whole tree from the default projection, so
	// the individual-status open view is what leaves the parent reachable.
	assertFilterIDs(t, m.rows)
	m.setFilter(filterOpen)
	m = navigate(m, "@")
	if m.selectedID() != "a" || m.filter != filterAll || !strings.Contains(m.feedback, "Showing all issues") {
		t.Fatal("@ did not explicitly reveal the filtered-out real parent")
	}
	m.setFilter(filterOpen)
	m = navigate(m, "w")
	m = navigate(m, "@")
	if m.focusRootID != "" || m.selectedID() != "a" || m.filter != filterAll || !strings.Contains(m.feedback, "Showing all issues") {
		t.Fatal("focused @ did not reveal the parent outside both focus and filter")
	}
}

func TestFilterOpenTreesFocusEligibilityAndRootStatus(t *testing.T) {
	issues := []beads.Issue{
		{ID: "root", IssueType: "epic", Status: "open"},
		{ID: "mid", Parent: "root", IssueType: "feature", Status: "closed", Title: "needle"},
		{ID: "leaf", Parent: "mid", IssueType: "task", Status: "in_progress"},
		{ID: "shut", IssueType: "epic", Status: "closed"},
		{ID: "shut-open", Parent: "shut", IssueType: "task", Status: "open"},
	}
	m := filteredModel(issues)
	// Only the open root's tree is eligible, at every depth and status.
	assertFilterIDs(t, m.rows, "root", "mid", "leaf")
	m = navigate(m, "j") // mid, a closed child of the open root
	m = navigate(m, "w") // focus it: eligibility still comes from the global root
	if m.focusRootID != "mid" {
		t.Fatalf("focus failed: %q", m.focusRootID)
	}
	assertFilterIDs(t, m.rows, "mid", "leaf")
	if m.searchMatchCount("needle") != 1 {
		t.Fatal("focused search escaped the eligible focused subtree")
	}
	m = navigate(m, "j") // leaf
	m.collapsed = map[string]map[string]bool{"mid": {"mid": true}}
	m.reconcileIssues(issues) // a refresh reveals the selected issue's ancestors
	assertFilterIDs(t, m.rows, "mid", "leaf")
	if m.selectedID() != "leaf" || m.isCollapsed("mid") {
		t.Fatal("refresh did not reveal the retained selection inside focus")
	}
	m = navigate(m, "@") // mid, inside the focused subtree
	if m.focusRootID != "mid" || m.selectedID() != "mid" {
		t.Fatal("@ left focus for an admitted in-scope parent")
	}
	m = navigate(m, "@") // root is admitted by the filter but outside focus
	if m.focusRootID != "" || m.selectedID() != "root" || m.filter != filterOpenTrees || strings.Contains(m.feedback, "Showing all issues") {
		t.Fatal("@ mishandled an admitted parent outside focus")
	}
	// Closing the global root removes the whole tree; reopening restores it.
	m.reconcileIssues([]beads.Issue{
		{ID: "root", IssueType: "epic", Status: "closed"},
		{ID: "mid", Parent: "root", IssueType: "feature", Status: "closed", Title: "needle"},
		{ID: "leaf", Parent: "mid", IssueType: "task", Status: "in_progress"},
		{ID: "shut", IssueType: "epic", Status: "closed"},
		{ID: "shut-open", Parent: "shut", IssueType: "task", Status: "open"},
	})
	assertFilterIDs(t, m.rows)
	if m.selectedIssue() != nil {
		t.Fatal("closing the root left a stale selection")
	}
	m.reconcileIssues(issues)
	assertFilterIDs(t, m.rows, "root", "mid", "leaf")
	// Focusing an open descendant cannot rescue a non-open global root.
	m.setFilter(filterAll)
	if !m.selectScopedIssue("shut-open") {
		t.Fatal("could not select the open descendant under all")
	}
	m = navigate(m, "w")
	if m.focusRootID != "shut-open" {
		t.Fatalf("focus failed: %q", m.focusRootID)
	}
	m.setFilter(filterOpenTrees)
	assertFilterIDs(t, m.rows)
	if len(m.fullRows) != len(issues) || !strings.Contains(m.View(), "No open trees in this scope") {
		t.Fatal("ineligible focus lost source issues or the scoped empty state")
	}
}

type filterSmokeProgram struct {
	model
	child    string
	selected bool
	ready    chan model
	keys     chan model
}

func (p filterSmokeProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := p.model.Update(msg)
	p.model = next.(model)
	if !p.selected && p.err == nil && p.selectScopedIssue(p.child) {
		// The child joins the visible scope only after showing all issues.
		p.selected = true
	}
	if _, ok := msg.(loadedMsg); ok && p.err == nil {
		select {
		case p.ready <- p.model:
		default:
		}
	}
	if _, ok := msg.(tea.KeyMsg); ok {
		p.keys <- p.model
	}
	return p, cmd
}

func TestRealBDFilterProjectionProgram(t *testing.T) {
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
		t.Fatal("real filter smoke requires a disposable project under a temporary directory")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	client := beads.NewClient(dir)
	parent, err := client.Create(ctx, beads.CreateRequest{Title: "TUI filtered parent"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := client.Create(ctx, beads.CreateRequest{Title: "TUI visible child", Parent: parent})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.SetStatus(ctx, parent, "blocked"); err != nil {
		t.Fatal(err)
	}
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	ready, keys := make(chan model, 1), make(chan model, 2)
	program := tea.NewProgram(filterSmokeProgram{model: newModel(ctx, client), child: child, ready: ready, keys: keys},
		tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	finished := make(chan struct{})
	go func() { program.Run(); close(finished) }()
	defer program.Kill()
	wait := func(ch <-chan model) model {
		t.Helper()
		select {
		case m := <-ch:
			return m
		case <-ctx.Done():
			t.Fatal("TUI did not process filter or parent jump")
			return model{}
		}
	}
	m := wait(ready)
	// The blocked root's whole tree, including the open child, is excluded
	// from the default projection without losing the loaded source.
	if m.filter != filterOpenTrees || len(m.fullRows) != len(m.issues) || m.rowContains(parent) || m.rowContains(child) {
		t.Fatal("real bd list did not exclude the blocked root's whole tree")
	}
	for _, key := range []byte{'f', 'a', '@'} {
		if _, err := writer.Write([]byte{key}); err != nil {
			t.Fatal(err)
		}
		m = wait(keys)
	}
	if m.selectedID() != parent || m.filter != filterAll {
		t.Fatal("TUI @ failed to select the actual parent after showing all")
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
