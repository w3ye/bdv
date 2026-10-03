package app

import (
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
