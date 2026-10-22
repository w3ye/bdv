package app

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// navigationProgram closes its initial-load channel on every load. Intercept
// loads here so this workflow can also observe a completed asynchronous refresh.
type selectionProgram struct {
	navigationProgram
	loads chan model
}

func (p selectionProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(loadedMsg); ok {
		next, cmd := p.model.Update(msg)
		p.model = next.(model)
		p.loads <- p.model
		return p, cmd
	}
	next, cmd := p.navigationProgram.Update(msg)
	p.navigationProgram = next.(navigationProgram)
	return p, cmd
}

// Protect the terminal decoding/mode-transition boundary, rather than replaying
// the model's selection matrix: actual Space bytes must keep their owner across
// navigation, focus and search, including a narrow view and asynchronous reload.
func TestProgramMultiSelectionNarrowTerminal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	keys := make(chan string, 1)
	states := make(chan model, 1)
	loads := make(chan model, 1)
	issues := []beads.Issue{
		{ID: "a", Title: "First branch", Status: "open"},
		{ID: "a-child", Parent: "a", Status: "open"},
		{ID: "b", Title: "Second branch", Status: "open"},
		{ID: "b-child", Parent: "b", Status: "open"},
		{ID: "outside", Status: "open"},
	}
	m := newModel(ctx, loaderFunc(func(context.Context) ([]beads.Issue, error) {
		return slices.Clone(issues), nil
	}))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 48, Height: 18})
	program := tea.NewProgram(selectionProgram{
		navigationProgram: navigationProgram{model: next.(model), keys: keys, states: states},
		loads:             loads,
	}, tea.WithContext(ctx), tea.WithInput(input), tea.WithOutput(io.Discard),
		tea.WithoutRenderer(), tea.WithoutSignalHandler())
	done := make(chan error, 1)
	go func() {
		_, err := program.Run()
		done <- err
	}()
	defer program.Kill()
	waitState := func(ch <-chan model) model {
		t.Helper()
		select {
		case state := <-ch:
			return state
		case <-ctx.Done():
			t.Fatal("terminal workflow timed out waiting for state")
			return model{}
		}
	}
	send := func(key byte) model {
		t.Helper()
		if _, err := writer.Write([]byte{key}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-keys:
		case <-ctx.Done():
			t.Fatalf("terminal did not decode byte %d", key)
		}
		return waitState(states)
	}
	assertView := func(state model, selected string, ids ...string) {
		t.Helper()
		var got []string
		for _, row := range state.rows {
			got = append(got, row.Issue.ID)
		}
		if state.selectedID() != selected || !slices.Equal(got, ids) {
			t.Fatalf("cursor=%q rows=%v; want cursor=%q rows=%v", state.selectedID(), got, selected, ids)
		}
		view := ansi.Strip(state.View())
		if !strings.Contains(view, "▸ [x]") || !strings.Contains(view, "4 marked") {
			t.Fatalf("narrow view lost marked cursor or count: %s", view)
		}
		if state.focusActive() && !strings.Contains(view, "FOCUS 4 issues") {
			t.Fatalf("narrow view lost focus indicator: %s", view)
		}
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > 48 {
				t.Fatalf("narrow view exceeds 48 columns: %q", line)
			}
		}
	}
	waitState(loads)
	send('z') // Marking a collapsed parent must still include its child.
	assertMarked(t, send(' '), "a", "a-child")
	send('j')
	state := send(' ')
	assertMarked(t, state, "a", "a-child", "b", "b-child")
	assertView(state, "b", "a", "b", "b-child", "outside")
	state = send('w')
	// Focus entry selects the first projected row, not the previous cursor.
	assertView(state, "a", "a", "a-child", "b", "b-child")
	if !state.focusActive() {
		t.Fatal("w did not enter marked focus")
	}
	send('j') // a-child
	send('j') // b: collapse this branch in the independent focus scope.
	state = send('z')
	assertView(state, "b", "a", "a-child", "b")
	send('r')
	state = waitState(loads)
	assertView(state, "b", "a", "a-child", "b")
	assertMarked(t, state, "a", "a-child", "b", "b-child")
	send('/')
	state = send(' ')
	if state.searchInput != " " {
		t.Fatalf("search did not own literal Space: %q", state.searchInput)
	}
	assertMarked(t, state, "a", "a-child", "b", "b-child")
	send(27)
	state = send('w')
	if state.focusActive() {
		t.Fatal("second w did not exit focus")
	}
	assertView(state, "b", "a", "b", "b-child", "outside")
	assertMarked(t, state, "a", "a-child", "b", "b-child")
	send('q')
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("terminal program did not quit")
	}
}
