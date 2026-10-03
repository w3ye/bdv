package app

import (
	"context"
	"io"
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
		model: newModel(context.Background(), loaderFunc(func(context.Context) ([]beads.Issue, error) {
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
	for _, key := range []byte{'n', 't', 'H', 'i', '\r', 'd', 'a', 15, 'b', '\r', '\r', 27, 'q'} {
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
		if state.creation.values[createTitle] != "Hi" || state.creation.values[createDescription] != "a\nb" || state.creationOpen || !state.quitting {
			t.Fatalf("real TUI input did not complete the interaction: %+v", state.creation)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("program did not quit")
	}
}
