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

type labelLoader struct {
	issues []beads.Issue
	writes int
	err    error
}

func (l *labelLoader) Load(context.Context) ([]beads.Issue, error) { return l.issues, nil }

func (l *labelLoader) SetLabels(_ context.Context, id, input string) error {
	l.writes++
	if l.err != nil {
		return l.err
	}
	if input != "" {
		for _, part := range strings.Split(input, ",") {
			if strings.TrimSpace(part) == "" {
				return errors.New("invalid comma-separated labels: empty label")
			}
		}
	}
	for i := range l.issues {
		if l.issues[i].ID == id {
			l.issues[i].Labels = []string{}
			if strings.TrimSpace(input) != "" {
				for _, part := range strings.Split(input, ",") {
					l.issues[i].Labels = append(l.issues[i].Labels, strings.TrimSpace(part))
				}
			}
			return nil
		}
	}
	return errors.New("issue missing")
}

func labelKey(m model, key tea.KeyMsg) (model, tea.Cmd) {
	updated, cmd := m.Update(key)
	return updated.(model), cmd
}

func labelRune(m model, text string) (model, tea.Cmd) {
	return labelKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)})
}

func TestLabelsReplaceAddRemoveClearAndCancel(t *testing.T) {
	for _, tc := range []struct {
		name, initial, draft string
		want                 []string
	}{
		{"add", "alpha", "alpha, beta", []string{"alpha", "beta"}},
		{"replace", "alpha, beta", "fresh, labels", []string{"fresh", "labels"}},
		{"remove", "alpha, beta", "beta", []string{"beta"}},
		{"clear", "alpha, beta", "", []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loader := &labelLoader{issues: []beads.Issue{{ID: "a", Labels: strings.Split(tc.initial, ", ")}, {ID: "b"}}}
			m := navigationModel(loader.issues)
			m.loader = loader
			m, _ = labelRune(m, "l")
			if !m.labelsOpen || m.labelsInput != tc.initial || !strings.Contains(m.View(), "EDIT LABELS") || !strings.Contains(m.View(), "LABELS ·") {
				t.Fatalf("editor was not prefilled or rendered: %+v", m)
			}
			m, _ = labelKey(m, tea.KeyMsg{Type: tea.KeyCtrlA})
			for range []rune(tc.initial) {
				m, _ = labelKey(m, tea.KeyMsg{Type: tea.KeyDelete})
			}
			m, _ = labelRune(m, tc.draft)
			if m.labelsInput != tc.draft {
				t.Fatalf("draft edit did not replace input: %q", m.labelsInput)
			}
			m, write := labelKey(m, tea.KeyMsg{Type: tea.KeyEnter})
			if write == nil || !m.labelsPending || loader.writes != 0 {
				t.Fatal("Enter did not schedule asynchronous write")
			}
			m, _ = labelRune(m, "qjf/")
			m, _ = labelKey(m, tea.KeyMsg{Type: tea.KeyEsc})
			if m.quitting || !m.labelsPending || m.labelsInput != tc.draft || m.selectedID() != "a" {
				t.Fatal("global keys or Esc leaked during pending write")
			}
			updated, refresh := m.Update(write())
			m = updated.(model)
			if !m.labelsOpen || m.labelsSavedID != "a" || refresh == nil || loader.writes != 1 {
				t.Fatal("successful write did not schedule ID-anchored refresh")
			}
			updated, _ = m.Update(loadedMsg{issues: loader.issues, generation: m.watchGeneration})
			m = updated.(model)
			if m.labelsOpen || m.selectedID() != "a" || !reflect.DeepEqual(m.selectedIssue().Labels, tc.want) || !strings.Contains(strings.Join(m.detailContent(42), "\n"), "Labels: "+labelDisplay(tc.want)) {
				t.Fatalf("labels or selection were not refreshed: %+v", m)
			}
			m, _ = labelRune(m, "m")
			if !m.metadataOpen || !strings.Contains(m.View(), "Labels: "+labelDisplay(tc.want)) {
				t.Fatalf("metadata did not reflect refreshed labels: %q", m.View())
			}
		})
	}
	loader := &labelLoader{issues: []beads.Issue{{ID: "a", Labels: []string{"original"}}}}
	m := navigationModel(loader.issues)
	m.loader = loader
	m, _ = labelRune(m, "l")
	m, _ = labelRune(m, "not saved")
	m, _ = labelKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.labelsOpen || loader.writes != 0 || !reflect.DeepEqual(loader.issues[0].Labels, []string{"original"}) {
		t.Fatal("Esc changed labels instead of cancelling")
	}
}

