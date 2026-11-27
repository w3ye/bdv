package app

import (
	"strings"

	"bdv/internal/beads"
)

// buildDependencyContext resolves each issue's nearest epic using only Parent.
// Call once per projection with the complete, unfiltered issue list, then look
// up each visible row by ID. Epic rows map to themselves. Values are raw IDs;
// an empty value means no known epic (including missing parents or parent
// cycles without an epic). Neither ID prefixes nor blocking edges imply
// membership. A known epic ends the search even if its own parent is malformed.
func buildDependencyContext(all []beads.Issue) map[string]string {
	byID := make(map[string]beads.Issue, len(all))
	for _, issue := range all {
		byID[issue.ID] = issue
	}
	membership := make(map[string]string, len(all))
	for _, start := range all {
		if _, resolved := membership[start.ID]; resolved {
			continue
		}
		path := make([]string, 0)
		seen := make(map[string]bool)
		id, epic := start.ID, ""
		for id != "" {
			if known, resolved := membership[id]; resolved {
				epic = known
				break
			}
			if seen[id] {
				break
			}
			issue, exists := byID[id]
			if !exists {
				break
			}
			seen[id] = true
			path = append(path, id)
			if issue.IssueType == "epic" {
				epic = id
				break
			}
			id = issue.Parent
		}
		for _, visited := range path {
			membership[visited] = epic
		}
	}
	return membership
}

// formatDependencyContext labels membership separately from direct blocking
// prerequisites supplied by the ordering layer. It retains every prerequisite
// ID, including IDs absent from the issue lookup, in caller-provided order.
// Cycle membership takes precedence over waiting on a cycle. The result is
// unstyled, single-line printable text; layout/truncation belongs to the caller.
func formatDependencyContext(epic string, prerequisites []string, inCycle, blockedByCycle bool) string {
	if epic == "" {
		epic = "none"
	}
	required := "none"
	if len(prerequisites) > 0 {
		required = strings.Join(prerequisites, ", ")
	}
	context := "epic: " + epic + " · prerequisites: " + required
	if inCycle {
		context += " · cycle"
	} else if blockedByCycle {
		context += " · waiting on cycle"
	}
	return printable(context)
}
