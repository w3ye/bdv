package app

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
)

type statusLoader struct {
	issues      []beads.Issue
	writes      []string
	failure     error
	loadFailure error
}

func (l *statusLoader) Load(context.Context) ([]beads.Issue, error) {
	if l.loadFailure != nil {
		return nil, l.loadFailure
	}
	return append([]beads.Issue(nil), l.issues...), nil
}

func (l *statusLoader) SetStatus(_ context.Context, id, status string) (beads.Issue, error) {
	l.writes = append(l.writes, id+":"+status)
	if l.failure != nil {
		return beads.Issue{}, l.failure
	}
	for i := range l.issues {
		if l.issues[i].ID == id {
			l.issues[i].Status = status
			return l.issues[i], nil
		}
	}
	return beads.Issue{}, errors.New("missing issue")
}

func statusKey(key string) tea.KeyMsg {
	if key == "esc" {
		return tea.KeyMsg{Type: tea.KeyEsc}
	}
	if key == "ctrl+c" {
		return tea.KeyMsg{Type: tea.KeyCtrlC}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
}

func readyStatusModel(l *statusLoader) model {
	m := legacyModel(context.Background(), l)
	updated, _ := m.Update(m.load()())
	return updated.(model)
}

func pressStatus(m model, key string) (model, tea.Cmd) {
	updated, cmd := m.Update(statusKey(key))
	return updated.(model), cmd
}

func TestStatusChordChoiceAndReadback(t *testing.T) {
	for _, tt := range []struct{ key, want string }{{"c", "closed"}, {"o", "open"}, {"i", "in_progress"}, {"b", "blocked"}} {
		t.Run(tt.want, func(t *testing.T) {
			l := &statusLoader{issues: []beads.Issue{{ID: "a", Title: "Alpha", Status: "open"}, {ID: "b", Title: "Beta", Status: "open"}}}
			m := readyStatusModel(l)
			m, timer := pressStatus(m, "c")
			if timer == nil || !strings.Contains(m.View(), "c closed") || !strings.Contains(m.View(), "1s") {
				t.Fatalf("chord choices/countdown missing: %q", m.View())
			}
			m, write := pressStatus(m, tt.key)
			if write == nil || len(l.writes) != 0 || !m.statusPending {
				t.Fatal("status write must run asynchronously")
			}
			m, _ = pressStatus(m, "c")
			if !m.statusPending || len(l.writes) != 0 {
				t.Fatal("pending write accepted another c")
			}
			m, _ = pressStatus(m, "j")
			if m.selectedID() != "b" {
				t.Fatal("navigation blocked while asynchronous write pending")
			}
			updated, refresh := m.Update(write())
			m = updated.(model)
			if len(l.writes) != 1 || l.writes[0] != "a:"+tt.want || m.selectedID() != "b" || refresh == nil {
				t.Fatalf("wrong ID, duplicate write or lost selection: writes=%v selection=%q", l.writes, m.selectedID())
			}
			// Refresh loads the stored value without replaying the write.
			batch := refresh().(tea.BatchMsg)
			for _, cmd := range batch {
				if msg, ok := cmd().(loadedMsg); ok {
					updated, _ = m.Update(msg)
					m = updated.(model)
				}
			}
			if m.issues[0].Status != tt.want || m.selectedID() != "b" || len(l.writes) != 1 || !strings.Contains(m.statusMessage, "saved") {
				t.Fatalf("refresh did not preserve readback and selection: %+v writes=%v", m, l.writes)
			}
			updated, _ = m.Update(timer())
			if updated.(model).selectedID() != "b" || len(l.writes) != 1 {
				t.Fatal("old timer affected completed chord")
			}
		})
	}
}

func TestStatusChordCancellationExpiryAndStaleTicks(t *testing.T) {
	l := &statusLoader{issues: []beads.Issue{{ID: "a", Status: "open"}}}
	for _, key := range []string{"esc", "x", "q"} {
		m := readyStatusModel(l)
		m, _ = pressStatus(m, "c")
		m, cmd := pressStatus(m, key)
		if m.statusArmed || cmd != nil || m.quitting || len(l.writes) != 0 {
			t.Fatalf("%q did not cancel without write", key)
		}
	}
	m := readyStatusModel(l)
	m, _ = pressStatus(m, "c")
	m.statusDeadline = time.Now().Add(-time.Millisecond)
	m, cmd := pressStatus(m, "i")
	if cmd != nil || m.statusArmed || len(l.writes) != 0 {
		t.Fatal("expired second key wrote before queued timeout arrived")
	}
	m, _ = pressStatus(m, "c")
	first := m.statusGeneration
	m, _ = pressStatus(m, "esc")
	m, _ = pressStatus(m, "c")
	updated, _ := m.Update(statusTickMsg{generation: first})
	m = updated.(model)
	if !m.statusArmed {
		t.Fatal("stale timer cancelled a newer chord")
	}
	updated, _ = m.Update(statusTickMsg{generation: m.statusGeneration})
	m = updated.(model)
	if m.statusArmed || len(l.writes) != 0 {
		t.Fatal("current timer did not expire chord")
	}
	m, tick := pressStatus(m, "c")
	start := time.Now()
	updated, _ = m.Update(tick())
	m = updated.(model)
	if m.statusArmed || len(l.writes) != 0 || time.Since(start) < 900*time.Millisecond {
		t.Fatal("one-second timer did not cancel chord without writing")
	}
	m, _ = pressStatus(m, "c")
	m, quit := pressStatus(m, "ctrl+c")
	if !m.quitting || quit == nil || m.View() != "" {
		t.Fatal("ctrl+c must quit while chord is armed")
	}
}

func TestStatusChordReadbackRetainsRevealedTree(t *testing.T) {
	l := &statusLoader{issues: []beads.Issue{{ID: "root", Status: "closed"}, {ID: "child", Parent: "root", Status: "open"}}}
	m := readyStatusModel(l)
	m.setFilter(filterOpen)
	m = navigate(m, "P")
	if m.selectedID() != "root" {
		t.Fatal("reveal did not select filtered-out root")
	}
	m = navigate(m, "j")
	m, _ = pressStatus(m, "c")
	m, write := pressStatus(m, "c")
	if write == nil {
		t.Fatal("revealed child did not accept status edit")
	}
	next, refresh := m.Update(write())
	m = next.(model)
	if refresh == nil {
		t.Fatal("status edit did not request readback")
	}
	for _, cmd := range refresh().(tea.BatchMsg) {
		if msg, ok := cmd().(loadedMsg); ok {
			next, _ = m.Update(msg)
			m = next.(model)
		}
	}
	assertFilterIDs(t, m.rows, "root", "child")
	if m.treeRootID != "root" || m.filter != filterOpen || m.selectedID() != "child" || m.selectedIssue().Status != "closed" || !strings.Contains(m.View(), "closed") || len(l.writes) != 1 || l.writes[0] != "child:closed" {
		t.Fatal("status readback lost reveal, selection, or updated Details")
	}
}

func TestStatusChordModalIsolationAndFailure(t *testing.T) {
	l := &statusLoader{issues: []beads.Issue{{ID: "a", Status: "open"}}, failure: errors.New("bd denied write because this issue has an unresolved dependency and must be inspected")}
	for _, modal := range []string{"search", "creation", "labels", "metadata", "editing"} {
		m := readyStatusModel(l)
		switch modal {
		case "search":
			m.searching = true
		case "creation":
			m.creationOpen = true
			m.creation = newCreationForm()
		case "labels":
			m.labelsOpen = true
		case "metadata":
			m.metadataOpen = true
		case "editing":
			m.editing = true
		}
		m, _ = pressStatus(m, "c")
		if m.statusArmed || len(l.writes) != 0 {
			t.Fatalf("status chord leaked into %s", modal)
		}
	}
	m := readyStatusModel(l)
	m, _ = pressStatus(m, "c")
	m, cmd := pressStatus(m, "b")
	updated, refresh := m.Update(cmd())
	m = updated.(model)
	if refresh == nil || m.issues[0].Status != "open" || !strings.Contains(m.View(), "bd denied write") || !strings.Contains(m.View(), "inspect") {
		t.Fatalf("write failure changed data or concealed recovery guidance: %q", m.View())
	}
}

func TestStatusChordRetiresWatchAndPreservesFailedRefresh(t *testing.T) {
	l := &statusLoader{issues: []beads.Issue{{ID: "a", Status: "open"}}}
	m := readyStatusModel(l)
	m.focusRootID = "a"
	m.rebuildRows()
	m.watchEnabled = true
	m.scheduleWatch()
	oldGeneration, oldTickID := m.watchGeneration, m.watchTickID
	m, _ = pressStatus(m, "c")
	m, write := pressStatus(m, "b")
	if !m.watchPaused {
		t.Fatal("status update did not pause focused watch")
	}
	updated, cmd := m.Update(watchTickMsg{generation: oldGeneration, id: oldTickID})
	m = updated.(model)
	if cmd != nil || m.watchGeneration == oldGeneration {
		t.Fatal("old watch timer started a load during status write")
	}
	updated, _ = m.Update(loadedMsg{generation: oldGeneration, issues: []beads.Issue{{ID: "a", Status: "closed"}}})
	m = updated.(model)
	if m.issues[0].Status != "open" {
		t.Fatal("stale watcher overwrote issue during status write")
	}
	updated, _ = m.Update(write())
	m = updated.(model)
	if m.issues[0].Status != "blocked" || m.selectedID() != "a" {
		t.Fatal("successful readback not reflected in focused view")
	}
	updated, _ = m.Update(loadedMsg{generation: oldGeneration, issues: []beads.Issue{{ID: "a", Status: "open"}}})
	m = updated.(model)
	if m.issues[0].Status != "blocked" {
		t.Fatal("old watch result replaced updated status")
	}
	updated, _ = m.Update(loadedMsg{generation: m.watchGeneration, err: errors.New("reload unavailable")})
	m = updated.(model)
	if m.issues[0].Status != "blocked" || !strings.Contains(m.View(), "reload unavailable") || !strings.Contains(m.View(), "don't repeat") {
		t.Fatalf("failed refresh obscured saved status or recovery advice: %q", m.View())
	}
}

// Use a fresh project under /tmp for a real terminal/CLI round trip.
func TestRealBDStatusChordProgram(t *testing.T) {
	dir := os.Getenv("BDV_TEST_ISOLATED_BEADS_PROJECT")
	if dir == "" {
		t.Skip("set BDV_TEST_ISOLATED_BEADS_PROJECT to a disposable initialized project")
	}
	if _, err := exec.LookPath("bd"); err != nil {
		t.Skip("bd is not installed")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	systemTemp, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(resolved, temp+string(os.PathSeparator)) && !strings.HasPrefix(resolved, systemTemp+string(os.PathSeparator)) {
		t.Fatal("real bd smoke requires a disposable project under a temporary directory")
	}
	client := beads.NewClient(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id, err := client.Create(ctx, beads.CreateRequest{Title: "bdv status chord TUI smoke"})
	if err != nil {
		t.Fatal(err)
	}
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	ready := make(chan model, 1)
	keys := make(chan model, 1)
	saved := make(chan model, 1)
	done := make(chan error, 1)
	program := tea.NewProgram(statusProgram{model: newModel(ctx, client), ready: ready, keys: keys, saved: saved, target: id}, tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	go func() {
		_, runErr := program.Run()
		done <- runErr
	}()
	defer program.Kill()
	await := func(ch <-chan model) model {
		t.Helper()
		select {
		case state := <-ch:
			return state
		case <-ctx.Done():
			t.Fatal("status chord TUI timed out")
			return model{}
		}
	}
	send := func(key byte) model {
		t.Helper()
		if _, err := writer.Write([]byte{key}); err != nil {
			t.Fatal(err)
		}
		return await(keys)
	}
	state := await(ready)
	// This smoke verifies status persistence and retained selection. The default
	// open-root filter correctly hides a standalone issue once it becomes blocked.
	// Select all through the real keyboard path so that selection remains eligible.
	send('f')
	state = send('a')
	if state.filter != filterAll {
		t.Fatal("terminal f a did not select the all-issues view")
	}
	for i := 0; state.selectedID() != id && i < len(state.rows); i++ {
		state = send('j')
	}
	if state.selectedID() != id {
		t.Fatalf("new issue %q not selectable", id)
	}
	state = send('c')
	if !state.statusArmed || !strings.Contains(state.View(), "b blocked") {
		t.Fatal("terminal c did not arm visible choices")
	}
	state = send('b')
	if !state.statusPending || state.statusID != id {
		t.Fatal("terminal b did not submit selected issue")
	}
	state = await(saved)
	if state.selectedID() != id || state.selectedIssue().Status != "blocked" {
		t.Fatalf("TUI did not reconcile persisted status: id=%q status=%q", state.selectedID(), state.selectedIssue().Status)
	}
	stored, err := client.Show(ctx, id)
	if err != nil || stored.Status != "blocked" {
		t.Fatalf("bd did not persist blocked status: %+v %v", stored, err)
	}
	send('q')
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("status chord TUI did not quit")
	}
}

type statusProgram struct {
	model
	ready, keys, saved chan model
	target             string
}

func (p statusProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := p.model.Update(msg)
	p.model = next.(model)
	switch msg.(type) {
	case loadedMsg:
		if !p.model.hasLoaded {
			break
		}
		if p.model.statusReloadID == "" && p.model.selectedID() == p.target && p.model.selectedIssue().Status == "blocked" {
			select {
			case p.saved <- p.model:
			default:
			}
		} else if !p.model.statusPending && p.model.statusMessage == "" {
			select {
			case p.ready <- p.model:
			default:
			}
		}
	case tea.KeyMsg:
		p.keys <- p.model
	}
	return p, cmd
}
