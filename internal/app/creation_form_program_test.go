package app

import (
	"context"
	"fmt"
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

func TestProgramCreationKeyboard(t *testing.T) {
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	ready := make(chan struct{})
	keys := make(chan string, 1)
	states := make(chan model, 1)
	done := make(chan tea.Model, 1)
	program := tea.NewProgram(navigationProgram{
		model: legacyModel(context.Background(), loaderFunc(func(context.Context) ([]beads.Issue, error) {
			return []beads.Issue{{ID: "existing"}}, nil
		})), loaded: ready, keys: keys, states: states,
	}, tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	go func() {
		result, _ := program.Run()
		done <- result
	}()
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("program did not load")
	}
	// Exercise the terminal decoder as well as the form: Ctrl+O inserts a
	// Markdown newline, whereas Enter leaves the focused field first.
	for _, key := range []byte{'n', 't', 'H', 'i', ' ', 'Y', '\r', 'd', 'a', 15, 'b', '\r', '\r', 27, 'q'} {
		if _, err := writer.Write([]byte{key}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-keys:
		case <-time.After(2 * time.Second):
			t.Fatalf("program did not decode byte %d", key)
		}
		select {
		case state := <-states:
			if key == 15 && state.creation.values[createDescription] != "a\n" {
				t.Fatalf("terminal Ctrl+O did not insert newline: %q", state.creation.values[createDescription])
			}
			if key == ' ' && state.creation.values[createTitle] != "Hi " {
				t.Fatalf("terminal space did not reach creation field: %q", state.creation.values[createTitle])
			}
			if key == 27 && state.creationOpen {
				t.Fatal("unfocused Esc did not cancel")
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("program did not process byte %d", key)
		}
	}
	select {
	case result := <-done:
		state := result.(navigationProgram).model
		if state.creation.values[createTitle] != "Hi Y" || state.creation.values[createDescription] != "a\nb" || state.creationOpen || !state.quitting {
			t.Fatalf("real TUI input did not complete the interaction: %+v", state.creation)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("program did not quit")
	}
}

type realCreationProgram struct {
	model
	ready   chan struct{}
	keys    chan struct{}
	created chan model
	started bool
}

func (p realCreationProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := p.model.Update(msg)
	p.model = next.(model)
	if _, ok := msg.(loadedMsg); ok {
		if !p.started {
			p.started = true
			close(p.ready)
		} else if !p.creationOpen && strings.Contains(p.feedback, " created.") {
			select {
			case p.created <- p.model:
			default:
			}
		}
	}
	if _, ok := msg.(tea.KeyMsg); ok {
		p.keys <- struct{}{}
	}
	return p, cmd
}

// Opt-in against a disposable initialized bd project, not the checkout's
// Beads store. This drives Bubble Tea's terminal decoder and the real CLI.
func TestRealBDCreationProgram(t *testing.T) {
	dir := os.Getenv("BDV_TEST_ISOLATED_BEADS_PROJECT")
	if dir == "" {
		t.Skip("set BDV_TEST_ISOLATED_BEADS_PROJECT to a disposable initialized bd project")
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
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	ready := make(chan struct{})
	keys := make(chan struct{}, 1)
	created := make(chan model, 1)
	done := make(chan tea.Model, 1)
	program := tea.NewProgram(realCreationProgram{
		model: newModel(ctx, beads.NewClient(dir)), ready: ready, keys: keys, created: created,
	}, tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	go func() {
		final, _ := program.Run()
		done <- final
	}()
	defer program.Kill()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("real bd initial load timed out")
	}
	title := fmt.Sprintf("bdv tui smoke %d", time.Now().UnixNano())
	for _, key := range append(append([]byte{'n', 't'}, []byte(title)...), '\r', '\r', '\r') {
		if _, err := writer.Write([]byte{key}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-keys:
		case <-ctx.Done():
			t.Fatal("real bd terminal input stalled")
		}
	}
	var selected model
	select {
	case selected = <-created:
	case <-ctx.Done():
		t.Fatal("real bd creation did not reconcile")
	}
	issue, err := beads.NewClient(dir).Show(ctx, selected.selectedID())
	if err != nil || issue.Title != title || selected.creationOpen || selected.selectedID() == "" {
		t.Fatalf("created issue not selected and persisted: %+v, %v", issue, err)
	}
	issues, err := beads.NewClient(dir).Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, item := range issues {
		if item.Title == title {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("repeated Enter created %d issues", count)
	}
	if _, err := writer.Write([]byte{'q'}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("terminal did not quit after creation")
	}
}
