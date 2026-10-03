package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type modalLoader struct {
	show func(context.Context, string) (beads.Issue, error)
}

func (l modalLoader) Load(context.Context) ([]beads.Issue, error) { return nil, nil }
func (l modalLoader) Show(ctx context.Context, id string) (beads.Issue, error) {
	return l.show(ctx, id)
}

func modalModel(issues []beads.Issue, loader Loader) model {
	m := legacyModel(context.Background(), loader)
	updated, _ := m.Update(loadedMsg{issues: issues})
	return updated.(model)
}

func modalKey(m model, key tea.KeyMsg) (model, tea.Cmd) {
	updated, cmd := m.Update(key)
	return updated.(model), cmd
}

func TestMetadataModalIsExclusiveAndRestoresUnderlyingView(t *testing.T) {
	issues := []beads.Issue{{ID: "a", Title: "First", Description: strings.Repeat("many details\n", 60)}, {ID: "b", Title: "Second"}}
	m := modalModel(issues, loaderFunc(nil))
	m.width, m.height = 90, 12
	m = navigate(m, "d")
	originalDetails, originalID := m.detailsScroll, m.selectedID()
	m = navigate(m, "m")
	if !m.metadataOpen || !strings.Contains(ansi.Strip(m.View()), "METADATA") {
		t.Fatal("m did not open visible modal")
	}
	for _, key := range []string{"q", "r", "f", "e", "@", "/", "n", "N", "G", "g"} {
		var cmd tea.Cmd
		m, cmd = modalKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		if cmd != nil || m.quitting || m.searching || m.editing || m.focusRootID != "" || m.pendingReload || !m.metadataOpen {
			t.Fatalf("background key %q acted through flyover", key)
		}
	}
	m = navigate(m, "j")
	if m.metadataScroll != 1 || m.selectedID() != originalID || m.detailsScroll != originalDetails {
		t.Fatalf("overlay navigation leaked: metadata=%d details=%d selected=%s", m.metadataScroll, m.detailsScroll, m.selectedID())
	}
	updated, _ := m.Update(tea.MouseMsg{X: 2, Y: 4, Action: tea.MouseActionMotion})
	m = updated.(model)
	if m.selectedID() != originalID {
		t.Fatal("mouse hover selected another issue behind modal")
	}
	m, _ = modalKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.metadataOpen || m.detailsScroll != originalDetails || m.selectedID() != originalID || m.searching || m.focusRootID != "" {
		t.Fatal("Esc did not restore underlying state")
	}
	m = navigate(m, "m")
	m = navigate(m, "m")
	if m.metadataOpen {
		t.Fatal("m did not close modal")
	}
	m = navigate(m, "/")
	m = navigate(m, "m")
	if !m.searching || m.metadataOpen || m.searchInput != "m" {
		t.Fatal("m interrupted active search prompt")
	}
}

func TestMetadataModalScrollResizeAndMissingFields(t *testing.T) {
	issues := []beads.Issue{{ID: "one", Title: "No timestamps", Labels: []string{}, Dependencies: []beads.Edge{{IssueID: "one", DependsOnID: "parent", Type: "blocks"}}}}
	for i := range 25 {
		issues = append(issues, beads.Issue{ID: fmt.Sprintf("child-%d", i), Dependencies: []beads.Edge{{IssueID: fmt.Sprintf("child-%d", i), DependsOnID: "one", Type: "blocks"}}})
	}
	m := modalModel(issues, loaderFunc(nil))
	m.width, m.height = 68, 11
	m = navigate(m, "m")
	g := m.metadataGeometry()
	if g.rows < 1 || !strings.Contains(ansi.Strip(m.View()), "METADATA 1-") {
		t.Fatalf("missing scroll boundary: %s", m.View())
	}
	for range 100 {
		m = navigate(m, "d")
	}
	limit := len(m.metadataContent(g.contentWidth())) - g.rows
	if m.metadataScroll != limit || !strings.Contains(ansi.Strip(m.View()), "Started: Not available") {
		t.Fatalf("end not reachable: offset=%d want=%d", m.metadataScroll, limit)
	}
	m, _ = modalKey(m, tea.KeyMsg{Type: tea.KeyUp})
	if m.metadataScroll != limit-1 {
		t.Fatal("up arrow did not scroll one line")
	}
	m, _ = modalKey(m, tea.KeyMsg{Type: tea.KeyPgUp})
	if m.metadataScroll != limit-1-max(1, g.rows/2) {
		t.Fatal("page up did not scroll half a viewport")
	}
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 110, Height: 40})
	m = updated.(model)
	g = m.metadataGeometry()
	if m.metadataScroll > max(0, len(m.metadataContent(g.contentWidth()))-g.rows) {
		t.Fatal("resize failed to clamp modal offset")
	}
	for _, width := range []int{110, 42, 12, 1} {
		updated, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 9})
		m = updated.(model)
		for _, line := range strings.Split(m.View(), "\n") {
			if ansi.StringWidth(line) != width {
				t.Fatalf("width %d produced line of %d cells: %q", width, ansi.StringWidth(line), line)
			}
		}
	}
}

