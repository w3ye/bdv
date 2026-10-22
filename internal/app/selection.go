package app

// toggleMarks snapshots the cursor's complete normalized branch, independently
// of filtering, collapse, hover, and focus. A partial branch becomes fully marked.
func (m *model) toggleMarks() {
	if m.loading || (m.err != nil && !m.hasLoaded) {
		return
	}
	id := m.selectedID()
	if id == "" {
		m.feedback = "No issue selected to mark."
		return
	}
	for start, row := range m.fullRows {
		if row.Issue.ID != id {
			continue
		}
		end := start + 1
		for end < len(m.fullRows) && m.fullRows[end].Depth > row.Depth {
			end++
		}
		members := m.fullRows[start:end]
		allMarked := true
		for _, member := range members {
			if !m.markedIDs[member.Issue.ID] {
				allMarked = false
				break
			}
		}
		if m.markedIDs == nil {
			m.markedIDs = make(map[string]bool)
		}
		for _, member := range members {
			if allMarked {
				delete(m.markedIDs, member.Issue.ID)
			} else {
				m.markedIDs[member.Issue.ID] = true
			}
		}
		m.feedback = ""
		return
	}
}

// Source replacement prunes missing IDs only. Projection changes cannot remove
// marks, and newly created or reparented descendants never join automatically.
func (m *model) reconcileMarks() {
	if len(m.markedIDs) == 0 {
		return
	}
	surviving := make(map[string]bool, len(m.fullRows))
	for _, row := range m.fullRows {
		surviving[row.Issue.ID] = true
	}
	for id := range m.markedIDs {
		if !surviving[id] {
			delete(m.markedIDs, id)
		}
	}
}
