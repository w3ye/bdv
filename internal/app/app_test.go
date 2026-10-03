package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

type loaderFunc func(context.Context) ([]beads.Issue, error)

func (f loaderFunc) Load(ctx context.Context) ([]beads.Issue, error) { return f(ctx) }

// Completion must replace loading with the result, not conflate an error with
// an empty project. There is no lower-layer coverage for this UI contract.
func TestLoadStates(t *testing.T) {
	for _, tt := range []struct {
		name   string
		issues []beads.Issue
		err    error
		want   []string
	}{
		{name: "loaded", issues: []beads.Issue{{ID: "bdv-1", Title: "First"}, {ID: "bdv-2", Title: "Second"}}, want: []string{"Issues", "Details", "bdv-1", "First", "bdv-2"}},
		{name: "empty", want: []string{"No issues", "bd create"}},
		{name: "missing CLI", err: errors.New("bd executable not found"), want: []string{"Could not load issues:", "bd executable not", "Install", "PATH", "Press r to retry."}},
		{name: "missing project", err: errors.New("no beads project found"), want: []string{"Could not load issues:", "no beads project", "bd init", "Press r to retry."}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			m := newModel(context.Background(), loaderFunc(func(context.Context) ([]beads.Issue, error) {
				calls++
				return tt.issues, tt.err
			}))
			cmd := m.load()
			if calls != 0 {
				t.Fatal("creating a load command performed I/O")
			}
			if !strings.Contains(m.View(), "Loading") {
				t.Fatalf("initial view: %q", m.View())
			}
			updated, _ := m.Update(cmd())
			view := updated.View()
			for _, want := range tt.want {
				if !strings.Contains(view, want) {
					t.Errorf("view %q does not contain %q", view, want)
				}
			}
			if strings.Contains(view, "Loading") || calls != 1 {
				t.Fatalf("load did not complete once: calls=%d, view=%q", calls, view)
			}
		})
	}
}

// A slow CLI must not occupy the event loop: both resize and quit must remain
// usable while the command is pending.
func TestPendingLoadAllowsResizeAndQuit(t *testing.T) {
	for _, key := range []tea.KeyMsg{{Type: tea.KeyRunes, Runes: []rune{'q'}}, {Type: tea.KeyCtrlC}} {
		t.Run(key.String(), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			started := make(chan struct{})
			finished := make(chan tea.Msg, 1)
			m := newModel(ctx, loaderFunc(func(ctx context.Context) ([]beads.Issue, error) {
				close(started)
				<-ctx.Done()
				return nil, ctx.Err()
			}))
			go func() { finished <- m.load()() }()
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("load command did not start")
			}
			updated, _ := m.Update(tea.WindowSizeMsg{Width: 18, Height: 4})
			for _, line := range strings.Split(updated.View(), "\n") {
				if lipgloss.Width(line) > 18 {
					t.Fatalf("resized view overflows: %q", line)
				}
			}
			updated, quit := updated.Update(key)
			if quit == nil {
				t.Fatal("quit key did not return a command")
			}
			if _, ok := quit().(tea.QuitMsg); !ok {
				t.Fatal("quit key did not quit")
			}
			cancel()
			select {
			case result := <-finished:
				updated, _ = updated.Update(result)
				if updated.View() != "" {
					t.Fatal("late load completion restored UI after quitting")
				}
			case <-time.After(time.Second):
				t.Fatal("load command did not honor cancellation")
			}
		})
	}
}

func TestRetryAfterLoadError(t *testing.T) {
	calls := 0
	m := newModel(context.Background(), loaderFunc(func(context.Context) ([]beads.Issue, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("temporary failure")
		}
		return make([]beads.Issue, 1), nil
	}))
	updated, _ := m.Update(m.load()())
	updated, retry := updated.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if retry == nil || !strings.Contains(updated.View(), "Loading") || calls != 1 {
		t.Fatal("retry did not schedule an asynchronous load")
	}
	// Retry returns a batch containing the load and spinner commands.
	batch, ok := retry().(tea.BatchMsg)
	if !ok {
		t.Fatal("retry did not schedule commands")
	}
	for _, cmd := range batch {
		msg := cmd()
		if _, ok := msg.(loadedMsg); ok {
			updated, _ = updated.Update(msg)
		}
	}
	if !strings.Contains(updated.View(), "Issues") || !strings.Contains(updated.View(), "Details") {
		t.Fatalf("retry did not display loaded panels: %q", updated.View())
	}
}

// Exercise the real program lifecycle; a model-only cancellation test cannot
// catch forgetting to cancel when Bubble Tea Run returns.
func TestRunCancelsPendingLoadOnQuit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	started := make(chan struct{})
	cancelled := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, loaderFunc(func(ctx context.Context) ([]beads.Issue, error) {
			close(started)
			<-ctx.Done()
			close(cancelled)
			return nil, ctx.Err()
		}), tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("program did not start loading")
	}
	written := make(chan error, 1)
	go func() {
		_, err := writer.Write([]byte("q"))
		written <- err
	}()
	select {
	case err := <-written:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("program did not read quit key")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("program could not quit during loading")
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("Run left its CLI context alive")
	}
}

