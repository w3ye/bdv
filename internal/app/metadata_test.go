package app

import (
	"reflect"
	"testing"
	"time"

	"bdv/internal/beads"
)

func metadataDate(t *testing.T, value string) *time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatal(err)
	}
	return &parsed
}

func TestMetadataLinesDirectionAndAvailableFields(t *testing.T) {
	created := metadataDate(t, "2026-10-03T12:34:56.123+05:30")
	started := metadataDate(t, "2026-10-04T14:00:00-04:00")
	updated := metadataDate(t, "2026-10-05T15:00:00Z")
	selected := beads.Issue{
		ID: "task", Parent: "epic", Labels: []string{"bdv", "mvp"},
		CreatedAt: created, UpdatedAt: updated, CreatedBy: "Builder",
		Dependencies: []beads.Edge{
			{IssueID: "task", DependsOnID: "prerequisite", Type: "blocks"},
			{IssueID: "task", DependsOnID: "missing", Type: "blocks"},
			{IssueID: "task", DependsOnID: "epic", Type: "parent-child"},
			{IssueID: "task", DependsOnID: "other", Type: "related"},
		},
	}
	all := []beads.Issue{
		selected,
		{ID: "epic", Title: "Roadmap", Status: "open"},
		{ID: "prerequisite", Title: "Gate", Status: "closed"},
		{ID: "dependent", Title: "Consumer", Status: "blocked", Dependencies: []beads.Edge{{IssueID: "dependent", DependsOnID: "task", Type: "blocks"}}},
		{ID: "not-a-blocker", Dependencies: []beads.Edge{{IssueID: "not-a-blocker", DependsOnID: "task", Type: "parent-child"}}},
	}
	shown := beads.Issue{
		ID: "task", StartedAt: started,
		Dependencies: append(append([]beads.Edge{}, selected.Dependencies...), beads.Edge{IssueID: "task", DependsOnID: "stub", Type: "blocks", RelatedIssue: &beads.Issue{ID: "stub", Title: "Outside list", Status: "deferred"}}),
		Dependents: []beads.Edge{
			{IssueID: "dependent", DependsOnID: "task", Type: "blocks"},
			{IssueID: "unlisted", DependsOnID: "task", Type: "blocks", RelatedIssue: &beads.Issue{ID: "unlisted", Title: "Stub dependent"}},
		},
	}
	want := []string{
		"Parent: epic · Roadmap (open)",
		"Depends on:",
		"  missing", "  prerequisite · Gate (closed)", "  stub · Outside list (deferred)",
		"Blocks:",
		"  dependent · Consumer (blocked)", "  unlisted · Stub dependent (Not available)",
		"Labels: bdv, mvp",
		"Created: 2026-10-03T12:34:56.123+05:30", "Started: 2026-10-04T14:00:00-04:00",
		"Updated: 2026-10-05T15:00:00Z", "Created by: Builder",
	}
	if got := metadataLines(selected, all, &shown); !reflect.DeepEqual(got, want) {
		t.Fatalf("metadata mismatch\ngot:  %#v\nwant: %#v", got, want)
	}
}

func TestMetadataLinesSparseListAndShow(t *testing.T) {
	updated := metadataDate(t, "2026-10-03T03:03:03+03:00")
	selected := beads.Issue{ID: "child", UpdatedAt: updated, Dependencies: []beads.Edge{
		{IssueID: "child", DependsOnID: "lost-parent", Type: "parent-child"},
	}}
	shown := beads.Issue{ID: "child", Dependencies: []beads.Edge{
		{IssueID: "child", DependsOnID: "missing-prerequisite", Type: "blocks"},
	}}
	want := []string{
		"Parent: None", "Depends on:", "  missing-prerequisite", "Blocks:", "  None",
		"Labels: Not available", "Created: Not available", "Started: Not available",
		"Updated: 2026-10-03T03:03:03+03:00", "Created by: Not available",
	}
	if got := metadataLines(selected, nil, &shown); !reflect.DeepEqual(got, want) {
		t.Fatalf("sparse metadata mismatch\ngot:  %#v\nwant: %#v", got, want)
	}
	selected = beads.Issue{ID: "other"}
	want = []string{
		"Parent: None", "Depends on:", "  None", "Blocks:", "  None", "Labels: Not available",
		"Created: Not available", "Started: Not available", "Updated: Not available", "Created by: Not available",
	}
	if got := metadataLines(selected, nil, &shown); !reflect.DeepEqual(got, want) {
		t.Fatalf("unrelated Show must not leak into selected issue: %#v", got)
	}
}

