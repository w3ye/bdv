package app

import (
	"encoding/json"
	"sort"

	"bdv/internal/beads"
)

func (m model) focusActive() bool {
	return m.focusRootID != "" || m.focusIDs != nil
}

func (m model) focusContains(id string) bool {
	if m.focusIDs != nil {
		return m.focusIDs[id]
	}
	if m.focusRootID == "" {
		return true
	}
	for i, row := range m.fullRows {
		if row.Issue.ID == m.focusRootID {
			for _, member := range focusedRows(m.fullRows, i) {
				if member.Issue.ID == id {
					return true
				}
			}
			break
		}
	}
	return false
}

// Snapshot keys are sorted JSON arrays, in a namespace separate from issue IDs.
// Keep the entry key stable even when refresh prunes some snapshot members.
func (m *model) snapshotFocus() {
	m.focusIDs = make(map[string]bool, len(m.markedIDs))
	ids := make([]string, 0, len(m.markedIDs))
	for id := range m.markedIDs {
		m.focusIDs[id] = true
		ids = append(ids, id)
	}
	sort.Strings(ids)
	key, _ := json.Marshal(ids)
	m.focusSnapshotKey = string(key)
}

func (m *model) clearFocus() {
	m.focusRootID = ""
	m.focusIDs = nil
	m.focusSnapshotKey = ""
}

// collapseScope reads the active scope without allocating during rendering.
func (m model) collapseScope() map[string]bool {
	if m.focusIDs != nil {
		return m.snapshotCollapsed[m.focusSnapshotKey]
	}
	return m.collapsed[m.focusRootID]
}

func (m *model) writableCollapseScope() map[string]bool {
	if m.focusIDs != nil {
		if m.snapshotCollapsed == nil {
			m.snapshotCollapsed = make(map[string]map[string]bool)
		}
		if m.snapshotCollapsed[m.focusSnapshotKey] == nil {
			m.snapshotCollapsed[m.focusSnapshotKey] = make(map[string]bool)
		}
		return m.snapshotCollapsed[m.focusSnapshotKey]
	}
	if m.collapsed == nil {
		m.collapsed = make(map[string]map[string]bool)
	}
	if m.collapsed[m.focusRootID] == nil {
		m.collapsed[m.focusRootID] = make(map[string]bool)
	}
	return m.collapsed[m.focusRootID]
}

func (m *model) focusedSource() []treeRow {
	if m.focusIDs != nil {
		surviving := make(map[string]bool, len(m.fullRows))
		for _, row := range m.fullRows {
			surviving[row.Issue.ID] = true
		}
		for id := range m.focusIDs {
			if !surviving[id] {
				delete(m.focusIDs, id)
			}
		}
		if len(m.focusIDs) != 0 {
			seen := make(map[string]bool, len(m.focusIDs))
			return filterTree(m.fullRows, func(issue beads.Issue) bool {
				if !m.focusIDs[issue.ID] || seen[issue.ID] {
					return false
				}
				seen[issue.ID] = true
				return true
			})
		}
		m.feedback = "Focused issues are no longer in the issue list; showing " + m.filter.name() + "."
	} else if m.focusRootID != "" {
		for i, row := range m.fullRows {
			if row.Issue.ID == m.focusRootID {
				return focusedRows(m.fullRows, i)
			}
		}
		m.feedback = "Focused issue is no longer in the issue list; showing " + m.filter.name() + "."
	} else {
		return m.fullRows
	}
	m.restoreSearchBranches()
	m.clearFocus()
	m.focusReturnScroll, m.focusReturnTopID = 0, ""
	if m.searching {
		m.searchScopeFeedback = m.feedback
	}
	return m.fullRows
}
