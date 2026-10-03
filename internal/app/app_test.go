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

func navigationModel(issues []beads.Issue) model {
	m := newModel(context.Background(), loaderFunc(nil))
	updated, _ := m.Update(loadedMsg{issues: issues})
	return updated.(model)
}

func navigate(m model, key string) model {
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	return updated.(model)
}

func TestSelectionNavigationAndReload(t *testing.T) {
	issues := []beads.Issue{
		{ID: "a", Title: "first"},
		{ID: "b", Parent: "a", Title: "second"},
		{ID: "c", Parent: "b", Title: "third"},
		{ID: "d", Title: "fourth"},
	}
	m := navigationModel(issues)
	m.width, m.height = 80, 6 // one issue row; selection must scroll
	m = navigate(m, "k")
	if m.selectedID() != "a" {
		t.Fatalf("k crossed first row: %s", m.selectedID())
	}
	m = navigate(m, "G")
	if m.selectedID() != "d" || m.visibleIssueStart() != m.selected {
		t.Fatalf("G did not reveal final row: %s scroll=%d", m.selectedID(), m.scroll)
	}
	m = navigate(m, "j")
	if m.selectedID() != "d" {
		t.Fatalf("j crossed final row: %s", m.selectedID())
	}
	m = navigate(m, "g")
	if m.selectedID() != "d" {
		t.Fatal("single g should wait for a second g")
	}
	m = navigate(m, "j") // another command cancels pending g without swallowing j
	m = navigate(m, "g")
	m = navigate(m, "g")
	if m.selectedID() != "a" || m.visibleIssueStart() != 0 {
		t.Fatalf("gg did not reveal first row: %s scroll=%d", m.selectedID(), m.scroll)
	}
	m.detailsScroll = 3
	m = navigate(m, "j")
	if m.selectedID() != "b" || m.detailsScroll != 0 || !strings.Contains(ansi.Strip(m.View()), "b · second") {
		t.Fatalf("selection did not reset Details: %s scroll=%d", m.selectedID(), m.detailsScroll)
	}
	m.detailsScroll = 2
	m = navigate(m, "k")
	if m.selectedID() != "a" || m.detailsScroll != 0 {
		t.Fatalf("k did not select previous row: %s", m.selectedID())
	}
	m = navigate(m, "G")
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if cmd == nil {
		t.Fatal("reload was not scheduled")
	}
	m = updated.(model)
	updated, _ = m.Update(loadedMsg{issues: []beads.Issue{issues[3], issues[0], issues[1], issues[2]}})
	m = updated.(model)
	if m.selectedID() != "d" || m.visibleIssueStart() != m.selected {
		t.Fatalf("reload lost selected ID or visibility: %s scroll=%d", m.selectedID(), m.scroll)
	}
	updated, _ = m.Update(loadedMsg{issues: issues[:3]})
	if updated.(model).selectedID() != "a" {
		t.Fatal("missing selection did not fall back to first row")
	}
}

func TestParentJumpAndFeedback(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "c", Parent: "b"},
		{ID: "orphan", Parent: "missing"},
	})
	m.height = 6
	m = navigate(m, "G")
	m = navigate(m, "@")
	if m.selectedID() != "orphan" || !strings.Contains(m.View(), "Parent missing is not in the issue list") {
		t.Fatalf("missing parent should leave selection and explain: %s", m.View())
	}
	m = navigate(m, "g")
	m = navigate(m, "g")
	m = navigate(m, "@")
	if m.selectedID() != "a" || !strings.Contains(m.View(), "This issue has no parent") {
		t.Fatalf("root parent feedback missing: %s", m.View())
	}
	m = navigate(m, "j")
	m = navigate(m, "j")
	m.detailsScroll = 4
	m = navigate(m, "@")
	if m.selectedID() != "b" || m.detailsScroll != 0 || m.visibleIssueStart() != m.selected {
		t.Fatalf("parent not selected and revealed: %s scroll=%d details=%d", m.selectedID(), m.scroll, m.detailsScroll)
	}
}

func TestHoverHitTestingAndResizeVisibility(t *testing.T) {
	issues := []beads.Issue{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}, {ID: "e"}}
	m := navigationModel(issues)
	for _, size := range []struct{ width, height int }{{80, 8}, {35, 8}} {
		m = navigate(navigate(m, "g"), "g")
		updated, _ := m.Update(tea.WindowSizeMsg{Width: size.width, Height: size.height})
		m = updated.(model)
		x, y, width, height := m.issueViewport()
		hover := func(px, py int, action tea.MouseAction) {
			updated, _ = m.Update(tea.MouseMsg{X: px, Y: py, Action: action})
			m = updated.(model)
		}
		m.detailsScroll = 5
		hover(x+width-1, y+1, tea.MouseActionMotion)
		if m.selectedID() != "b" || m.detailsScroll != 0 {
			t.Fatalf("%d-wide hover failed: id=%s details=%d", size.width, m.selectedID(), m.detailsScroll)
		}
		for _, point := range [][2]int{{x - 1, y}, {x + width, y}, {x, y - 1}, {x, y + height}, {size.width - 1, size.height - 1}} {
			hover(point[0], point[1], tea.MouseActionMotion)
			if m.selectedID() != "b" {
				t.Fatalf("non-row hover at %v selected %s", point, m.selectedID())
			}
		}
		hover(x, y, tea.MouseActionPress)
		if m.selectedID() != "b" {
			t.Fatal("click should not masquerade as hover")
		}
	}
	m = navigate(m, "G")
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 6})
	m = updated.(model)
	x, y, _, height := m.issueViewport()
	if m.selectedID() != "e" || m.selected < m.visibleIssueStart() || m.selected >= m.visibleIssueStart()+height {
		t.Fatalf("resize hid selected issue: %s scroll=%d", m.selectedID(), m.scroll)
	}
	updated, _ = m.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionMotion})
	m = updated.(model)
	if m.selectedID() != "e" {
		t.Fatalf("hover after scroll selected wrong row: %s", m.selectedID())
	}
}

type navigationProgram struct {
	model
	loaded chan struct{}
	keys   chan string
}

func (p navigationProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := p.model.Update(msg)
	p.model = next.(model)
	if _, ok := msg.(loadedMsg); ok {
		close(p.loaded)
	}
	if key, ok := msg.(tea.KeyMsg); ok {
		p.keys <- key.String()
	}
	return p, cmd
}

func TestProgramKeyboardInteraction(t *testing.T) {
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	ready := make(chan struct{})
	done := make(chan tea.Model, 1)
	keys := make(chan string, 1)
	program := tea.NewProgram(navigationProgram{
		model: newModel(context.Background(), loaderFunc(func(context.Context) ([]beads.Issue, error) {
			return []beads.Issue{{ID: "parent"}, {ID: "child", Parent: "parent"}}, nil
		})),
		loaded: ready,
		keys:   keys,
	}, tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	go func() {
		result, _ := program.Run()
		done <- result
	}()
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("interactive program did not load")
	}
	for _, key := range []byte("G@Gggq") {
		if _, err := writer.Write([]byte{key}); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-keys:
			if got != string(key) {
				t.Fatalf("input %q decoded as %q", key, got)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("program did not process %q", key)
		}
	}
	select {
	case result := <-done:
		if got := result.(navigationProgram).selectedID(); got != "parent" {
			t.Fatalf("real keyboard input ended on %s, want parent", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("interactive program did not process keys and quit")
	}
}
