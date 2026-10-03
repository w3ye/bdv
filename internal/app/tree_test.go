package app

import (
	"reflect"
	"testing"

	"bdv/internal/beads"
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