func TestMetadataLinesFreshRelationshipsReplaceCachedSnapshot(t *testing.T) {
	selected := beads.Issue{ID: "task", Parent: "old-parent", Dependencies: []beads.Edge{
		{IssueID: "task", DependsOnID: "old-parent", Type: "parent-child"},
		{IssueID: "task", DependsOnID: "old-gate", Type: "blocks"},
	}, Dependents: []beads.Edge{{IssueID: "old-consumer", DependsOnID: "task", Type: "blocks"}}}
	all := []beads.Issue{selected,
		{ID: "old-consumer", Dependencies: selected.Dependents},
		{ID: "new-parent", Title: "Cached parent", Status: "open"},
		{ID: "new-gate", Title: "Cached gate", Status: "open"},
		{ID: "new-consumer", Title: "Consumer fallback", Status: "open"},
	}
	for _, tc := range []struct {
		name  string
		shown beads.Issue
		want  []string
	}{
		{
			name:  "omitted empty arrays from bd show",
			shown: beads.Issue{ID: "task"},
			want:  []string{"Parent: None", "Depends on:", "  None", "Blocks:", "  None"},
		},
		{
			name:  "explicit empty arrays",
			shown: beads.Issue{ID: "task", Dependencies: []beads.Edge{}, Dependents: []beads.Edge{}},
			want:  []string{"Parent: None", "Depends on:", "  None", "Blocks:", "  None"},
		},
		{
			name: "replacement relations and fresh related fields",
			shown: beads.Issue{ID: "task", Dependencies: []beads.Edge{
				{IssueID: "task", DependsOnID: "new-parent", Type: "parent-child", RelatedIssue: &beads.Issue{ID: "new-parent", Title: "Fresh parent", Status: "closed"}},
				{IssueID: "task", DependsOnID: "new-gate", Type: "blocks", RelatedIssue: &beads.Issue{ID: "new-gate", Title: "Fresh gate", Status: "closed"}},
			}, Dependents: []beads.Edge{
				{IssueID: "new-consumer", DependsOnID: "task", Type: "blocks", RelatedIssue: &beads.Issue{ID: "new-consumer", Status: "blocked"}},
			}},
			want: []string{"Parent: new-parent · Fresh parent (closed)", "Depends on:", "  new-gate · Fresh gate (closed)", "Blocks:", "  new-consumer · Consumer fallback (blocked)"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := metadataLines(selected, all, &tc.shown)
			if !reflect.DeepEqual(got[:5], tc.want) {
				t.Fatalf("fresh relationships mismatch\ngot: %#v\nwant: %#v", got, tc.want)
			}
		})
	}
}

func TestMetadataLinesEmptyLabelsAndUnknownRelatedFields(t *testing.T) {
	selected := beads.Issue{ID: "task", Labels: []string{}, Dependents: []beads.Edge{{IssueID: "dependent", DependsOnID: "task", Type: "blocks"}}}
	all := []beads.Issue{{ID: "dependent", Status: "custom-state"}}
	got := metadataLines(selected, all, nil)
	if got[0] != "Parent: None" || got[2] != "  None" || got[4] != "  dependent · Not available (custom-state)" || got[5] != "Labels: None" {
		t.Fatalf("unknown or empty metadata incorrectly inferred: %#v", got)
	}
}
