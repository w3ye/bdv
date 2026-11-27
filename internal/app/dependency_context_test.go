package app

import (
	"testing"
	"unicode"

	"bdv/internal/beads"
)

func TestDependencyContextMembership(t *testing.T) {
	// The projection may show only "task"; membership must still resolve
	// through the hidden feature and epic in the complete issue list.
	all := []beads.Issue{
		{ID: "task", Parent: "feature"},
		{ID: "feature", IssueType: "feature", Parent: "epic"},
		{ID: "epic", IssueType: "epic"},
		{ID: "epic.fake", Dependencies: []beads.Edge{{DependsOnID: "epic", Type: "blocks"}}},
		{ID: "orphan", Parent: "missing"},
		{ID: "orphan-child", Parent: "orphan"},
		{ID: "cycle-a", Parent: "cycle-b"},
		{ID: "cycle-b", Parent: "cycle-a"},
		{ID: "cycle-child", Parent: "cycle-b"},
		{ID: "self", Parent: "self"},
		{ID: "nested", IssueType: "epic", Parent: "epic"},
		{ID: "nested-child", Parent: "nested"},
	}
	want := map[string]string{
		"task": "epic", "feature": "epic", "epic": "epic",
		"epic.fake": "", "orphan": "", "orphan-child": "",
		"cycle-a": "", "cycle-b": "", "cycle-child": "", "self": "",
		"nested": "nested", "nested-child": "nested",
	}
	// Membership must not depend on whether an ancestor was resolved first.
	for _, reverse := range []bool{false, true} {
		if reverse {
			for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
				all[i], all[j] = all[j], all[i]
			}
		}
		got := buildDependencyContext(all)
		for id, epic := range want {
			if actual, exists := got[id]; !exists || actual != epic {
				t.Errorf("reverse=%v membership[%q] = %q (present=%v), want %q", reverse, id, actual, exists, epic)
			}
		}
	}
}

func TestFormatDependencyContext(t *testing.T) {
	tests := []struct {
		name           string
		epic           string
		prerequisites  []string
		inCycle        bool
		blockedByCycle bool
		want           string
	}{
		{name: "standalone", want: "epic: none · prerequisites: none"},
		{name: "membership is not a blocker", epic: "epic", want: "epic: epic · prerequisites: none"},
		{name: "all prerequisite IDs including missing", epic: "epic", prerequisites: []string{"known", "missing", "other"}, want: "epic: epic · prerequisites: known, missing, other"},
		{name: "cycle participant", prerequisites: []string{"peer"}, inCycle: true, want: "epic: none · prerequisites: peer · cycle"},
		{name: "downstream of cycle", prerequisites: []string{"peer"}, blockedByCycle: true, want: "epic: none · prerequisites: peer · waiting on cycle"},
		{name: "participant takes precedence", inCycle: true, blockedByCycle: true, want: "epic: none · prerequisites: none · cycle"},
		{name: "terminal controls", epic: "epic\n\x1b[31m", prerequisites: []string{"id\tone", "id\r\u009btwo"}, want: "epic: epic  [31m · prerequisites: id one, id  two"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := formatDependencyContext(tt.epic, tt.prerequisites, tt.inCycle, tt.blockedByCycle)
			if got != tt.want {
				t.Fatalf("context = %q, want %q", got, tt.want)
			}
			for _, r := range got {
				if unicode.IsControl(r) {
					t.Fatalf("context contains terminal control %U", r)
				}
			}
		})
	}
}
