package app

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
)

type labelProgram struct {
	model
	ready chan model
	keys  chan model
	saved chan model
	seen  bool
}

func (p labelProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := p.model.Update(msg)
	p.model = next.(model)
	if _, ok := msg.(loadedMsg); ok {
		if !p.seen {
			p.seen = true
			p.ready <- p.model
		} else if !p.labelsOpen && strings.Contains(p.feedback, "Labels updated for ") {
			select {
			case p.saved <- p.model:
			default:
			}
		}
	}
	if _, ok := msg.(tea.KeyMsg); ok {
		p.keys <- p.model
	}
	return p, cmd
}

func exerciseLabelProgram(t *testing.T, loader Loader, id string) model {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	ready := make(chan model, 1)
	keys := make(chan model, 1)
	saved := make(chan model, 1)
	done := make(chan tea.Model, 1)
	program := tea.NewProgram(labelProgram{model: legacyModel(ctx, loader), ready: ready, keys: keys, saved: saved}, tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	go func() {
		final, _ := program.Run()
		done <- final
	}()
	defer program.Kill()
	var initial model
	select {
	case initial = <-ready:
	case <-ctx.Done():
		t.Fatal("TUI initial issue load timed out")
	}
	for i := 0; initial.selectedID() != id && i < len(initial.rows); i++ {
		if _, err := writer.Write([]byte{'j'}); err != nil {
			t.Fatal(err)
		}
		select {
		case initial = <-keys:
		case <-ctx.Done():
			t.Fatal("TUI navigation to selected issue timed out")
		}
	}
	if initial.selectedID() != id {
		t.Fatalf("created issue %q was not in the TUI list", id)
	}
	for _, key := range []byte{'l', ',', ' ', 'n', 'e', 'w', '\r'} {
		if _, err := writer.Write([]byte{key}); err != nil {
			t.Fatal(err)
		}
		select {
		case state := <-keys:
			if key == 'l' && (!state.labelsOpen || state.labelsID != id) {
				t.Fatalf("terminal l did not open selected issue label editor: %+v", state)
			}
			if key == ' ' && state.labelsInput != "old, " {
				t.Fatalf("terminal space was not inserted as text: %q", state.labelsInput)
			}
		case <-ctx.Done():
			t.Fatal("TUI did not decode label input")
		}
	}
	select {
	case <-saved:
	case <-ctx.Done():
		t.Fatal("TUI label save did not refresh")
	}
	if _, err := writer.Write([]byte{'q'}); err != nil {
		t.Fatal(err)
	}
	var result model
	select {
	case final := <-done:
		result = final.(labelProgram).model
	case <-ctx.Done():
		t.Fatal("TUI did not quit after label save")
	}
	// Model copies share the render cache; inspect it only after Run has stopped.
	labels := result.selectedIssue().Labels
	if result.selectedID() != id || len(labels) != 2 || !slices.Contains(labels, "old") || !slices.Contains(labels, "new") ||
		!strings.Contains(strings.Join(result.detailContent(50), "\n"), "Labels: "+labelDisplay(labels)) {
		t.Fatalf("TUI lost selected issue or rendered labels: id=%q labels=%v", result.selectedID(), labels)
	}
	return result
}

func TestProgramLabelsKeyboardAndSave(t *testing.T) {
	loader := &labelLoader{issues: []beads.Issue{{ID: "test", Labels: []string{"old"}}}}
	exerciseLabelProgram(t, loader, "test")
	if loader.writes != 1 || len(loader.issues[0].Labels) != 2 {
		t.Fatalf("terminal save did not write labels: %+v", loader)
	}
}

// Opt-in: point to an initialized, disposable Beads project under /tmp.
func TestRealBDLabelsProgram(t *testing.T) {
	dir := os.Getenv("BDV_TEST_ISOLATED_BEADS_PROJECT")
	if dir == "" {
		t.Skip("set BDV_TEST_ISOLATED_BEADS_PROJECT to an initialized disposable project")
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
	id, err := client.Create(ctx, beads.CreateRequest{Title: "bdv labels TUI smoke", Labels: []string{"old"}})
	if err != nil {
		t.Fatal(err)
	}
	exerciseLabelProgram(t, client, id)
	issue, err := client.Show(ctx, id)
	if err != nil || len(issue.Labels) != 2 || !slices.Contains(issue.Labels, "old") || !slices.Contains(issue.Labels, "new") {
		t.Fatalf("actual bd did not persist editor labels: %+v %v", issue, err)
	}
}