func TestMetadataModalAsyncShowFailureAndStaleResults(t *testing.T) {
	started := make(chan string, 3)
	release := make(chan struct{})
	loader := modalLoader{show: func(ctx context.Context, id string) (beads.Issue, error) {
		started <- id
		<-release // Simulate a CLI response after context cancellation.
		return beads.Issue{ID: id, CreatedBy: "stale"}, nil
	}}
	m := modalModel([]beads.Issue{{ID: "a"}, {ID: "b"}}, loader)
	m = navigate(m, "m")
	first := m.metadataGeneration
	m, cmdA := modalKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	if cmdA != nil || m.metadataOpen {
		t.Fatal("modal did not close")
	}
	m = navigate(m, "j")
	m, cmdB := modalKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	if cmdB == nil || m.metadataID != "b" {
		t.Fatal("different issue did not start async Show")
	}
	msgB := make(chan tea.Msg, 1)
	go func() { msgB <- cmdB() }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("Show was not started")
	}
	updated, _ := m.Update(metadataMsg{id: "a", generation: first, issue: beads.Issue{ID: "a", CreatedBy: "wrong"}})
	m = updated.(model)
	if m.metadataShown != nil || !m.metadataPending {
		t.Fatal("closed modal Show result replaced current issue")
	}
	close(release)
	updated, _ = m.Update(<-msgB)
	m = updated.(model)
	if m.metadataShown == nil || m.metadataShown.CreatedBy != "stale" {
		t.Fatal("matching async Show result not displayed")
	}
	m = navigate(m, "m")
	updated, _ = m.Update(metadataMsg{id: "b", generation: m.metadataGeneration - 1, issue: beads.Issue{ID: "b"}})
	if updated.(model).metadataOpen {
		t.Fatal("stale response reopened closed modal")
	}
	m = modalModel([]beads.Issue{{ID: "a"}, {ID: "b", CreatedBy: "List b"}}, loader)
	m, cmdA = modalKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	if cmdA == nil {
		t.Fatal("opening a modal did not schedule Show")
	}
	oldGeneration := m.metadataGeneration
	m.loadPending = true
	updated, cmdB = m.Update(loadedMsg{issues: []beads.Issue{{ID: "b", CreatedBy: "List b"}}, generation: m.watchGeneration})
	m = updated.(model)
	if m.selectedID() != "b" || m.metadataID != "b" || cmdB == nil {
		t.Fatal("refresh did not retarget the flyover after selection changed")
	}
	updated, _ = m.Update(metadataMsg{id: "a", generation: oldGeneration, issue: beads.Issue{ID: "a", CreatedBy: "Old author"}})
	m = updated.(model)
	if m.metadataShown != nil || !strings.Contains(ansi.Strip(m.View()), "Created by: List b") {
		t.Fatal("old selection Show leaked into refreshed modal")
	}
	fail := modalLoader{show: func(context.Context, string) (beads.Issue, error) { return beads.Issue{}, errors.New("offline") }}
	m = modalModel([]beads.Issue{{ID: "a", CreatedBy: "List author"}}, fail)
	m, cmd := modalKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	if cmd == nil || m.metadataError != "" {
		t.Fatal("Show blocked UI instead of returning asynchronous command")
	}
	updated, _ = m.Update(cmd())
	if view := ansi.Strip(updated.View()); !strings.Contains(view, "Show unavailable: offline") || !strings.Contains(view, "Created by: List author") {
		t.Fatalf("Show failure lost list metadata: %s", view)
	}
}

func TestMetadataModalCtrlCQuits(t *testing.T) {
	m := modalModel([]beads.Issue{{ID: "a"}}, loaderFunc(nil))
	m = navigate(m, "m")
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if !updated.(model).quitting || cmd == nil {
		t.Fatal("Ctrl+C did not quit from modal")
	}
}
