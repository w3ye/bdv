package app

import (
	"sort"
	"strings"
	"time"

	"bdv/internal/beads"
)

// metadataLines prepares the selected issue's flyover without terminal geometry or IO.
// all is the complete (unfiltered) issue list; shown is a successful bd Show row.
// Show requests all dependents: its relationships replace List's snapshot even
// when empty arrays are omitted. Optional audit fields and related issue stubs
// can still be sparse and use List metadata as a fallback.
func metadataLines(selected beads.Issue, all []beads.Issue, shown *beads.Issue) []string {
	byID := make(map[string]*beads.Issue, len(all))
	for i := range all {
		byID[all[i].ID] = &all[i]
	}
	issue := beads.Issue{ID: selected.ID}
	if full := byID[selected.ID]; full != nil {
		mergeMetadata(&issue, full)
	}
	mergeMetadata(&issue, &selected)
	if shown != nil && shown.ID == selected.ID {
		mergeMetadata(&issue, shown)
	} else {
		shown = nil
	}
	outgoing := make(map[string]beads.Issue)
	incoming := make(map[string]beads.Issue)
	parent := issue.Parent
	var parentIssue *beads.Issue
	addEdges := func(edges []beads.Edge) {
		for _, edge := range edges {
			if edge.IssueID == selected.ID {
				if edge.Type == "parent-child" && parent == "" && edge.DependsOnID != "" {
					parent = edge.DependsOnID
				}
				if edge.Type == "parent-child" && edge.DependsOnID == parent && edge.RelatedIssue != nil && edge.RelatedIssue.ID == parent {
					parentIssue = edge.RelatedIssue
				}
				if edge.Type == "blocks" && edge.DependsOnID != "" {
					addRelation(outgoing, edge.DependsOnID, edge.RelatedIssue)
				}
			} else if edge.DependsOnID == selected.ID && edge.Type == "blocks" && edge.IssueID != "" {
				addRelation(incoming, edge.IssueID, edge.RelatedIssue)
			}
		}
	}
	if shown != nil {
		parent = shown.Parent
		addEdges(shown.Dependencies)
		addEdges(shown.Dependents)
	} else {
		if full := byID[selected.ID]; full != nil {
			addEdges(full.Dependencies)
			addEdges(full.Dependents)
		}
		addEdges(selected.Dependencies)
		addEdges(selected.Dependents)
		// Without Show, other List rows supply incoming relationships.
		for i := range all {
			if all[i].ID != selected.ID {
				addEdges(all[i].Dependencies)
			}
		}
	}

	lines := []string{"Parent: " + relationName(parent, byID, parentIssue), "Depends on:"}
	lines = append(lines, relationLines(outgoing, byID)...)
	lines = append(lines, "Blocks:")
	lines = append(lines, relationLines(incoming, byID)...)
	return append(lines,
		"Labels: "+labelDisplay(issue.Labels),
		"Created: "+metadataTime(issue.CreatedAt),
		"Started: "+metadataTime(issue.StartedAt),
		"Updated: "+metadataTime(issue.UpdatedAt),
		"Created by: "+metadataValue(issue.CreatedBy),
	)
}

func labelDisplay(labels []string) string {
	if labels == nil {
		return "Not available"
	}
	if len(labels) == 0 {
		return "None"
	}
	var result strings.Builder
	for i, label := range labels {
		if i != 0 {
			result.WriteString(", ")
		}
		result.WriteString(printable(label))
	}
	return result.String()
}

func mergeMetadata(dst, src *beads.Issue) {
	if src.Parent != "" {
		dst.Parent = src.Parent
	}
	if src.Labels != nil {
		dst.Labels = src.Labels
	}
	if src.CreatedAt != nil {
		dst.CreatedAt = src.CreatedAt
	}
	if src.StartedAt != nil {
		dst.StartedAt = src.StartedAt
	}
	if src.UpdatedAt != nil {
		dst.UpdatedAt = src.UpdatedAt
	}
	if src.CreatedBy != "" {
		dst.CreatedBy = src.CreatedBy
	}
}

func addRelation(relations map[string]beads.Issue, id string, related *beads.Issue) {
	existing := relations[id]
	if related != nil && related.ID == id {
		if related.Title != "" {
			existing.Title = related.Title
		}
		if related.Status != "" {
			existing.Status = related.Status
		}
	}
	relations[id] = existing
}

func relationLines(relations map[string]beads.Issue, byID map[string]*beads.Issue) []string {
	if len(relations) == 0 {
		return []string{"  None"}
	}
	ids := make([]string, 0, len(relations))
	for id := range relations {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	lines := make([]string, 0, len(ids))
	for _, id := range ids {
		related := relations[id]
		lines = append(lines, "  "+relationName(id, byID, &related))
	}
	return lines
}

func relationName(id string, byID map[string]*beads.Issue, related *beads.Issue) string {
	if id == "" {
		return "None"
	}
	full := byID[id]
	title, status := "", ""
	if related != nil {
		title, status = related.Title, related.Status
	}
	if title == "" && full != nil {
		title = full.Title
	}
	if status == "" && full != nil {
		status = full.Status
	}
	if title == "" && status == "" {
		return printable(id)
	}
	return printable(id) + " · " + metadataValue(title) + " (" + metadataValue(status) + ")"
}

func metadataValue(value string) string {
	if value == "" {
		return "Not available"
	}
	return printable(value)
}

func metadataTime(value *time.Time) string {
	if value == nil || value.IsZero() {
		return "Not available"
	}
	return value.Format(time.RFC3339Nano)
}
