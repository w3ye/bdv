package app

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func creationKey(m model, key tea.KeyMsg) model {
	updated, _ := m.Update(key)
	return updated.(model)
}

func creationRune(m model, letter rune) model {
	return creationKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{letter}})
}

func creationText(m model, text string) model {
	for _, letter := range text {
		m = creationRune(m, letter)
	}
	return m
}

func TestCreationFormEightFieldsAndModalKeys(t *testing.T) {
	m := navigationModel([]beads.Issue{{ID: "existing", Title: "Existing"}})
	m = creationRune(m, 'n')
	if !m.creationOpen || m.creation.focused != -1 {
		t.Fatal("n did not open the unfocused creation form")
	}
	fields := []struct {
		key   rune
		value string
	}{
		{'I', "custom-1"}, {'T', "New title"}, {'D', "# Heading"}, {'P', "0"},
		{'S', "in_progress"}, {'L', "one, two"}, {'A', "parent-1"}, {'E', "dep-1, dep-2"},
	}
	for i, field := range fields {
		m = creationRune(m, field.key)
		if m.creation.focused != i {
			t.Fatalf("hint %c selected field %d instead of %d", field.key, m.creation.focused, i)
		}
		m = creationText(m, field.value)
		if m.creation.values[i] != field.value || !m.creationOpen || m.selectedID() != "existing" {
			t.Fatalf("typing in field %d was intercepted: %+v", i, m.creation)
		}
		m = creationKey(m, tea.KeyMsg{Type: tea.KeyEnter})
		if !m.creationOpen || m.creation.focused != -1 || m.creation.ready {
			t.Fatalf("Enter submitted rather than unfocusing field %d", i)
		}
	}
	m = creationRune(m, 'd')
	m = creationKey(m, tea.KeyMsg{Type: tea.KeyCtrlO})
	m = creationText(m, "**body**")
	m = creationKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if !m.creationOpen || m.creation.values[createDescription] != "# Heading\n**body**" {
		t.Fatal("description newline shortcut or focused Esc did not work")
	}
	m = creationRune(m, 't')
	m = creationText(m, " updated")
	m = creationKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = creationKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	request, err := m.creation.validatedRequest()
	if err != nil || !m.creation.ready || !m.creationOpen {
		t.Fatalf("valid request not exposed: %+v %v", m.creation, err)
	}
	if request.Title != "New title updated" || request.ID != "custom-1" || request.Description != "# Heading\n**body**" || request.Priority == nil || *request.Priority != 0 || request.Status != "in_progress" || request.Parent != "parent-1" || !reflect.DeepEqual(request.Labels, []string{"one", "two"}) || !reflect.DeepEqual(request.Prerequisites, []string{"dep-1", "dep-2"}) {
		t.Fatalf("creation request lost a field: %+v", request)
	}
	m = creationKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.creationOpen || m.selectedID() != "existing" || m.quitting {
		t.Fatal("unfocused Esc did not cancel and restore the browser")
	}
}

func TestCreationValidationBeforeSubmission(t *testing.T) {
	f := newCreationForm()
	f.values[createID] = "bad id"
	f.values[createPriority] = "5"
	f.values[createStatus] = "unknown"
	f.values[createLabels] = "alpha, , beta"
	f.values[createParent] = "parent:id"
	f.values[createDependencies] = "ok, bad id, "
	if request, err := f.validatedRequest(); err == nil || request.Title != "" || f.ready {
		t.Fatalf("invalid form exposed request: %+v %v", request, err)
	}
	for _, i := range []int{createID, createTitle, createPriority, createStatus, createLabels, createParent, createDependencies} {
		if f.errors[i] == "" {
			t.Fatalf("field %s validation missing", creationHints[i])
		}
	}
	f.values = [createFieldCount]string{}
	f.values[createTitle] = "  Title  "
	request, err := f.validatedRequest()
	if err != nil || request.Title != "Title" || request.Priority != nil || len(request.Labels) != 0 || len(request.Prerequisites) != 0 {
		t.Fatalf("blank optional fields should use defaults: %+v %v", request, err)
	}
}

