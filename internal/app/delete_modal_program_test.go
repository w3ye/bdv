package app

import (
	"context"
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

type realDeleteProgram struct {
	model
	ready     chan struct{}
	keys      chan model
	deleted   chan model
	previewed chan model
	started   bool
}

func (p realDeleteProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := p.model.Update(msg)
	p.model = next.(model)
	if _, ok := msg.(loadedMsg); ok {
		if !p.started {
			p.started = true
			close(p.ready)
		} else if !p.deleteOpen && strings.Contains(p.feedback, " deleted;") {
			select {
			case p.deleted <- p.model:
			default:
			}
		}
	}
	if preview, ok := msg.(deletePreviewMsg); ok && p.deleteOpen && preview.generation == p.deleteGeneration {
		select {
		case p.previewed <- p.model:
		default:
		}
	}
	if _, ok := msg.(tea.KeyMsg); ok {
		p.keys <- p.model
	}
	return p, cmd
}

// Opt-in: terminal keyboard decoding and actual non-cascading bd deletion in
// an initialized, disposable project, never the current checkout.
func TestRealBDDeletionProgram(t *testing.T) {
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
		t.Fatal("real deletion smoke requires a disposable project under a temporary directory")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	client := beads.NewClient(dir)
	parent, err := client.Create(ctx, beads.CreateRequest{Title: "TUI deletion parent"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := client.Create(ctx, beads.CreateRequest{Title: "TUI retained child", Parent: parent})
	if err != nil {
		t.Fatal(err)
	}
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	ready, keys, deleted, previewed := make(chan struct{}), make(chan model, 1), make(chan model, 1), make(chan model, 1)
	program := tea.NewProgram(realDeleteProgram{model: newModel(ctx, client), ready: ready, keys: keys, deleted: deleted, previewed: previewed}, tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	finished := make(chan struct{})
	go func() { program.Run(); close(finished) }()
	defer program.Kill()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("initial load stalled")
	}
	press := func(key byte) model {
		t.Helper()
		if _, err := writer.Write([]byte{key}); err != nil {
			t.Fatal(err)
		}
		select {
		case m := <-keys:
			return m
		case <-ctx.Done():
			t.Fatal("keyboard stalled")
			return model{}
		}
	}
	m := press('g')
	m = press('g')
	for i := 0; m.selectedID() != parent && i < 100; i++ {
		m = press('j')
	}
	if m.selectedID() != parent {
		t.Fatalf("new parent not found in issue tree: %q", parent)
	}
	m = press('D')
	if !m.deleteOpen {
		t.Fatal("D did not open delete modal")
	}
	m = press(27)
	if m.deleteOpen {
		t.Fatal("Esc failed to cancel")
	}
	if _, err := client.Show(ctx, parent); err != nil {
		t.Fatalf("cancel deleted parent: %v", err)
	}
	m = press('D')
	select {
	case m = <-previewed:
	case <-ctx.Done():
		t.Fatal("impact preview stalled")
	}
	if m.deletePending || !strings.Contains(m.View(), child) {
		t.Fatalf("fresh linked impact not displayed: target=%q preview=%+v error=%q view=%s", m.deleteID, m.deletePreview, m.deleteError, m.View())
	}
	for _, key := range append(append([]byte(parent), '\r'), append([]byte("ORPHAN"), '\r')...) {
		m = press(key)
	}
	select {
	case m = <-deleted:
	case <-ctx.Done():
		t.Fatal("real bd deletion did not reconcile")
	}
	if m.deleteOpen || m.selectedID() != child {
		t.Fatalf("retained child not selected: %q", m.selectedID())
	}
	if _, err := client.Show(ctx, parent); err == nil {
		t.Fatal("parent still exists")
	}
	issue, err := client.Show(ctx, child)
	if err != nil || issue.Parent != "" {
		t.Fatalf("child did not survive as orphan: %+v, %v", issue, err)
	}
	press('q')
	select {
	case <-finished:
	case <-ctx.Done():
		t.Fatal("terminal did not exit")
	}
}
