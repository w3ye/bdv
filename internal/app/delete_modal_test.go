package app

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type deleteLoader struct {
	issues   []beads.Issue
	shown    beads.Issue
	preview  []string
	writes   int
	approved []string
	writeErr error
	loadErr  error
}

func (l *deleteLoader) Load(context.Context) ([]beads.Issue, error)           { return l.issues, l.loadErr }
func (l *deleteLoader) Show(_ context.Context, _ string) (beads.Issue, error) { return l.shown, nil }
func (l *deleteLoader) PreviewDelete(_ context.Context, _ string) ([]string, error) {
	return slices.Clone(l.preview), nil
}
func (l *deleteLoader) Delete(_ context.Context, id string, approved []string) error {
	l.writes++
	l.approved = slices.Clone(approved)
	if l.writeErr != nil {
		return l.writeErr
	}
	for i := range l.issues {
		if l.issues[i].ID == id {
			l.issues = slices.Delete(l.issues, i, i+1)
			break
		}
	}
	return nil
}

func deleteKey(m model, key string) (model, tea.Cmd) {
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	return updated.(model), cmd
}
func deleteEnter(m model) (model, tea.Cmd) {
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	return updated.(model), cmd
}
func deliverDelete(m model, cmd tea.Cmd) (model, tea.Cmd) {
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, member := range batch {
			if next, ok := member().(loadedMsg); ok {
				msg = next
				break
			}
		}
	}
	updated, next := m.Update(msg)
	return updated.(model), next
}
func deletionModel(l *deleteLoader) model {
	m := navigationModel(l.issues)
	m.loader = l
	m.width, m.height = 110, 17
	return m
}

func TestDeleteModalRequiresExactIDAndOrphanAcknowledgment(t *testing.T) {
	l := &deleteLoader{issues: []beads.Issue{{ID: "parent", Title: "Parent"}, {ID: "parent.1", Parent: "parent"}, {ID: "other"}}, shown: beads.Issue{ID: "parent", Dependents: []beads.Edge{{IssueID: "parent.1", DependsOnID: "parent", Type: "parent-child"}}}, preview: []string{"parent.1"}}
	m := deletionModel(l)
	m = navigate(m, "j")
	m, preview := deleteKey(m, "D")
	if preview == nil || !m.deleteOpen || !m.deletePending || l.writes != 0 {
		t.Fatal("D did not open asynchronous preview")
	}
	m, _ = deliverDelete(m, preview)
	view := ansi.Strip(m.View())
	if !strings.Contains(view, "parent · Parent") || !strings.Contains(view, "Orphaned children/dependents") || !strings.Contains(view, "parent.1") || !strings.Contains(view, "ONLY this issue") {
		t.Fatalf("incorrect impact: %s", view)
	}
	for _, key := range []string{"q", "f", "r", "/", "j", "c", "m", "D"} {
		m, _ = deleteKey(m, key)
	}
	if m.quitting || m.focusRootID != "" || m.selectedID() != "parent" || m.searching || l.writes != 0 {
		t.Fatal("background commands escaped modal")
	}
	updated, _ := m.Update(tea.MouseMsg{X: 2, Y: 5, Action: tea.MouseActionMotion})
	m = updated.(model)
	if m.selectedID() != "parent" {
		t.Fatal("mouse escaped modal")
	}
	m, _ = deleteEnter(m)
	if l.writes != 0 || m.deleteStage != 0 {
		t.Fatal("unmatched ID submitted")
	}
	// Clear the wrong text and enter the exact ID.
	for range len(m.deleteInput) {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
		m = updated.(model)
	}
	m, _ = deleteKey(m, "parent")
	m, cmd := deleteEnter(m)
	if cmd != nil || m.deleteStage != 1 || l.writes != 0 {
		t.Fatal("missing second acknowledgment")
	}
	m, _ = deleteKey(m, "LINKS")
	m, _ = deleteEnter(m)
	if l.writes != 0 || !strings.Contains(m.deleteError, "ORPHAN") {
		t.Fatal("incorrect orphan acknowledgment accepted")
	}
	for range len(m.deleteInput) {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
		m = updated.(model)
	}
	m, _ = deleteKey(m, "ORPHAN")
	m, check := deleteEnter(m)
	if check == nil || l.writes != 0 {
		t.Fatal("delete did not re-check fresh impact asynchronously")
	}
	m, write := deliverDelete(m, check)
	if write == nil || !m.deletePending || l.writes != 0 {
		t.Fatal("re-check did not queue async delete")
	}
	m, _ = deleteEnter(m)
	if l.writes != 0 {
		t.Fatal("repeated enter wrote while pending")
	}
	m, reload := deliverDelete(m, write)
	if !m.deleteSaved || reload == nil || l.writes != 1 || !reflect.DeepEqual(l.approved, []string{"parent.1"}) {
		t.Fatalf("delete state incorrect: writes=%d saved=%v approved=%v", l.writes, m.deleteSaved, l.approved)
	}
	m, _ = deliverDelete(m, reload)
	if m.deleteOpen || m.selectedID() != "parent.1" || l.writes != 1 || m.detailsScroll != 0 {
		t.Fatalf("post-delete selection incorrect: selected=%s writes=%d", m.selectedID(), l.writes)
	}
	m, _ = deleteKey(m, "/")
	if !m.searching {
		t.Fatal("search no longer usable")
	}
}