// Linux cancelreader registers the input with epoll during initialization.
// A closed file fails there, after the renderer enters the alternate screen,
// rather than failing later in the event loop (which already restores it).
func TestRunRestoresTerminalOnInputStartupFailure(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("closed-file cancelreader initialization failure requires Linux epoll")
	}
	input, err := os.CreateTemp(t.TempDir(), "closed-input")
	if err != nil {
		t.Fatal(err)
	}
	if err := input.Close(); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	err = Run(context.Background(), loaderFunc(func(context.Context) ([]beads.Issue, error) {
		t.Error("loader ran despite input initialization failure")
		return nil, nil
	}), tea.WithInput(input), tea.WithOutput(&output), tea.WithoutSignalHandler())
	if err == nil || !strings.Contains(err.Error(), "error creating cancelreader") {
		t.Fatalf("expected cancelreader startup error, got %v", err)
	}
	if errors.Is(err, tea.ErrProgramKilled) {
		t.Fatalf("startup error was replaced with a shutdown error: %v", err)
	}
	terminal := output.String()
	entered := strings.Index(terminal, "\x1b[?1049h")
	exited := strings.LastIndex(terminal, "\x1b[?1049l")
	if entered < 0 || exited <= entered {
		t.Fatalf("alternate screen was not restored after startup failure: %q", terminal)
	}
	if strings.LastIndex(terminal, "\x1b[?25h") <= entered {
		t.Fatalf("cursor was not restored after startup failure: %q", terminal)
	}
}

func TestPanelGeometryUnicodeAndScrolling(t *testing.T) {
	priority := 1
	issues := []beads.Issue{
		{ID: "root", Title: "Parent 🧑🏽‍💻", Status: "open", IssueType: "epic", Priority: &priority},
		{ID: "root.1", Parent: "root", Title: strings.Repeat("界👩‍💻é", 30), Status: "blocked", IssueType: "feature"},
		{ID: "root.2", Parent: "root", Title: "Third", Status: "closed", IssueType: "task"},
		{ID: "root.3", Parent: "root", Title: "Fourth", Status: "unrecognized", IssueType: "unrecognized"},
	}
	m := newModel(context.Background(), loaderFunc(nil))
	updated, _ := m.Update(loadedMsg{issues: issues})
	m = updated.(model)
	for _, size := range []struct{ width, height int }{{90, 12}, {52, 6}, {51, 8}, {23, 5}, {8, 3}, {2, 2}, {1, 1}} {
		updated, _ = m.Update(tea.WindowSizeMsg{Width: size.width, Height: size.height})
		m = updated.(model)
		lines := strings.Split(m.View(), "\n")
		if len(lines) != size.height {
			t.Errorf("size %dx%d: rendered %d lines", size.width, size.height, len(lines))
		}
		for _, line := range lines {
			if got := lipgloss.Width(line); got != size.width {
				t.Errorf("size %dx%d: line has %d cells: %q", size.width, size.height, got, line)
			}
		}
		x, y, width, height := m.issueViewport()
		if x < 0 || y < 0 || width < 0 || height < 0 || x+width > size.width || y+height > size.height {
			t.Errorf("size %dx%d: invalid issue viewport %d,%d %dx%d", size.width, size.height, x, y, width, height)
		}
	}
	updated, _ = m.Update(tea.WindowSizeMsg{Width: 95, Height: 7})
	m = updated.(model)
	if !strings.Contains(ansi.Strip(m.View()), "└─") && !strings.Contains(ansi.Strip(m.View()), "├─") {
		t.Fatalf("hierarchy branches missing: %q", m.View())
	}
	if m.selectedID() != "root" {
		t.Fatalf("selected issue = %q", m.selectedID())
	}
	m.scroll, m.selected = 2, 3
	if !strings.Contains(ansi.Strip(m.View()), "root.3") {
		t.Fatalf("offscreen row did not appear after scrolling: %q", m.View())
	}
	if !strings.Contains(ansi.Strip(m.View()), "▸") {
		t.Fatalf("selected row was not distinguished: %q", m.View())
	}
	updated, _ = m.Update(tea.WindowSizeMsg{Width: 95, Height: 12})
	m = updated.(model)
	if m.visibleIssueStart() != 0 {
		t.Fatalf("scroll was not clamped after resize: %d", m.visibleIssueStart())
	}
	if !strings.Contains(ansi.Strip(m.View()), "root.1") {
		t.Fatalf("resize hid previously offscreen rows: %q", m.View())
	}
}

func TestIssueColorsAndUnknownStatus(t *testing.T) {
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(previous)
	for _, tt := range []struct{ kind, rgb string }{
		{"epic", "168;85;247"}, {"feature", "34;197;94"},
		{"chore", "249;115;22"}, {"bug", "239;68;68"},
		{"task", "156;163;175"}, {"unknown", "156;163;175"},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			m := newModel(context.Background(), loaderFunc(nil))
			m.loading = false
			m.rows = []treeRow{{Issue: beads.Issue{ID: "bdv-1", Title: "colored title", IssueType: tt.kind, Status: "unexpected"}}}
			m.selected = -1
			row := m.issueLines(1, 50)[0]
			if !strings.Contains(row, "38;2;"+tt.rgb+"m") {
				t.Errorf("%s lacks expected title color: %q", tt.kind, row)
			}
			if !strings.Contains(ansi.Strip(row), "\uf128 P? bdv-1 colored title") {
				t.Errorf("%s lacks unknown status/priority fallback: %q", tt.kind, row)
			}
		})
	}
}
