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
		{filterOpen, []string{"blocked-epic", "blocked-open", "bug", "epic", "hidden", "deep", "deep-child", "other"}},
		{filterBlocked, []string{"blocked-epic", "blocked-open", "epic", "hidden", "deep", "deep-child", "other"}},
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
	if m.scopeRows[5].Issue.Parent != "hidden" || !strings.Contains(m.View(), "open (8)") {
		t.Fatal("all-open projection lost raw parent or filter indicator")
	}
}

func TestStatusTreeMembershipRefreshAndFocus(t *testing.T) {
	for _, status := range []string{"open", "blocked", "closed", "in_progress"} {
		t.Run(status, func(t *testing.T) {
			issues := []beads.Issue{
				{ID: "root", Status: "deferred"},
				{ID: "branch", Parent: "root", Status: "deferred"},
				{ID: "match", Parent: "branch", Status: status},
				{ID: "sibling", Parent: "root", Status: "deferred"},
				{ID: "unrelated", Status: "deferred"},
			}
			m := filteredModel(issues)
			filters := map[string]issueFilter{"open": filterOpen, "blocked": filterBlocked, "closed": filterClosed, "in_progress": filterInProgress}
			m.setFilter(filters[status])
			assertFilterIDs(t, m.rows, "root", "branch", "match", "sibling")
			m.selectScopedIssue("sibling")
			m = navigate(m, "w")
			assertFilterIDs(t, m.rows, "sibling") // match can be outside explicit focus
			issues[2].Status = "deferred"
			m.reconcileIssues(issues)
			assertFilterIDs(t, m.rows) // removing the last match excludes the whole tree
			issues[2].Status = status
			m.reconcileIssues(issues)
			assertFilterIDs(t, m.rows, "sibling")
			m = navigate(m, "w")
			assertFilterIDs(t, m.rows, "root", "branch", "match", "sibling")
		})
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
	assertFilterIDs(t, m.rows, "a", "b", "d")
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

func TestFilterParentJumpRetainsStatusTreeContext(t *testing.T) {
	m := filteredModel([]beads.Issue{
		{ID: "a", IssueType: "epic", Status: "closed"},
		{ID: "b", Parent: "a", IssueType: "task", Status: "open"},
		{ID: "c", Parent: "b", IssueType: "task", Status: "open"},
	})
	// The default excludes this tree, but an open descendant qualifies the
	// entire tree for the explicit status filter.
	assertFilterIDs(t, m.rows)
	m.setFilter(filterOpen)
	m.selectScopedIssue("b")
	m = navigate(m, "p")
	if m.selectedID() != "a" || m.filter != filterOpen {
		t.Fatal("p did not select the retained parent within the status filter")
	}
	m.selectScopedIssue("b")
	m = navigate(m, "@")
	if m.selectedID() != "a" || m.filter != filterOpen {
		t.Fatal("@ changed the filter for an admitted parent")
	}
	m.selectScopedIssue("b")
	m = navigate(m, "w")
	m = navigate(m, "@")
	if m.focusRootID != "" || m.selectedID() != "a" || m.filter != filterOpen {
		t.Fatal("focused @ did not leave focus while retaining the status filter")
	}
}

func TestFilterShowParentScopeAndFeedback(t *testing.T) {
	feedback := make(map[string]string)
	for _, tc := range []struct {
		name, selected, focus, want string
		issues                      []beads.Issue
	}{
		{"none selected", "", "", "selected", nil},
		{"no parent", "root", "", "no parent", []beads.Issue{{ID: "root", Status: "open"}}},
		{"missing", "child", "", "missing", []beads.Issue{{ID: "child", Parent: "missing", Status: "open"}}},
		{"outside focus", "child", "child", "focus", []beads.Issue{{ID: "root", Status: "open"}, {ID: "child", Parent: "root", Status: "open"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := filteredModel(tc.issues)
			m.setFilter(filterOpen)
			if tc.selected != "" && !m.selectScopedIssue(tc.selected) {
				t.Fatal("fixture selection missing")
			}
			if tc.focus != "" {
				m = navigate(m, "w")
			}
			before := strings.Join(filterIDs(m.rows), ",")
			m = navigate(m, "p")
			if m.selectedID() != tc.selected || m.focusRootID != tc.focus || m.filter != filterOpen || strings.Join(filterIDs(m.rows), ",") != before {
				t.Fatal("p changed selection or scope on failure")
			}
			if !strings.Contains(strings.ToLower(m.feedback), tc.want) {
				t.Fatalf("inaccurate feedback: %q", m.feedback)
			}
			if prior, exists := feedback[m.feedback]; exists {
				t.Fatalf("%s and %s share feedback", prior, tc.name)
			}
			feedback[m.feedback] = tc.name
		})
	}
	for _, focus := range []bool{false, true} {
		m := filteredModel([]beads.Issue{{ID: "root", Status: "open"}, {ID: "parent", Parent: "root", Status: "closed"}, {ID: "child", Parent: "parent", Status: "open"}})
		if focus {
			m = navigate(m, "w")
		}
		m = navigate(navigate(m, "j"), "j")
		m.detailsScroll = 3
		// A retained selection can coexist with dormant collapsed ancestors.
		m.collapsed = map[string]map[string]bool{m.focusRootID: {"root": true}}
		m = navigate(m, "p")
		if m.selectedID() != "parent" || m.filter != filterOpenTrees || m.isCollapsed("root") || m.detailsScroll != 0 || (focus && m.focusRootID != "root") {
			t.Fatal("p did not reveal the real parent while retaining its scope")
		}
		assertFilterIDs(t, m.rows, "root", "parent", "child")
	}
}

func TestFilterRevealTreeSearchCollapseAndFocus(t *testing.T) {
	m := filteredModel([]beads.Issue{
		{ID: "root", Status: "closed", IssueType: "epic"},
		{ID: "mid", Parent: "root", Status: "blocked", IssueType: "feature"},
		{ID: "leaf", Parent: "mid", Status: "open", Title: "needle"},
		{ID: "deferred", Parent: "root", Status: "deferred", IssueType: "gate"},
		{ID: "doing", Parent: "root", Status: "in_progress", IssueType: "chore"},
		{ID: "outside", Status: "open", Title: "needle outside"},
		{ID: "outside-child", Parent: "outside", Status: "open"},
	})
	m.setFilter(filterOpen)
	if !m.selectScopedIssue("leaf") {
		t.Fatal("missing leaf")
	}
	m = navigate(m, "w")
	m.collapsed = map[string]map[string]bool{"": {"root": true, "mid": true, "outside": true}}
	m.detailsScroll = 3
	m = navigate(m, "P")
	assertFilterIDs(t, m.rows, "root", "deferred", "doing", "mid", "leaf")
	if m.selectedID() != "root" || m.focusRootID != "" || m.filter != filterOpen || m.detailsScroll != 0 || !strings.Contains(m.View(), "tree root") || !m.collapsed[""]["outside"] {
		t.Fatal("P did not enter the full tree, clear focus, reset Details, or preserve unrelated collapse")
	}
	m = navigate(m, "z")
	assertFilterIDs(t, m.rows, "root")
	m = navigate(m, "/")
	for _, key := range "needle" {
		m = navigate(m, string(key))
	}
	if m.selectedID() != "leaf" || m.searchMatchCount("needle") != 1 {
		t.Fatal("search escaped reveal or failed to expand match")
	}
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = navigate(m, "p")
	if m.selectedID() != "mid" || m.filter != filterOpen {
		t.Fatal("p rejected a revealed blocked parent")
	}
	m = navigate(m, "P")
	if m.selectedID() != "root" {
		t.Fatal("repeated P did not reselect root")
	}
	m = navigate(m, "j") // deferred leaf
	m = navigate(m, "w")
	if m.focusRootID != "deferred" || strings.Contains(m.View(), "tree root") {
		t.Fatal("focus did not replace reveal")
	}
	assertFilterIDs(t, m.rows, "deferred") // its global tree still contains an open match
	m = navigate(m, "w")
	if !m.collapsed[""]["outside"] {
		t.Fatal("reveal lost unrelated collapse")
	}

	empty := filteredModel(nil)
	empty = navigate(empty, "P")
	if !strings.Contains(strings.ToLower(empty.feedback), "selected") {
		t.Fatal("P needs no-selection feedback")
	}
}

func TestFilterRevealTreeRefreshLifecycle(t *testing.T) {
	issues := []beads.Issue{{ID: "root", Status: "open"}, {ID: "child", Parent: "root", Status: "open"}, {ID: "other", Status: "closed"}}
	m := filteredModel(issues)
	m = navigate(navigate(m, "j"), "P")
	for _, status := range []string{"closed", "open"} {
		issues[0].Status = status
		m = navigate(m, "r")
		next, _ := m.Update(loadedMsg{issues: append([]beads.Issue(nil), issues...), generation: m.watchGeneration})
		m = next.(model)
		assertFilterIDs(t, m.rows, "root", "child")
		if m.selectedID() != "root" || !strings.Contains(m.View(), "tree root") {
			t.Fatal("manual refresh lost reveal after root status change")
		}
	}
	// Watch refresh recomputes the highest tree after the anchor is reparented.
	issues[0].Parent = "other"
	m.startLoad()
	next, _ := m.Update(loadedMsg{issues: issues, generation: m.watchGeneration})
	m = next.(model)
	assertFilterIDs(t, m.rows, "other", "root", "child")
	if m.selectedID() != "root" {
		t.Fatal("reparent refresh lost surviving selection")
	}
	// Descendants joining/leaving the recomputed tree update scope and retain
	// a surviving selected ID rather than its former row index.
	issues = append(issues, beads.Issue{ID: "new", Parent: "root", Status: "deferred"}, beads.Issue{ID: "elsewhere", Status: "closed"})
	issues[1].Parent = "elsewhere"
	m.reconcileIssues(issues)
	assertFilterIDs(t, m.rows, "other", "root", "new")
	if m.selectedID() != "root" || m.treeRootID != "other" {
		t.Fatal("membership refresh lost re-anchored root or selection")
	}
	// Removing the current root exits reveal and falls back to the active filter.
	m.reconcileIssues([]beads.Issue{{ID: "root", Status: "open"}, {ID: "child", Parent: "root", Status: "closed"}})
	assertFilterIDs(t, m.rows, "root", "child")
	if strings.Contains(m.View(), "tree other") || m.selectedID() != "root" || m.feedback == "" {
		t.Fatal("deleted root did not exit with feedback and a valid selection")
	}
	m = navigate(m, "P")
	m.reconcileIssues([]beads.Issue{{ID: "child", Status: "open"}})
	if m.treeRootID != "" || m.selectedID() != "child" || !strings.Contains(m.feedback, "root") {
		t.Fatal("deleting the selected reveal root left a stale selection or missing feedback")
	}
}

func TestFilterRevealRootDeletionDuringSearch(t *testing.T) {
	for _, exit := range []tea.KeyType{tea.KeyEsc, tea.KeyEnter} {
		t.Run(tea.KeyMsg{Type: exit}.String(), func(t *testing.T) {
			child := beads.Issue{ID: "child", Parent: "root", Status: "open", Title: "needle"}
			m := filteredModel([]beads.Issue{{ID: "root", Status: "closed"}, child})
			m.width, m.height = 120, 24
			m.setFilter(filterOpen)
			m = navigate(navigate(m, "P"), "/")
			for _, key := range "needle" {
				m = navigate(m, string(key))
			}
			m.watchEnabled = true
			m.startLoad()
			next, _ := m.Update(loadedMsg{issues: []beads.Issue{child}, generation: m.watchGeneration})
			m = next.(model)
			if m.treeRootID != "" || m.selectedID() != "child" {
				t.Fatal("refresh did not exit reveal with surviving search selection")
			}
			assertExplanation := func() {
				t.Helper()
				if !strings.Contains(m.View(), "Tree root root is no longer in the issue list") {
					t.Fatalf("scope-exit explanation missing from view: %s", m.View())
				}
			}
			assertExplanation()
			if !strings.Contains(m.View(), "/needle") {
				t.Fatal("scope-exit explanation replaced search prompt")
			}
			m = navigate(m, "x") // no-match previews must also retain the explanation
			assertExplanation()
			m = searchKey(m, tea.KeyMsg{Type: tea.KeyBackspace})
			assertExplanation()
			m = searchKey(m, tea.KeyMsg{Type: exit})
			assertExplanation()
		})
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
		// Select the designated fixture once it first joins the visible scope.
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
	// bd normally refuses to close a parent with an open child. Force only
	// this disposable fixture into the mixed-status state the viewer supports.
	if output, err := exec.CommandContext(ctx, "bd", "-C", dir, "--sandbox", "update", parent, "--status", "closed", "--force", "--json").CombinedOutput(); err != nil {
		t.Fatalf("close smoke root: %v: %s", err, output)
	}
	openRoot, err := client.Create(ctx, beads.CreateRequest{Title: "TUI default open root"})
	if err != nil {
		t.Fatal(err)
	}
	openParent, err := client.Create(ctx, beads.CreateRequest{Title: "TUI default nested parent", Parent: openRoot})
	if err != nil {
		t.Fatal(err)
	}
	openChild, err := client.Create(ctx, beads.CreateRequest{Title: "TUI default nested child", Parent: openParent})
	if err != nil {
		t.Fatal(err)
	}
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	ready, keys := make(chan model, 1), make(chan model, 2)
	program := tea.NewProgram(filterSmokeProgram{model: newModel(ctx, client), child: openChild, ready: ready, keys: keys},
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
	// The closed root's whole tree, including the open child, is excluded
	// from the default projection without losing the loaded source.
	if m.filter != filterOpenTrees || len(m.fullRows) != len(m.issues) || m.rowContains(parent) || m.rowContains(child) {
		t.Fatal("real bd list did not exclude the closed root's whole tree")
	}
	send := func(key byte) model {
		t.Helper()
		if _, err := writer.Write([]byte{key}); err != nil {
			t.Fatal(err)
		}
		return wait(keys)
	}
	m = send('p')
	if m.selectedID() != openParent || m.filter != filterOpenTrees {
		t.Fatal("terminal p failed on nested default-view issue")
	}
	m = send('f')
	m = send('o')
	m = send('g')
	m = send('g')
	for i := 0; m.selectedID() != child && i < len(m.rows); i++ {
		m = send('j')
	}
	if m.selectedID() != child {
		t.Fatal("open child under closed root not selectable in fo")
	}
	m = send('p')
	if m.selectedID() != parent || m.filter != filterOpen {
		t.Fatal("terminal p failed to select the retained parent")
	}
	m = send('P')
	assertFilterIDs(t, m.rows, parent, child)
	if m.selectedID() != parent || m.treeRootID != parent || !strings.Contains(m.View(), "tree "+parent) {
		t.Fatal("terminal P failed to reveal closed root")
	}
	m = send('f')
	m = send('o')
	if m.treeRootID != "" || !m.rowContains(parent) || !m.rowContains(openRoot) {
		t.Fatal("terminal same-filter choice did not clear reveal")
	}
	m = send('g')
	m = send('g')
	for i := 0; m.selectedID() != child && i < len(m.rows); i++ {
		m = send('j')
	}
	if m.selectedID() != child {
		t.Fatal("child unavailable after clearing reveal")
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