func TestDeleteModalCancellationAndChangingImpact(t *testing.T) {
	l := &deleteLoader{issues: []beads.Issue{{ID: "a", Title: "A"}, {ID: "z"}}, shown: beads.Issue{ID: "a"}}
	m, cmd := deleteKey(deletionModel(l), "D")
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(model)
	m, _ = deliverDelete(m, cmd)
	if m.deleteOpen || l.writes != 0 {
		t.Fatal("cancel permitted stale preview or write")
	}
	m, cmd = deleteKey(m, "D")
	m, _ = deliverDelete(m, cmd)
	m, _ = deleteKey(m, "n")
	if m.deleteOpen || l.writes != 0 {
		t.Fatal("n failed to cancel empty input")
	}
	m, cmd = deleteKey(m, "D")
	m, _ = deliverDelete(m, cmd)
	m, _ = deleteKey(m, "a")
	l.preview = []string{"z"}
	l.shown.Dependents = []beads.Edge{{IssueID: "z", DependsOnID: "a", Type: "blocks"}}
	m, check := deleteEnter(m)
	m, write := deliverDelete(m, check)
	if write != nil || l.writes != 0 || m.deleteInput != "" || m.deleteStage != 0 || !strings.Contains(m.deleteError, "Relationships changed") || !strings.Contains(ansi.Strip(m.View()), "Orphaned children/dependents") {
		t.Fatal("changed impact was not reconfirmed")
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if updated.(model).deleteOpen || l.writes != 0 {
		t.Fatal("Esc after changed preview wrote")
	}
}

func TestDeleteIDStartingWithNCanStillBeTyped(t *testing.T) {
	l := &deleteLoader{issues: []beads.Issue{{ID: "new-issue"}}, shown: beads.Issue{ID: "new-issue"}}
	m, cmd := deleteKey(deletionModel(l), "D")
	m, _ = deliverDelete(m, cmd)
	m, _ = deleteKey(m, "n")
	if !m.deleteOpen || m.deleteInput != "n" {
		t.Fatal("n canceled an issue ID beginning with n")
	}
	m, _ = deleteKey(m, "ew-issue")
	m, cmd = deleteEnter(m)
	m, cmd = deliverDelete(m, cmd)
	if cmd == nil || l.writes != 0 {
		t.Fatal("exact n-prefixed ID did not reach guarded delete")
	}
	m, _ = deliverDelete(m, cmd)
	if l.writes != 1 {
		t.Fatal("n-prefixed issue was not deleted")
	}
}

func TestDeleteSameImpactedIDChangingDirectionRequiresNewOrphanApproval(t *testing.T) {
	l := &deleteLoader{issues: []beads.Issue{{ID: "target"}, {ID: "relative"}}, shown: beads.Issue{ID: "target", Dependencies: []beads.Edge{{IssueID: "target", DependsOnID: "relative", Type: "blocks"}}}, preview: []string{"relative"}}
	m := deletionModel(l)
	m = navigate(m, "j")
	m, cmd := deleteKey(m, "D")
	m, _ = deliverDelete(m, cmd)
	m, _ = deleteKey(m, "target")
	m, _ = deleteEnter(m)
	m, _ = deleteKey(m, "LINKS")
	l.shown.Dependencies = nil
	l.shown.Dependents = []beads.Edge{{IssueID: "relative", DependsOnID: "target", Type: "blocks"}}
	m, check := deleteEnter(m)
	m, write := deliverDelete(m, check)
	if write != nil || l.writes != 0 || m.deleteStage != 0 || m.deleteInput != "" || !strings.Contains(ansi.Strip(m.View()), "Orphaned children/dependents") {
		t.Fatal("new orphan relation escaped a stale outgoing-only acknowledgment")
	}
}

func TestDeleteLongImpactCanBeInspected(t *testing.T) {
	l := &deleteLoader{issues: []beads.Issue{{ID: "target"}}, shown: beads.Issue{ID: "target"}}
	for i := 0; i < 18; i++ {
		id := strings.Repeat("x", 18) + string(rune('a'+i))
		l.preview = append(l.preview, id)
		l.shown.Dependents = append(l.shown.Dependents, beads.Edge{IssueID: id, DependsOnID: "target", Type: "blocks"})
	}
	m, cmd := deleteKey(deletionModel(l), "D")
	m, _ = deliverDelete(m, cmd)
	m.height = 9
	first := ansi.Strip(m.View())
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	m = updated.(model)
	scrolled := ansi.Strip(m.View())
	if m.deleteScroll == 0 || first == scrolled || !strings.Contains(scrolled, "DELETE ISSUE") {
		t.Fatal("long impact preview cannot scroll without changing the selected issue")
	}
}

func TestDeleteOutgoingOnlyFocusAndReloadFailure(t *testing.T) {
	for _, marked := range []bool{false, true} {
		l := &deleteLoader{issues: []beads.Issue{{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "z"}}, shown: beads.Issue{ID: "b", Parent: "a", Dependencies: []beads.Edge{{IssueID: "b", DependsOnID: "a", Type: "parent-child"}}}, preview: []string{"a"}}
		m := deletionModel(l)
		if marked {
			m = markCursor(m)
		}
		m = navigate(m, "j")
		m = navigate(m, "w")
		if marked {
			m = navigate(m, "j")
		}
		m, cmd := deleteKey(m, "D")
		m, _ = deliverDelete(m, cmd)
		if !strings.Contains(ansi.Strip(m.View()), "Parents/prerequisites") || strings.Contains(ansi.Strip(m.View()), "Orphaned children/dependents") {
			t.Fatal("outgoing parent incorrectly called orphan")
		}
		m, _ = deleteKey(m, "b")
		m, _ = deleteEnter(m)
		m, _ = deleteKey(m, "LINKS")
		m, cmd = deleteEnter(m)
		m, cmd = deliverDelete(m, cmd)
		m, cmd = deliverDelete(m, cmd)
		l.loadErr = errors.New("offline")
		m, _ = deliverDelete(m, cmd)
		if !m.deleteOpen || !m.deleteSaved || l.writes != 1 || !strings.Contains(m.View(), "offline") {
			t.Fatal("reload failure lost known deletion")
		}
		l.loadErr = nil
		m, cmd = deleteEnter(m)
		if cmd == nil || l.writes != 1 {
			t.Fatal("retry repeated delete rather than reload")
		}
		m, _ = deliverDelete(m, cmd)
		if m.deleteOpen || m.focusActive() != marked || m.selectedID() != "a" || l.writes != 1 {
			t.Fatalf("focused root deletion failed: focus=%s selected=%s writes=%d", m.focusRootID, m.selectedID(), l.writes)
		}
		if marked {
			assertFilterIDs(t, m.rows, "a")
			assertMarked(t, m, "a")
		}
	}
}
