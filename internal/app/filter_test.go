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
		{ID: "blocked-epic", IssueType: "epic", Status: "blocked"},
		{ID: "closed-feature", IssueType: "feature", Status: "closed"},
		{ID: "doing", IssueType: "chore", Status: "in_progress"},
		{ID: "deferred", IssueType: "task", Status: "deferred"},
	}
	m := filteredModel(issues)
	assertFilterIDs(t, m.scopeRows, "deep", "deep-child", "other")
	assertTreeShape(t, m.scopeRows, []treeShape{
		{"deep", 0, nil, false}, {"deep-child", 1, []bool{true}, true}, {"other", 0, nil, true},
	})
	if m.scopeRows[0].Issue.Parent != "hidden" || len(m.fullRows) != len(issues) || !strings.Contains(m.View(), "open tasks (3)") {
		t.Fatal("projection changed the original parent/source or lost the filter indicator")
	}
	for _, tc := range []struct {
		filter issueFilter
		ids    []string
	}{
		{filterOpen, []string{"epic", "deep", "deep-child", "other"}},
		{filterBlocked, []string{"blocked-epic", "hidden"}},
		{filterClosed, []string{"closed-feature"}},
		{filterInProgress, []string{"doing"}},
		{filterAll, []string{"blocked-epic", "closed-feature", "deferred", "doing", "epic", "hidden", "deep", "deep-child", "other"}},
		{filterOpenTasks, []string{"deep", "deep-child", "other"}},
	} {
		m.setFilter(tc.filter)
		assertFilterIDs(t, m.scopeRows, tc.ids...)
		if !strings.Contains(m.View(), tc.filter.name()) {
			t.Fatalf("active filter %s missing from heading", tc.filter.name())
		}
	}
	m.setFilter(filterOpen)
	if m.scopeRows[1].Issue.Parent != "hidden" || !strings.Contains(m.View(), "open (4)") {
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
	assertFilterIDs(t, m.rows, "b", "c")
	m.toggleCollapse()
	assertFilterIDs(t, m.rows, "b")
	m = navigate(m, "w")
	if m.focusRootID != "b" || m.isCollapsed("b") {
		t.Fatal("focus inherited unrelated collapse scope")
	}
	m = navigate(m, "j")
	m.reconcileIssues([]beads.Issue{
		{ID: "a", IssueType: "epic", Status: "open"},
		{ID: "b", Parent: "a", IssueType: "task", Status: "closed", Title: "needle"},
		{ID: "c", Parent: "b", IssueType: "task", Status: "open", Title: "needle"},
		{ID: "d", IssueType: "feature", Status: "closed", Title: "needle"},
	})
	assertFilterIDs(t, m.rows, "c")
	if m.focusRootID != "b" || m.selectedID() != "c" || m.searchMatchCount("needle") != 1 {
		t.Fatal("reload lost focus, selection, or filtered search")
	}
	m = navigate(m, "w")
	assertFilterIDs(t, m.rows, "c")
	m.setFilter(filterClosed)
	assertFilterIDs(t, m.rows, "b", "d")
	if m.selectedID() != "b" || !m.collapsed[""]["b"] {
		t.Fatal("filter change did not reconcile selection or preserve dormant collapse state")
	}
	m.setFilter(filterOpenTasks)
	m.reconcileIssues([]beads.Issue{
		{ID: "a", IssueType: "epic", Status: "open"},
		{ID: "b", Parent: "a", IssueType: "task", Status: "closed"},
		{ID: "c", Parent: "d", IssueType: "task", Status: "open", Title: "needle"},
		{ID: "d", IssueType: "feature", Status: "closed"},
	})
	assertFilterIDs(t, m.rows, "c")
	if m.selectedID() != "c" || m.scopeRows[0].Issue.Parent != "d" {
		t.Fatal("external reparent lost matching selection or real parent")
	}
	m.setFilter(filterInProgress)
	if len(m.rows) != 0 || m.selectedIssue() != nil || !strings.Contains(m.View(), "No in_progress in this scope") {
		t.Fatal("empty filter leaves stale selection or unhelpful empty state")
	}
}

func TestFilterParentJumpExplicitlyRevealsHiddenParent(t *testing.T) {
	m := filteredModel([]beads.Issue{
		{ID: "a", IssueType: "epic", Status: "open"},
		{ID: "b", Parent: "a", IssueType: "task", Status: "open"},
		{ID: "c", Parent: "b", IssueType: "task", Status: "open"},
	})
	m = navigate(m, "@")
	if m.selectedID() != "a" || m.filter != filterAll || !strings.Contains(m.feedback, "Showing all issues") {
		t.Fatal("@ did not explicitly reveal the filtered-out real parent")
	}
	m.setFilter(filterOpenTasks)
	m = navigate(m, "w")
	m = navigate(m, "@")
	if m.focusRootID != "" || m.selectedID() != "a" || m.filter != filterAll || !strings.Contains(m.feedback, "Showing all issues") {
		t.Fatal("focused @ did not reveal the parent outside both focus and filter")
	}
}

type filterSmokeProgram struct {
	model
	child string
	ready chan model
	keys  chan model
}

func (p filterSmokeProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := p.model.Update(msg)
	p.model = next.(model)
	if _, ok := msg.(loadedMsg); ok && p.err == nil {
		p.selectScopedIssue(p.child)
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
	if m.selectedID() != child || m.filter != filterOpenTasks || len(m.fullRows) != len(m.issues) || m.rowContains(parent) || !m.rowContains(child) {
		t.Fatal("real bd list was not projected to open tasks without losing its source")
	}
	if _, err := writer.Write([]byte{'@'}); err != nil {
		t.Fatal(err)
	}
	m = wait(keys)
	if m.selectedID() != parent || m.filter != filterAll || !strings.Contains(m.feedback, "Showing all issues") {
		t.Fatal("TUI @ failed to reveal the actual hidden bd parent")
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
