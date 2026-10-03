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

type treeShape struct {
	id        string
	depth     int
	ancestors []bool
	last      bool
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
	if m.selectedID() != "b" || m.visibleIssueStart() > m.selected {
		t.Fatalf("hidden selection not reconciled to nearest ancestor: %q", m.selectedID())
	}
	m.selectRow(3) // e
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
		if _, err := writer.Write([]byte{'f'}); err != nil {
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
