package app

import "maps"

// viewState contains only browsing context. Source data, marks, pending writes,
// watch generations and transient input owners always belong to the session.
type viewState struct {
	dependencyView                            bool
	filter                                    issueFilter
	focusRootID, focusSnapshotKey, treeRootID string
	focusIDs                                  map[string]bool
	collapsed, snapshotCollapsed              map[string]map[string]bool
	selectedID, topID, searchQuery            string
	scroll, detailsScroll                     int
	focusReturnScroll                         int
	focusReturnTopID                          string
	notice                                    string
}

func cloneCollapse(source map[string]map[string]bool) map[string]map[string]bool {
	if source == nil {
		return nil
	}
	result := make(map[string]map[string]bool, len(source))
	for key, ids := range source {
		result[key] = maps.Clone(ids)
	}
	return result
}

func (m model) captureView() *viewState {
	s := &viewState{
		dependencyView: m.dependencyView,
		filter:         m.filter, focusRootID: m.focusRootID, focusIDs: maps.Clone(m.focusIDs),
		focusSnapshotKey: m.focusSnapshotKey, treeRootID: m.treeRootID,
		collapsed: cloneCollapse(m.collapsed), snapshotCollapsed: cloneCollapse(m.snapshotCollapsed),
		selectedID: m.selectedID(), scroll: m.scroll, detailsScroll: m.detailsScroll,
		searchQuery: m.searchQuery, focusReturnScroll: m.focusReturnScroll, focusReturnTopID: m.focusReturnTopID,
	}
	if top := m.visibleIssueStart(); top < len(m.rows) {
		s.topID = m.rows[top].Issue.ID
	}
	return s
}

func (m *model) restoreView(s *viewState) {
	m.restoreViewSelecting(s, s.selectedID)
}

func (m *model) restoreViewSelecting(s *viewState, selectedID string) {
	m.restoreSearchBranches()
	m.dependencyView = s.dependencyView
	m.filter, m.focusRootID, m.focusSnapshotKey, m.treeRootID = s.filter, s.focusRootID, s.focusSnapshotKey, s.treeRootID
	m.focusIDs = maps.Clone(s.focusIDs)
	m.collapsed, m.snapshotCollapsed = cloneCollapse(s.collapsed), cloneCollapse(s.snapshotCollapsed)
	m.searchQuery = s.searchQuery
	m.focusReturnScroll, m.focusReturnTopID = s.focusReturnScroll, s.focusReturnTopID
	m.hoveredID, m.pendingG = "", false
	m.rebuildRows()
	if !m.rowContains(selectedID) {
		selectedID = s.selectedID
	}
	m.revealIssue(selectedID)
	m.selected, m.detailsScroll = 0, 0
	if row := m.visibleIndex(selectedID); row >= 0 {
		m.selected = row
		if m.selectedID() == s.selectedID {
			m.detailsScroll = s.detailsScroll
		}
	}
	m.scroll = s.scroll
	if top := m.visibleIndex(s.topID); top >= 0 {
		m.scroll = top
	}
	m.ensureSelectedVisible()
	m.clampDetailsScroll()
	m.feedback = s.notice
	s.notice = ""
}

func (m *model) cycleView() {
	if m.loading {
		return
	}
	if m.focusedView && m.listView != nil {
		m.retainedFocus = m.captureView()
		m.focusedView = false
		m.restoreView(m.listView)
	} else if m.retainedFocus != nil {
		m.listView = m.captureView()
		m.focusedView = true
		m.restoreView(m.retainedFocus)
	} else {
		m.feedback = "No retained focus. Mark with Space, then w; or focus the cursor with w."
	}
}

// Prune inactive membership on every accepted source replacement, not merely
// on activation: a deleted/recreated ID must not silently rejoin a snapshot.
func (m *model) reconcileSavedViews() {
	surviving := make(map[string]bool, len(m.fullRows))
	for _, row := range m.fullRows {
		surviving[row.Issue.ID] = true
	}
	prune := func(s *viewState) bool {
		if s == nil {
			return false
		}
		for _, scopes := range []map[string]map[string]bool{s.collapsed, s.snapshotCollapsed} {
			for _, ids := range scopes {
				for id := range ids {
					if !surviving[id] {
						delete(ids, id)
					}
				}
			}
		}
		for scope := range s.collapsed {
			if scope != "" && !surviving[scope] {
				delete(s.collapsed, scope)
			}
		}
		for id := range s.focusIDs {
			if !surviving[id] {
				delete(s.focusIDs, id)
			}
		}
		if !surviving[s.selectedID] {
			s.selectedID, s.detailsScroll = "", 0
		}
		if !surviving[s.topID] {
			s.topID = ""
		}
		if s.treeRootID != "" {
			previous := s.treeRootID
			s.treeRootID, _ = normalizedTree(m.fullRows, previous)
			if s.treeRootID == "" {
				s.notice = "Tree root " + printable(previous) + " is no longer in the issue list; showing " + s.filter.name() + "."
			}
		}
		return (s.focusRootID == "" || surviving[s.focusRootID]) && (s.focusIDs == nil || len(s.focusIDs) > 0)
	}
	if m.focusedView {
		prune(m.listView)
	} else if !prune(m.retainedFocus) {
		m.retainedFocus = nil
	}
}