func TestCreationFormNarrowTerminalAndSearchIsolation(t *testing.T) {
	m := navigationModel([]beads.Issue{{ID: "one", Title: "Match"}, {ID: "two", Title: "Match"}})
	m.width, m.height = 18, 7
	m = creationRune(m, 'n')
	m = creationRune(m, 'e')
	m = creationText(m, "dependency")
	view := m.View()
	if !strings.Contains(view, "> E: dependency│") || !strings.Contains(view, "EDIT E") {
		t.Fatalf("focused last field not visible in short terminal: %q", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if ansi.StringWidth(line) != m.width {
			t.Fatalf("rendered line width %d != %d: %q", ansi.StringWidth(line), m.width, line)
		}
	}
	m = creationRune(m, 'q')
	m = creationRune(m, 'n')
	if m.quitting || !m.creationOpen || m.creation.values[createDependencies] != "dependencyqn" {
		t.Fatal("background shortcuts acted while editing")
	}
	m = creationKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	m = creationKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	m = creationRune(m, '/')
	m = creationText(m, "Match")
	m = creationKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = creationRune(m, ']')
	if m.selectedID() != "two" {
		t.Fatalf("search repeat was not remapped to ]: %s", m.selectedID())
	}
}

type createLoader struct {
	issues []beads.Issue
	id     string
	err    error
	writes int
}

func (l *createLoader) Load(context.Context) ([]beads.Issue, error) {
	return l.issues, nil
}

func (l *createLoader) Create(_ context.Context, request beads.CreateRequest) (string, error) {
	l.writes++
	if l.err == nil || l.id != "" {
		l.issues = append(l.issues, beads.Issue{ID: l.id, Title: request.Title, Parent: request.Parent})
	}
	return l.id, l.err
}

func submitCreation(t *testing.T, m model, parent string) (model, tea.Cmd) {
	t.Helper()
	m = creationRune(m, 'n')
	m = creationRune(m, 't')
	m = creationText(m, "New task")
	m = creationKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m.creation.values[createParent] = parent
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("valid submission did not schedule a write")
	}
	return updated.(model), cmd
}

func TestCreationSubmitPendingAndReconcileFocus(t *testing.T) {
	for _, tc := range []struct {
		name, parent string
		marked       bool
	}{
		{name: "inside subtree", parent: "parent"},
		{name: "outside subtree", parent: "other"},
		{name: "new child outside marked snapshot", parent: "parent", marked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &createLoader{issues: []beads.Issue{{ID: "parent"}, {ID: "other"}}, id: "actual-generated-id"}
			m := navigationModel(l.issues)
			m.loader = l
			m.searchQuery = "existing search"
			m.detailsScroll = 2
			m = navigate(m, "G")
			if tc.marked {
				m = markCursor(m)
			}
			m = navigate(m, "w")
			m = navigate(m, "W")
			m, oldLoad := nextWatchLoad(t, m)
			oldGeneration := m.watchGeneration
			_ = oldLoad // a watcher load may still finish despite cancellation.
			m, write := submitCreation(t, m, tc.parent)
			if !m.creationPending || !m.watchPaused || l.writes != 0 {
				t.Fatal("submission was not asynchronous or did not pause watch")
			}
			updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			if cmd != nil || !updated.(model).creationPending {
				t.Fatal("Enter during write triggered another command")
			}
			m = creationRune(m, 'q')
			m = creationKey(m, tea.KeyMsg{Type: tea.KeyEsc})
			updated, _ = m.Update(tea.WindowSizeMsg{Width: 72, Height: 18})
			m = updated.(model)
			if !m.creationOpen || m.quitting || m.width != 72 || m.height != 18 {
				t.Fatal("write blocked resize, modal protection or terminal responsiveness")
			}
			updated, _ = m.Update(write())
			m = updated.(model)
			if l.writes != 1 || !m.creationOpen || m.creationCreatedID != l.id {
				t.Fatalf("write did not preserve known ID until refresh: %+v", m)
			}
			updated, refresh := m.Update(loadedMsg{issues: []beads.Issue{{ID: "parent"}}, generation: oldGeneration})
			m = updated.(model)
			if refresh == nil || !m.loadPending || !m.creationOpen {
				t.Fatal("canceled watcher did not schedule a fresh post-create load")
			}
			updated, _ = m.Update(loadedMsg{issues: []beads.Issue{{ID: "parent"}}, generation: oldGeneration})
			m = updated.(model)
			if !m.loadPending {
				t.Fatal("late stale watcher result consumed the new pending load")
			}
			updated, _ = m.Update(loadedMsg{issues: l.issues, generation: m.watchGeneration})
			m = updated.(model)
			wantSelected := l.id
			if tc.parent == "other" || tc.marked {
				wantSelected = "parent"
				if !strings.Contains(m.feedback, l.id) || !strings.Contains(m.feedback, "outside the current view") {
					t.Fatal("excluded creation did not report its saved ID")
				}
			}
			if m.creationOpen || m.selectedID() != wantSelected || m.detailsScroll != 0 || m.searchQuery != "existing search" || m.width != 72 || l.writes != 1 {
				t.Fatalf("created issue not selected without disturbing unrelated view state: %+v", m)
			}
			if !m.focusActive() {
				t.Fatalf("wrong focus after creating %s under %s: %q", l.id, tc.parent, m.focusRootID)
			}
			if tc.marked {
				assertMarked(t, m, "parent")
			}
			updated, _ = m.Update(loadedMsg{issues: []beads.Issue{{ID: "parent"}}, generation: oldGeneration})
			if updated.(model).selectedID() != wantSelected {
				t.Fatal("late watcher hid selected issue")
			}
		})
	}
}