func TestLabelsErrorKeepsDraftAndBlocksGlobalKeys(t *testing.T) {
	loader := &labelLoader{issues: []beads.Issue{{ID: "a", Labels: []string{"old"}}, {ID: "b"}}}
	m := navigationModel(loader.issues)
	m.loader = loader
	m, _ = labelRune(m, "l")
	m, _ = labelRune(m, ",,")
	m, write := labelKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	updated, _ := m.Update(write())
	m = updated.(model)
	if !m.labelsOpen || m.labelsPending || !strings.Contains(m.View(), "empty label") || m.labelsInput != "old,," || loader.writes != 1 {
		t.Fatalf("validation error discarded draft or issued wrong write: %+v", m)
	}
	m, _ = labelRune(m, "qj/nfmr")
	if m.quitting || m.selectedID() != "a" || m.searching || m.metadataOpen || m.creationOpen || m.focusRootID != "" || m.labelsInput != "old,,qj/nfmr" {
		t.Fatalf("normal-mode keys escaped modal: %+v", m)
	}
	m, _ = labelKey(m, tea.KeyMsg{Type: tea.KeyCtrlA})
	for range []rune(m.labelsInput) {
		m, _ = labelKey(m, tea.KeyMsg{Type: tea.KeyDelete})
	}
	m, _ = labelRune(m, "correct")
	loader.err = errors.New("bd unavailable")
	m, write = labelKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	updated, _ = m.Update(write())
	m = updated.(model)
	if !m.labelsOpen || m.labelsInput != "correct" || !strings.Contains(m.View(), "bd unavailable") || m.watchPaused {
		t.Fatalf("write failure lost draft or kept watch paused: %+v", m)
	}
}

func TestLabelsWatchAndFocusPreserveDraftAndIgnoreStaleLoad(t *testing.T) {
	loader := &labelLoader{issues: []beads.Issue{{ID: "parent"}, {ID: "child", Parent: "parent", Labels: []string{"old"}}, {ID: "other"}}}
	m := navigationModel(loader.issues)
	m.loader = loader
	m = navigate(m, "j")
	m = navigate(m, "w")
	m = navigate(m, "W")
	m = navigate(m, "j")
	m, _ = labelRune(m, "l")
	m, _ = labelRune(m, ", draft")
	m, watch := nextWatchLoad(t, m)
	oldGeneration := m.watchGeneration
	loader.issues = []beads.Issue{{ID: "other"}, {ID: "child", Parent: "parent", Labels: []string{"external"}}, {ID: "new", Parent: "parent"}, {ID: "parent"}}
	updated, _ := m.Update(watch())
	m = updated.(model)
	if m.labelsInput != "old, draft" || m.selectedID() != "child" || m.focusRootID != "parent" || len(m.rows) != 3 || m.selectedIssue().Labels[0] != "external" {
		t.Fatalf("watch update overwrote draft or focus: %+v", m)
	}
	m, _ = labelRune(m, "f/qj")
	if m.focusRootID != "parent" || m.quitting || m.selectedID() != "child" || m.labelsInput != "old, draftf/qj" {
		t.Fatal("focus/navigation shortcuts acted through modal")
	}
	m, write := labelKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.watchPaused {
		t.Fatal("watch did not pause for write")
	}
	updated, _ = m.Update(loadedMsg{issues: []beads.Issue{{ID: "child", Labels: []string{"stale"}}}, generation: oldGeneration})
	m = updated.(model)
	if m.selectedIssue().Labels[0] != "external" {
		t.Fatal("pre-write watch replaced current list")
	}
	updated, _ = m.Update(write())
	m = updated.(model)
	updated, _ = m.Update(loadedMsg{issues: loader.issues, generation: m.watchGeneration})
	m = updated.(model)
	if m.labelsOpen || m.selectedID() != "child" || m.focusRootID != "parent" || m.selectedIssue().Labels[0] != "old" || !strings.Contains(strings.Join(m.detailContent(50), "\n"), "Labels: old, draftf/qj") {
		t.Fatalf("post-write reload failed to reconcile by ID: %+v", m)
	}
	updated, _ = m.Update(loadedMsg{issues: []beads.Issue{{ID: "child", Labels: []string{"stale"}}}, generation: oldGeneration})
	if updated.(model).selectedIssue().Labels[0] != "old" {
		t.Fatal("late stale load overwrote saved labels")
	}
}

