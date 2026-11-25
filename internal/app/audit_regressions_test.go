package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
)

// These regressions exercise public keyboard/message routing rather than the
// individual write helpers: the failure is ownership between those helpers.
type pendingWriteLoader struct{ statusLoader }

func (*pendingWriteLoader) SetLabels(context.Context, string, string) error { return nil }
func (*pendingWriteLoader) Create(context.Context, beads.CreateRequest) (string, error) {
	return "new", nil
}
func (*pendingWriteLoader) Update(context.Context, string, *string, *string) error { return nil }
func (*pendingWriteLoader) PreviewDelete(context.Context, string) ([]string, error) {
	return nil, nil
}
func (*pendingWriteLoader) Delete(context.Context, string, []string) error { return nil }
func (*pendingWriteLoader) Show(_ context.Context, id string) (beads.Issue, error) {
	return beads.Issue{ID: id}, nil
}

func TestPendingStatusOwnsWritesButNotNavigation(t *testing.T) {
	for _, key := range []string{"n", "l", "D", "e", "c"} {
		t.Run(key, func(t *testing.T) {
			loader := &pendingWriteLoader{statusLoader{issues: []beads.Issue{{ID: "a", Title: "A", Status: "open"}, {ID: "b", Title: "B", Status: "open"}}}}
			m := navigationModel(loader.issues)
			m.loader = loader
			t.Setenv("EDITOR", "true")
			m, _ = pressStatus(m, "c")
			m, write := pressStatus(m, "i")
			m, command := pressStatus(m, key)
			if path := m.editPath; path != "" {
				t.Cleanup(func() { os.Remove(path) })
			}
			if command != nil || m.creationOpen || m.labelsOpen || m.deleteOpen || m.editing || m.statusArmed {
				t.Fatalf("%s opened another write while status pending", key)
			}
			m = navigate(m, "j")
			if m.selectedID() != "b" || !m.watchPaused {
				t.Fatal("pending status blocked navigation or resumed watch")
			}
			next, _ := m.Update(write())
			m = next.(model)
			m, _ = pressStatus(m, "l")
			if !m.labelsOpen || m.labelsID != "b" {
				t.Fatal("write controls did not become available after status completed")
			}
		})
	}
}

func TestSavedLabelsFinishWhenIssueLeavesFilter(t *testing.T) {
	loader := &labelLoader{issues: []beads.Issue{{ID: "a", Title: "A", Status: "open"}, {ID: "b", Title: "B", Status: "open"}}}
	m := navigationModel(loader.issues)
	m.loader = loader
	m.setFilter(filterOpenTrees)
	m, _ = labelRune(m, "l")
	m, _ = labelRune(m, "saved")
	m, write := labelKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	next, _ := m.Update(write())
	m = next.(model)
	loader.issues[0].Status = "closed"
	next, _ = m.Update(loadedMsg{issues: loader.issues, generation: m.watchGeneration})
	m = next.(model)
	if m.labelsOpen || m.labelsSavedID != "" || m.labelsReloadID != "" || m.labelsError != "" || loader.writes != 1 {
		t.Fatalf("saved labels remain trapped in recovery: %s", m.labelsError)
	}
	if m.filter != filterOpenTrees || m.selectedID() != "b" || !strings.Contains(m.feedback, "outside the current view") || !strings.Contains(m.feedback, "a") {
		t.Fatalf("hidden saved issue changed filter or lacked honest feedback: %s", m.feedback)
	}
}

func TestMarkedFocusDetailsFollowSelectedIdentity(t *testing.T) {
	for _, same := range []bool{false, true} {
		m := navigationModel([]beads.Issue{{ID: "a", Description: strings.Repeat("line\n\n", 80)}, {ID: "b", Description: strings.Repeat("line\n\n", 80)}})
		m.markedIDs = map[string]bool{"a": true}
		if !same {
			m = navigate(m, "j")
		}
		m.detailsScroll = 5
		m = navigate(m, "w")
		want := 0
		if same {
			want = 5
		}
		if m.selectedID() != "a" || m.detailsScroll != want {
			t.Fatalf("same=%v: selected=%s details=%d, want %d", same, m.selectedID(), m.detailsScroll, want)
		}
	}
}

func TestCompletedStatusDoesNotMaskLaterFeedback(t *testing.T) {
	for _, event := range []string{"watch failure", "navigation"} {
		t.Run(event, func(t *testing.T) {
			m := navigationModel([]beads.Issue{{ID: "a", Title: "A", Status: "open"}})
			m.statusMessage = "Status open saved for a."
			if event == "watch failure" {
				m.watchEnabled = true
				m.startLoad()
				next, _ := m.Update(loadedMsg{err: errors.New("audit connection lost"), generation: m.watchGeneration})
				m = next.(model)
				if !strings.Contains(m.View(), "audit connection lost") {
					t.Fatal("old status hides watch error")
				}
			} else {
				m = navigate(m, "p")
				if m.feedback == "" || !strings.Contains(m.View(), m.feedback) {
					t.Fatal("old status hides parent navigation feedback")
				}
			}
		})
	}
}

func TestMissingFocusedRootReportsRetainedFilter(t *testing.T) {
	m := navigationModel([]beads.Issue{{ID: "a", Status: "open"}, {ID: "b", Status: "open"}, {ID: "c", Status: "closed"}})
	m.setFilter(filterOpenTrees)
	m = navigate(m, "w")
	m.reconcileIssues([]beads.Issue{{ID: "b", Status: "open"}, {ID: "c", Status: "closed"}})
	if m.focusActive() || m.filter != filterOpenTrees || len(m.rows) != 1 || m.selectedID() != "b" || !strings.Contains(m.feedback, "showing open trees") {
		t.Fatalf("missing focus root misreports retained scope: %s", m.feedback)
	}
}