func TestCreationFailurePreservesDraftAndPreventsDuplicate(t *testing.T) {
	for _, tc := range []struct {
		name, id string
	}{
		{name: "ambiguous write failure"}, {name: "created but parent update failed", id: "existing-created-id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &createLoader{issues: []beads.Issue{{ID: "old"}}, id: tc.id, err: errors.New("bd failed")}
			m := navigationModel(l.issues)
			m.loader = l
			m, write := submitCreation(t, m, "")
			updated, _ := m.Update(write())
			m = updated.(model)
			if !m.creationOpen || m.creationPending || !m.creationWriteFailed || m.creationCreatedID != tc.id || m.creation.values[createTitle] != "New task" || !strings.Contains(m.View(), "bd failed") {
				t.Fatalf("write failure discarded the form or its error: %+v", m)
			}
			m = creationRune(m, 't')
			m = creationText(m, " edited")
			m = creationKey(m, tea.KeyMsg{Type: tea.KeyEnter})
			updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			m = updated.(model)
			if cmd != nil || l.writes != 1 || m.creation.values[createTitle] != "New task edited" {
				t.Fatal("failed write retried or prevented editing the retained draft")
			}
			m = creationKey(m, tea.KeyMsg{Type: tea.KeyEsc})
			if m.creationOpen {
				t.Fatal("failed write trapped user in creation form")
			}
		})
	}
}

func TestCreationReloadAfterIncompleteListNeverRepeatsWrite(t *testing.T) {
	l := &createLoader{issues: []beads.Issue{{ID: "old"}}, id: "new-id"}
	m := navigationModel(l.issues)
	m.loader = l
	m, write := submitCreation(t, m, "")
	updated, _ := m.Update(write())
	m = updated.(model)
	updated, _ = m.Update(loadedMsg{issues: []beads.Issue{{ID: "old"}}, generation: m.watchGeneration})
	m = updated.(model)
	if !m.creationOpen || m.creationCreatedID != "new-id" || !strings.Contains(m.View(), "not in the refreshed list") {
		t.Fatalf("missing issue incorrectly closed form: %+v", m)
	}
	updated, reload := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(model)
	if reload == nil || l.writes != 1 {
		t.Fatal("known issue was rewritten instead of reloaded")
	}
	updated, _ = m.Update(loadedMsg{issues: l.issues, generation: m.watchGeneration})
	m = updated.(model)
	if m.creationOpen || m.selectedID() != "new-id" || l.writes != 1 {
		t.Fatalf("reload failed to reveal created issue: %+v", m)
	}
}

func TestCreationInvalidFormNeverWritesAndCanBeCorrected(t *testing.T) {
	l := &createLoader{id: "from-bd"}
	m := navigationModel(nil)
	m.loader = l
	m = creationRune(m, 'n')
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(model)
	if cmd != nil || l.writes != 0 || m.creation.errors[createTitle] == "" || !m.creationOpen {
		t.Fatal("blank title caused a write or did not mark the invalid field")
	}
	m = creationRune(m, 't')
	m = creationText(m, "Correct title")
	m = creationKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(model)
	if cmd == nil || l.writes != 0 || !m.creationPending {
		t.Fatal("corrected title did not schedule an asynchronous write")
	}
	updated, _ = m.Update(cmd())
	m = updated.(model)
	updated, _ = m.Update(loadedMsg{issues: l.issues, generation: m.watchGeneration})
	m = updated.(model)
	if l.writes != 1 || m.creationOpen || m.selectedID() != "from-bd" {
		t.Fatalf("corrected form did not create and select one issue: %+v", m)
	}
}