func TestLabelsSuccessfulWriteReloadFailureRetriesOnlyReload(t *testing.T) {
	loader := &labelLoader{issues: []beads.Issue{{ID: "a", Labels: []string{"old"}}}}
	m := navigationModel(loader.issues)
	m.loader = loader
	m, _ = labelRune(m, "l")
	m, _ = labelRune(m, ", new")
	m, write := labelKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	updated, _ := m.Update(write())
	m = updated.(model)
	updated, _ = m.Update(loadedMsg{err: errors.New("offline"), generation: m.watchGeneration})
	m = updated.(model)
	if !m.labelsOpen || m.labelsSavedID != "a" || !strings.Contains(ansi.Strip(m.View()), "offline") {
		t.Fatal("reload failure lost saved ID or editor")
	}
	m, retry := labelKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if retry == nil || loader.writes != 1 {
		t.Fatal("reload failure repeated label write")
	}
	updated, _ = m.Update(loadedMsg{issues: loader.issues, generation: m.watchGeneration})
	m = updated.(model)
	if m.labelsOpen || loader.writes != 1 || m.selectedID() != "a" {
		t.Fatal("reload retry did not close with selected ID")
	}
}

func TestLabelsReloadRetainsSelectionWhenExternalChangeMovesIssueOutOfFocus(t *testing.T) {
	for _, marked := range []bool{false, true} {
		loader := &labelLoader{issues: []beads.Issue{{ID: "parent"}, {ID: "child", Parent: "parent", Labels: []string{"old"}}}}
		m := navigationModel(loader.issues)
		m.loader = loader
		if marked {
			m = markCursor(m)
		}
		m = navigate(m, "w")
		m = navigate(m, "j")
		m, _ = labelRune(m, "l")
		m, _ = labelRune(m, ", new")
		m, write := labelKey(m, tea.KeyMsg{Type: tea.KeyEnter})
		updated, _ := m.Update(write())
		m = updated.(model)
		loader.issues[1].Parent = ""
		updated, _ = m.Update(loadedMsg{issues: loader.issues, generation: m.watchGeneration})
		m = updated.(model)
		if m.labelsOpen || m.focusActive() != marked || m.selectedID() != "child" || !reflect.DeepEqual(m.selectedIssue().Labels, []string{"old", "new"}) {
			t.Fatalf("moved issue lost selection or labels after refresh: selected=%q focus=%q labels=%v", m.selectedID(), m.focusRootID, m.selectedIssue().Labels)
		}
		if marked {
			assertMarked(t, m, "parent", "child")
			assertFilterIDs(t, m.rows, "child", "parent")
		}
	}
}
