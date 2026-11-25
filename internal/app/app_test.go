package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
		{name: "loaded", issues: []beads.Issue{{ID: "bdv-1", Title: "First", Status: "open", IssueType: "task"}, {ID: "bdv-2", Title: "Second", Status: "open", IssueType: "task"}}, want: []string{"List", "Details", "bdv-1", "First", "bdv-2"}},
		{name: "empty", want: []string{"No issues"}},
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

func TestWatchOffDuringInitialLoadRetainsFirstResult(t *testing.T) {
	m := newModel(context.Background(), loaderFunc(nil))
	m = navigate(m, "W")
	if !m.watchEnabled || !m.watchTickPending {
		t.Fatal("watch did not start while initial load was pending")
	}
	oldGeneration, oldTick := m.watchGeneration, m.watchTickID
	m = navigate(m, "W")
	updated, cmd := m.Update(watchTickMsg{generation: oldGeneration, id: oldTick})
	m = updated.(model)
	if cmd != nil || m.watchEnabled || m.watchTickPending {
		t.Fatal("disabled startup watch kept a timer")
	}
	updated, _ = m.Update(loadedMsg{generation: oldGeneration, issues: []beads.Issue{{ID: "a", IssueType: "task", Status: "open"}}})
	m = updated.(model)
	if !m.hasLoaded || m.loadPending || m.selectedID() != "a" {
		t.Fatal("watch-off toggle discarded the uncancelable initial read")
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
	if !strings.Contains(updated.View(), "List") || !strings.Contains(updated.View(), "Details") {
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
	m := legacyModel(context.Background(), loaderFunc(nil))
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

// Existing interaction fixtures exercise the unfiltered hierarchy; filter
// behavior and startup defaults are covered separately in filter_test.go.
func legacyModel(ctx context.Context, loader Loader) model {
	m := newModel(ctx, loader)
	m.filter = filterAll
	return m
}

func navigationModel(issues []beads.Issue) model {
	m := legacyModel(context.Background(), loaderFunc(nil))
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
	updated, _ = m.Update(loadedMsg{issues: []beads.Issue{issues[3], issues[0], issues[1], issues[2]}, generation: m.watchGeneration})
	m = updated.(model)
	if m.selectedID() != "d" || m.visibleIssueStart() != m.selected {
		t.Fatalf("reload lost selected ID or visibility: %s scroll=%d", m.selectedID(), m.scroll)
	}
	m = navigate(m, "r")
	updated, _ = m.Update(loadedMsg{issues: issues[:3], generation: m.watchGeneration})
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

func TestFocusSubtreeSelectionSearchAndParent(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "c", Parent: "a"},
		{ID: "d", Parent: "b", Title: "needle"},
		{ID: "e", Parent: "d", Title: "needle"},
		{ID: "b.1", Title: "needle"}, // a dotted ID is not a child
		{ID: "x", Title: "needle", Dependencies: []beads.Edge{{DependsOnID: "b", Type: "blocks"}}},
	})
	m.height = 7
	m = navigate(m, "j")
	m = navigate(m, "w")
	assertTreeShape(t, m.rows, []treeShape{
		{"b", 0, nil, true},
		{"d", 1, []bool{false}, true},
		{"e", 2, []bool{false, false}, true},
	})
	if m.focusRootID != "b" || m.selectedID() != "b" || !strings.Contains(m.View(), "FOCUS b · watch off") {
		t.Fatalf("focus badge or selection missing: %s", m.View())
	}
	m = navigate(m, "/")
	m = navigate(m, "f")
	if !m.searching || m.searchInput != "f" || m.focusRootID != "b" {
		t.Fatalf("typing f in search changed scope: %+v", m)
	}
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	m = navigate(m, "/")
	for _, key := range "needle" {
		m = navigate(m, string(key))
	}
	if m.selectedID() != "d" || !strings.Contains(m.View(), "2 matches") {
		t.Fatalf("search preview escaped focus: %s", m.View())
	}
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = navigate(m, "]")
	if m.selectedID() != "e" {
		t.Fatalf("] skipped descendant: %s", m.selectedID())
	}
	m = navigate(m, "]")
	if m.selectedID() != "d" || !strings.Contains(m.View(), "Search wrapped") {
		t.Fatalf("] escaped focused matches: %s", m.View())
	}
	m = navigate(m, "[")
	if m.selectedID() != "e" {
		t.Fatalf("[ escaped focused matches: %s", m.selectedID())
	}
	m = navigate(m, "@")
	if m.focusRootID != "b" || m.selectedID() != "d" {
		t.Fatalf("@ inside focus did not select visible parent: %+v", m)
	}
	m = navigate(m, "G")
	if m.selectedID() != "e" {
		t.Fatalf("G did not return to last focused descendant: %s", m.selectedID())
	}
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 26, Height: 6})
	m = updated.(model)
	if m.selected < m.visibleIssueStart() || m.selected >= m.visibleIssueStart()+m.issueViewportHeight() {
		t.Fatalf("resize hid selected descendant: selected=%d scroll=%d", m.selected, m.scroll)
	}
	m = navigate(m, "w")
	if m.focusRootID != "" || m.selectedID() != "e" || len(m.rows) != 7 {
		t.Fatalf("second w refocused or lost selection: %+v", m)
	}
	m = navigate(m, "g")
	m = navigate(m, "g")
	m = navigate(m, "j")
	m = navigate(m, "w")
	m = navigate(m, "@")
	if m.focusRootID != "" || m.selectedID() != "a" {
		t.Fatalf("@ at focused root did not reveal parent: %+v", m)
	}
	m = navigate(m, "j")
	beforeFocusScroll := m.scroll
	m = navigate(m, "w")
	m = navigate(m, "w")
	if m.selectedID() != "b" || m.scroll != beforeFocusScroll {
		t.Fatalf("exiting unchanged scope lost full-tree viewport: %+v", m)
	}
}

func TestFocusLeafMissingParentAndReload(t *testing.T) {
	issues := []beads.Issue{{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "c", Parent: "b"}, {ID: "orphan", Parent: "gone"}}
	m := navigationModel(issues)
	m = navigate(m, "w")
	m = navigate(m, "@")
	if m.focusRootID != "a" || !strings.Contains(m.View(), "This issue has no parent") {
		t.Fatalf("root without parent lost focus or feedback: %s", m.View())
	}
	m = navigate(m, "w")
	m = navigate(m, "G")
	m = navigate(m, "w")
	m = navigate(m, "@")
	if m.focusRootID != "orphan" || !strings.Contains(m.View(), "Parent gone is not in the issue list") {
		t.Fatalf("unknown parent should retain focus: %s", m.View())
	}
	m = navigate(m, "w")
	m = navigate(m, "j") // selecting past the last row stays on orphan
	m = navigate(navigate(m, "g"), "g")
	m = navigate(m, "j") // b
	m = navigate(m, "j") // c, a leaf
	m = navigate(m, "w")
	if m.focusRootID != "c" || len(m.rows) != 1 {
		t.Fatalf("leaf focus did not show one row: %+v", m)
	}
	m = navigate(m, "@")
	if m.focusRootID != "" || m.selectedID() != "b" {
		t.Fatalf("leaf @ did not reveal outside parent: %+v", m)
	}
	m = navigate(m, "w") // b and c
	m = navigate(m, "j") // c
	m = navigate(m, "r")
	updated, _ := m.Update(loadedMsg{issues: []beads.Issue{{ID: "c", Parent: "b"}, {ID: "b", Parent: "a"}, {ID: "a"}}, generation: m.watchGeneration})
	m = updated.(model)
	if m.focusRootID != "b" || m.selectedID() != "c" || len(m.rows) != 2 {
		t.Fatalf("reload lost focused selection: %+v", m)
	}
	m = navigate(m, "r")
	updated, _ = m.Update(loadedMsg{issues: []beads.Issue{{ID: "b", Parent: "a"}, {ID: "a"}}, generation: m.watchGeneration})
	m = updated.(model)
	if m.focusRootID != "b" || m.selectedID() != "b" || len(m.rows) != 1 {
		t.Fatalf("deleted descendant should select focused root: %+v", m)
	}
	m = navigate(m, "r")
	updated, _ = m.Update(loadedMsg{issues: []beads.Issue{{ID: "a"}, {ID: "z"}}, generation: m.watchGeneration})
	m = updated.(model)
	if m.focusRootID != "" || m.selectedID() != "a" || len(m.rows) != 2 || !strings.Contains(m.View(), "Focused issue is no longer") {
		t.Fatalf("missing focus root did not restore full scope: %+v", m)
	}
	empty := navigationModel(nil)
	empty = navigate(empty, "w")
	if empty.focusRootID != "" || !strings.Contains(empty.View(), "No issue selected to focus") {
		t.Fatalf("empty issue list should not enter focus: %s", empty.View())
	}
}

func TestFocusedIssueReconciliationRetainsSelectionAndViewport(t *testing.T) {
	description := strings.Repeat("A long **Markdown** paragraph to scroll.\n\n", 25)
	m := navigationModel([]beads.Issue{
		{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "d", Parent: "b", Description: description},
		{ID: "e", Parent: "b"}, {ID: "z"},
	})
	m.height = 6
	m = navigate(m, "j")
	m = navigate(m, "w")
	m = navigate(m, "j")
	m.detailsScroll = 3
	m.reconcileIssues([]beads.Issue{
		{ID: "z"}, {ID: "e", Parent: "b"}, {ID: "c", Parent: "b"},
		{ID: "d", Parent: "b", Description: description}, {ID: "b", Parent: "a"}, {ID: "a"},
	})
	if m.focusRootID != "b" || m.selectedID() != "d" || m.detailsScroll != 3 ||
		m.selected < m.visibleIssueStart() || m.selected >= m.visibleIssueStart()+m.issueViewportHeight() {
		t.Fatalf("fresh issues lost focused selected ID or scroll: %+v", m)
	}
	m.reconcileIssues([]beads.Issue{{ID: "a"}, {ID: "b", Parent: "a"}, {ID: "z"}})
	if m.focusRootID != "b" || m.selectedID() != "b" || m.detailsScroll != 0 {
		t.Fatalf("removed selection did not fall back to root: %+v", m)
	}
}

// Deliver a scheduled timer without sleeping, and return only the asynchronous
// load command; the other batch member is the next one-second watch timer.
func nextWatchLoad(t *testing.T, m model) (model, tea.Cmd) {
	t.Helper()
	updated, cmd := m.Update(watchTickMsg{generation: m.watchGeneration, id: m.watchTickID})
	m = updated.(model)
	if cmd == nil || !m.loadPending || !m.watchTickPending {
		t.Fatalf("watch tick did not queue a load and successor timer: %+v", m)
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("watch tick did not return load and timer: %T", cmd())
	}
	return m, batch[0]
}

func TestWatchReconcilesChangesAndRetriesWithoutLosingData(t *testing.T) {
	long := strings.Repeat("details\n\n", 30)
	initial := []beads.Issue{
		{ID: "a"}, {ID: "b", Parent: "a", Status: "open", Description: long},
		{ID: "z"},
	}
	m := navigationModel(initial)
	m.loader = loaderFunc(func(context.Context) ([]beads.Issue, error) {
		return nil, nil
	})
	m = navigate(m, "w")
	m = navigate(m, "W")
	m = navigate(m, "j")
	m.detailsScroll = 3
	changed := []beads.Issue{
		{ID: "z"}, {ID: "b", Parent: "a", Status: "closed", Description: long + "new"},
		{ID: "c", Parent: "a", Title: "created"}, {ID: "a"},
	}
	m.loader = loaderFunc(func(context.Context) ([]beads.Issue, error) { return changed, nil })
	m, load := nextWatchLoad(t, m)
	if !strings.Contains(m.View(), "watch on") || m.selectedID() != "b" {
		t.Fatalf("poll blocked navigation or cleared good data: %s", m.View())
	}
	updated, _ := m.Update(load())
	m = updated.(model)
	if m.selectedID() != "b" || m.detailsScroll != 3 || len(m.rows) != 3 ||
		m.rows[1].Issue.Status != "closed" || !strings.HasSuffix(m.rows[1].Issue.Description, "new") {
		t.Fatalf("watch did not reconcile changed status, description and new child: %+v", m)
	}
	m.loader = loaderFunc(func(context.Context) ([]beads.Issue, error) { return nil, errors.New("bd temporarily unavailable") })
	m, load = nextWatchLoad(t, m)
	updated, _ = m.Update(load())
	m = updated.(model)
	if !strings.Contains(m.View(), "Watch refresh failed: bd temporarily unavailable") ||
		m.selectedID() != "b" || len(m.rows) != 3 || !strings.Contains(m.View(), "watch error") {
		t.Fatalf("failed watch lost last successful tree or hid the error: %s", m.View())
	}
	m = navigate(m, "j") // error does not block browsing
	if m.selectedID() != "c" {
		t.Fatalf("watch failure prevented selection: %s", m.selectedID())
	}
	reparented := []beads.Issue{
		{ID: "a"}, {ID: "b", Parent: "z", Status: "in_progress"},
		{ID: "c", Parent: "a", Title: "created"}, {ID: "z"},
	}
	m.loader = loaderFunc(func(context.Context) ([]beads.Issue, error) { return reparented, nil })
	m, load = nextWatchLoad(t, m)
	updated, _ = m.Update(load())
	m = updated.(model)
	if m.selectedID() != "c" || len(m.rows) != 2 || m.err != nil {
		t.Fatalf("retry did not remove reparented child and retain selected ID: %+v", m)
	}
	m.loader = loaderFunc(func(context.Context) ([]beads.Issue, error) {
		return []beads.Issue{{ID: "z"}, {ID: "b", Parent: "z"}}, nil
	})
	m, load = nextWatchLoad(t, m)
	updated, _ = m.Update(load())
	m = updated.(model)
	if m.focusRootID != "" || !m.watchTickPending || m.selectedID() != "z" || len(m.rows) != 2 ||
		!strings.Contains(m.View(), "Focused issue is no longer") {
		t.Fatalf("deleted root did not restore usable full tree: %+v", m)
	}
}

func TestWatchReprojectsEveryFilterInFullAndFocusedViews(t *testing.T) {
	before := []beads.Issue{
		{ID: "root", IssueType: "epic", Status: "open"},
		{ID: "a", Parent: "root", IssueType: "task", Status: "open"},
		{ID: "b", Parent: "root", IssueType: "task", Status: "blocked"},
		{ID: "c", Parent: "root", IssueType: "task", Status: "closed"},
		{ID: "d", Parent: "root", IssueType: "task", Status: "in_progress"},
	}
	after := []beads.Issue{
		{ID: "root", IssueType: "epic", Status: "open"},
		{ID: "a", Parent: "root", IssueType: "task", Status: "closed"},
		{ID: "b", Parent: "root", IssueType: "task", Status: "open"},
		{ID: "c", Parent: "root", IssueType: "task", Status: "blocked"},
		{ID: "d", Parent: "root", IssueType: "task", Status: "closed"},
		{ID: "new", Parent: "root", IssueType: "task", Status: "in_progress"},
	}
	for _, tc := range []struct {
		filter issueFilter
		want   []string
	}{
		{filterOpenTrees, []string{"root", "a", "b", "c", "d", "new"}},
		{filterAll, []string{"root", "a", "b", "c", "d", "new"}},
		{filterBlocked, []string{"root", "a", "b", "c", "d", "new"}},
		{filterClosed, []string{"root", "a", "b", "c", "d", "new"}},
		{filterInProgress, []string{"root", "a", "b", "c", "d", "new"}},
	} {
		for _, focused := range []bool{false, true} {
			name := tc.filter.name()
			if focused {
				name += "/focused"
			} else {
				name += "/full"
			}
			t.Run(name, func(t *testing.T) {
				m := filteredModel(before)
				if focused {
					m.setFilter(filterAll)
					m = navigate(navigate(m, "g"), "g")
					m = navigate(m, "w")
				}
				m.setFilter(tc.filter)
				m.loader = loaderFunc(func(context.Context) ([]beads.Issue, error) { return after, nil })
				m = navigate(m, "W")
				m, load := nextWatchLoad(t, m)
				updated, _ := m.Update(load())
				m = updated.(model)
				assertFilterIDs(t, m.rows, tc.want...)
				if len(m.issues) != len(after) || !m.watchEnabled || !m.watchTickPending {
					t.Fatalf("watch discarded project source or stopped after %s refresh", name)
				}
				if focused && m.focusRootID != "root" {
					t.Fatal("refresh lost focused root hidden by filter")
				}
			})
		}
	}
}

func TestWatchInFlightReadUsesCurrentScope(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "root", IssueType: "task", Status: "open"},
		{ID: "old", Parent: "root", IssueType: "task", Status: "open"},
		{ID: "outside", IssueType: "task", Status: "closed"},
	})
	m.loader = loaderFunc(func(context.Context) ([]beads.Issue, error) {
		return []beads.Issue{
			{ID: "root", IssueType: "task", Status: "open"},
			{ID: "new", Parent: "root", IssueType: "task", Status: "blocked"},
			{ID: "outside", IssueType: "task", Status: "blocked"},
		}, nil
	})
	m = navigate(m, "w")
	m = navigate(m, "W")
	m, load := nextWatchLoad(t, m)
	generation, tickID := m.watchGeneration, m.watchTickID
	m = navigate(m, "w")
	m.setFilter(filterBlocked)
	updated, _ := m.Update(load())
	m = updated.(model)
	assertFilterIDs(t, m.rows, "outside", "root", "new")
	if m.focusRootID != "" || !m.watchEnabled || !m.watchTickPending || m.watchGeneration != generation || m.watchTickID != tickID {
		t.Fatal("scope change canceled or duplicated the active full-project watch")
	}
}

func TestWatchRetainsCollapsedBranchesAndStopsWithoutLosingDetails(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "root", Title: "Keep", Description: "Last good details"},
		{ID: "old", Parent: "root"},
	})
	m = navigate(m, "z")
	m.loader = loaderFunc(func(context.Context) ([]beads.Issue, error) {
		return []beads.Issue{
			{ID: "root", Title: "Keep", Description: "Last good details"},
			{ID: "new", Parent: "root"},
		}, nil
	})
	m = navigate(m, "W")
	m, load := nextWatchLoad(t, m)
	updated, _ := m.Update(load())
	m = updated.(model)
	assertFilterIDs(t, m.rows, "root")
	assertFilterIDs(t, m.scopeRows, "root", "new")
	if !m.isCollapsed("root") || m.selectedID() != "root" {
		t.Fatal("refresh expanded branch or changed selected issue")
	}
	oldGeneration, oldTick := m.watchGeneration, m.watchTickID
	m = navigate(m, "W")
	updated, cmd := m.Update(watchTickMsg{generation: oldGeneration, id: oldTick})
	m = updated.(model)
	if cmd != nil || m.watchEnabled || m.watchTickPending || m.loadPending {
		t.Fatal("watch-off view scheduled a refresh")
	}
	if !strings.Contains(ansi.Strip(strings.Join(m.detailContent(50), "\n")), "Last good details") {
		t.Fatal("turning watch off hid previously loaded Details")
	}
	m = navigate(m, "z")
	assertFilterIDs(t, m.rows, "root", "new")
}

func TestWatchInFlightScopeReloadPauseAndCancellation(t *testing.T) {
	m := navigationModel([]beads.Issue{{ID: "a"}, {ID: "b", Parent: "a"}})
	started := make(chan context.Context, 3)
	m.loader = loaderFunc(func(ctx context.Context) ([]beads.Issue, error) {
		started <- ctx
		<-ctx.Done()
		return []beads.Issue{{ID: "stale"}}, ctx.Err()
	})
	m = navigate(m, "W")
	m, load := nextWatchLoad(t, m)
	firstGeneration, firstTick := m.watchGeneration, m.watchTickID
	firstResult := make(chan tea.Msg, 1)
	go func() { firstResult <- load() }()
	var firstCtx context.Context
	select {
	case firstCtx = <-started:
	case <-time.After(time.Second):
		t.Fatal("first poll did not start")
	}
	updated, cmd := m.Update(watchTickMsg{generation: firstGeneration, id: firstTick - 1})
	m = updated.(model)
	if cmd != nil || !m.loadPending || !m.watchTickPending {
		t.Fatal("duplicate tick scheduled another load")
	}
	updated, cmd = m.Update(watchTickMsg{generation: firstGeneration, id: firstTick})
	m = updated.(model)
	if cmd == nil || !m.loadPending || m.watchTickID != firstTick+1 {
		t.Fatal("next tick while loading did not keep one pending timer and one load")
	}
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = updated.(model)
	if cmd == nil || !m.pendingReload || !m.loadPending {
		t.Fatal("manual reload did not queue behind the in-flight load")
	}
	select {
	case <-firstCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("manual reload did not cancel in-flight bd request")
	}
	var stale tea.Msg
	select {
	case stale = <-firstResult:
	case <-time.After(time.Second):
		t.Fatal("canceled poll did not finish")
	}
	updated, cmd = m.Update(stale)
	m = updated.(model)
	if m.selectedID() != "a" || len(m.rows) != 2 || !m.loadPending {
		t.Fatalf("stale poll overwrote current selection or lost queued reload: %+v", m)
	}
	batch := cmd().(tea.BatchMsg)
	secondResult := make(chan tea.Msg, 1)
	go func() { secondResult <- batch[0]() }()
	secondCtx := <-started
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'W'}})
	m = updated.(model)
	select {
	case <-secondCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("turning watch off did not cancel in-flight load")
	}
	updated, _ = m.Update(<-secondResult)
	m = updated.(model)
	if m.watchEnabled || m.watchTickPending || m.loadPending || len(m.rows) != 2 || m.err != nil {
		t.Fatalf("late response after watch off corrupted view: %+v", m)
	}
	updated, cmd = m.Update(watchTickMsg{generation: firstGeneration, id: firstTick})
	if cmd != nil || updated.(model).loadPending {
		t.Fatal("retired scope ticker scheduled a poll")
	}
	m = navigate(m, "w")
	m = navigate(m, "W")
	updated, cmd = m.Update(watchTickMsg{generation: firstGeneration, id: firstTick})
	m = updated.(model)
	if cmd != nil || !m.watchTickPending || m.focusRootID != "a" {
		t.Fatal("old generation timer survived reentering focus")
	}
	m.pauseWatch()
	if !strings.Contains(m.View(), "watch paused") || m.watchTickPending {
		t.Fatalf("editor handoff left watch timer active: %+v", m)
	}
	updated, cmd = m.Update(watchTickMsg{generation: m.watchGeneration, id: m.watchTickID})
	if cmd != nil || updated.(model).loadPending {
		t.Fatal("paused watch scheduled a poll")
	}
	m = updated.(model)
	cmd = m.resumeWatch()
	if cmd == nil || !m.watchTickPending || !m.loadPending {
		t.Fatal("resuming watch did not restart polling in a new generation")
	}
	resumed := cmd().(tea.BatchMsg)
	thirdResult := make(chan tea.Msg, 1)
	go func() { thirdResult <- resumed[0]() }()
	thirdCtx := <-started
	m.pauseWatch()
	select {
	case <-thirdCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("editor pause did not cancel active poll")
	}
	updated, _ = m.Update(<-thirdResult)
	m = updated.(model)
	if len(m.rows) != 2 || m.selectedID() != "a" || m.err != nil {
		t.Fatalf("editor-era result replaced good data: %+v", m)
	}
}

func TestWatchResumeRefreshesFullViewAndCanceledContextStopsPolls(t *testing.T) {
	m := navigationModel([]beads.Issue{{ID: "a", Title: "before"}})
	m.loader = loaderFunc(func(context.Context) ([]beads.Issue, error) {
		return []beads.Issue{{ID: "a", Title: "after editor"}}, nil
	})
	m.pauseWatch()
	cmd := m.resumeWatch()
	if cmd == nil || !m.loadPending || m.watchTickPending {
		t.Fatal("resuming in full view did not refresh exactly once")
	}
	batch := cmd().(tea.BatchMsg)
	updated, _ := m.Update(batch[0]())
	m = updated.(model)
	if m.focusRootID != "" || m.rows[0].Issue.Title != "after editor" || m.loadPending {
		t.Fatalf("full view did not reconcile editor changes: %+v", m)
	}

	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	m = legacyModel(ctx, loaderFunc(func(context.Context) ([]beads.Issue, error) {
		calls++
		return nil, nil
	}))
	updated, _ = m.Update(loadedMsg{issues: []beads.Issue{{ID: "a"}}})
	m = navigate(updated.(model), "W")
	cancel()
	updated, cmd = m.Update(watchTickMsg{generation: m.watchGeneration, id: m.watchTickID})
	m = updated.(model)
	if cmd != nil || calls != 0 || m.scheduleWatch() != nil || m.resumeWatch() != nil {
		t.Fatal("canceled program context restarted polling")
	}
}

func TestExplicitWatchTogglePreservesFilterFocusAndManualReload(t *testing.T) {
	issues := []beads.Issue{
		{ID: "root", IssueType: "task", Status: "open", Title: "Root"},
		{ID: "child", Parent: "root", IssueType: "task", Status: "blocked", Title: "Before"},
		{ID: "outside", IssueType: "task", Status: "blocked"},
	}
	m := navigationModel(issues)
	m = navigate(m, "G")
	m = navigate(m, "k")
	m = navigate(m, "w")
	m.setFilter(filterBlocked)
	if m.focusRootID != "root" || m.watchEnabled || m.selectedID() != "root" || !strings.Contains(m.View(), "watch off") {
		t.Fatalf("focus/filter unexpectedly started watch: %s", m.View())
	}
	m = navigate(m, "j") // select child; the nonmatching root remains visible
	m = navigate(m, "W")
	if !m.watchEnabled || !m.watchTickPending || !strings.Contains(m.View(), "watch on") {
		t.Fatalf("W did not enable watch in filtered focus: %s", m.View())
	}
	m = navigate(m, "w")
	if m.focusRootID != "" || !m.watchEnabled || !strings.Contains(m.View(), "watch on") {
		t.Fatal("lowercase w stopped watching when leaving focus")
	}
	m = navigate(m, "w")
	if m.focusRootID != "child" || !m.watchEnabled {
		t.Fatal("lowercase w stopped watching when entering focus")
	}
	m = navigate(m, "w")
	m = navigate(m, "W")
	if m.watchEnabled || m.watchTickPending || m.focusRootID != "" || !strings.Contains(m.View(), "watch off") {
		t.Fatalf("W did not stop watch in full filtered view: %s", m.View())
	}
	changed := []beads.Issue{
		issues[0],
		{ID: "child", Parent: "root", IssueType: "task", Status: "blocked", Title: "After"},
		issues[2],
		{ID: "created", Parent: "root", IssueType: "task", Status: "blocked"},
	}
	m.loader = loaderFunc(func(context.Context) ([]beads.Issue, error) { return changed, nil })
	updated, cmd := m.Update(watchTickMsg{generation: m.watchGeneration, id: m.watchTickID})
	m = updated.(model)
	if cmd != nil || m.selectedIssue().Title != "Before" || len(m.rows) != 3 {
		t.Fatal("watch-off view changed without a manual reload")
	}
	updated, cmd = m.Update(statusKey("r"))
	m = updated.(model)
	if cmd == nil || !m.loadPending || m.watchEnabled || m.watchTickPending || m.filter != filterAll {
		t.Fatal("manual r changed watch choice or did not start a reload")
	}
	batch := cmd().(tea.BatchMsg)
	updated, _ = m.Update(batch[0]())
	m = updated.(model)
	if m.selectedID() != "child" || m.selectedIssue().Title != "After" || m.focusRootID != "" || len(m.rows) != 4 || m.watchEnabled || m.watchTickPending {
		t.Fatalf("manual r failed to reconcile filtered view without restarting watch: %s", m.View())
	}
}

func TestWatchIndicatorFailureRecoveryOutsideFocus(t *testing.T) {
	m := navigationModel([]beads.Issue{{ID: "a", IssueType: "task", Status: "open"}})
	m = navigate(m, "W")
	m, _ = nextWatchLoad(t, m)
	if !strings.Contains(m.View(), "watch on") || m.focusRootID != "" {
		t.Fatalf("watch label not stable during in-flight load: %s", m.View())
	}
	updated, _ := m.Update(loadedMsg{err: errors.New("bd offline"), generation: m.watchGeneration})
	m = updated.(model)
	if !strings.Contains(m.View(), "watch error") || !strings.Contains(m.View(), "Watch refresh failed: bd offline") || m.selectedID() != "a" {
		t.Fatalf("failed watch lost heading, error, or last good issue: %s", m.View())
	}
	m, _ = nextWatchLoad(t, m)
	if !strings.Contains(m.View(), "watch on") || !strings.Contains(m.View(), "bd offline") {
		t.Fatalf("retry lost last error detail: %s", m.View())
	}
	updated, _ = m.Update(loadedMsg{issues: []beads.Issue{{ID: "a", IssueType: "task", Status: "open"}}, generation: m.watchGeneration})
	m = updated.(model)
	if !strings.Contains(m.View(), "watch on") || strings.Contains(m.View(), "watch error") || m.err != nil {
		t.Fatalf("successful retry retained stale watch error: %s", m.View())
	}
}

func TestWatchKeyBelongsToModalAndChordModes(t *testing.T) {
	for _, mode := range []string{"search", "creation", "labels", "metadata", "delete", "editing", "filter chord", "status chord"} {
		t.Run(mode, func(t *testing.T) {
			m := navigationModel([]beads.Issue{{ID: "a", IssueType: "task", Status: "open"}})
			switch mode {
			case "search":
				m = navigate(m, "/")
			case "creation":
				m = navigate(m, "n")
				m = navigate(m, "t")
			case "labels":
				m = navigate(m, "l")
			case "metadata":
				m.metadataOpen = true
			case "delete":
				m.deleteOpen, m.deletePending = true, true
			case "editing":
				m.editing = true
			case "filter chord":
				m = navigate(m, "f")
			case "status chord":
				m.loader = &statusLoader{issues: []beads.Issue{{ID: "a", IssueType: "task", Status: "open"}}}
				m = navigate(m, "c")
			}
			updated, cmd := m.Update(statusKey("W"))
			m = updated.(model)
			if cmd != nil || m.watchEnabled || m.watchTickPending {
				t.Fatalf("W leaked into global watch from %s", mode)
			}
			switch mode {
			case "search":
				if m.searchInput != "W" {
					t.Fatal("search did not receive uppercase W as text")
				}
			case "creation":
				if m.creation.values[createTitle] != "W" {
					t.Fatal("focused creation input did not receive uppercase W")
				}
			case "labels":
				if m.labelsInput != "W" {
					t.Fatal("label input did not receive uppercase W")
				}
			}
		})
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

func TestDetailsViewportNavigationAndRefresh(t *testing.T) {
	description := strings.Repeat("A paragraph of Markdown with **bold** text and enough content to wrap.\n\n", 35)
	issues := []beads.Issue{
		{ID: "a", Title: "Long", Description: description},
		{ID: "b", Title: "Other", Description: description},
	}
	m := navigationModel(issues)
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 90, Height: 14})
	m = updated.(model)
	_, details := m.panelLayout()
	limit := len(m.detailContent(details.contentWidth())) - details.rows
	if limit <= details.rows {
		t.Fatalf("Markdown did not overflow: limit=%d height=%d", limit, details.rows)
	}
	initial := m.selectedID()
	m = navigate(m, "d")
	want := max(1, details.rows/2)
	if m.detailsScroll != want || m.selectedID() != initial || m.scroll != 0 {
		t.Fatalf("d changed selection or moved wrong distance: offset=%d want=%d issue=%s", m.detailsScroll, want, m.selectedID())
	}
	if !strings.Contains(ansi.Strip(m.View()), fmt.Sprintf("Details %d-%d/%d", want+1, want+details.rows, limit+details.rows)) {
		t.Fatalf("Details does not show viewport position: %s", m.View())
	}
	for range 200 {
		m = navigate(m, "d")
	}
	if m.detailsScroll != limit {
		t.Fatalf("d crossed last full viewport: %d want %d", m.detailsScroll, limit)
	}
	m = navigate(m, "d")
	if m.detailsScroll != limit {
		t.Fatalf("repeated d crossed boundary: %d", m.detailsScroll)
	}
	m = navigate(m, "u")
	if m.detailsScroll != limit-want {
		t.Fatalf("u moved %d lines, want %d", limit-m.detailsScroll, want)
	}
	// Reload keeps the selected issue's identity and position across row reorder.
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if cmd == nil {
		t.Fatal("reload did not start")
	}
	m = updated.(model)
	updated, _ = m.Update(loadedMsg{issues: []beads.Issue{issues[1], issues[0]}, generation: m.watchGeneration})
	m = updated.(model)
	if m.selectedID() != initial || m.detailsScroll != limit-want {
		t.Fatalf("same-issue refresh lost position: issue=%s offset=%d", m.selectedID(), m.detailsScroll)
	}
	shortened := []beads.Issue{{ID: "a", Description: "Short."}, issues[1]}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = updated.(model)
	updated, _ = m.Update(loadedMsg{issues: shortened, generation: m.watchGeneration})
	m = updated.(model)
	if m.detailsScroll != 0 || m.selectedID() != "a" {
		t.Fatalf("shorter refreshed issue did not clamp: offset=%d issue=%s", m.detailsScroll, m.selectedID())
	}
	m = navigate(m, "j")
	if m.selectedID() != "b" || m.detailsScroll != 0 {
		t.Fatalf("new selection did not reset offset: %s offset=%d", m.selectedID(), m.detailsScroll)
	}
}

func TestDetailsViewportResizeAndCompactLayout(t *testing.T) {
	m := navigationModel([]beads.Issue{{ID: "a", Description: strings.Repeat("**Markdown** wraps to several lines in narrow columns.\n\n", 30)}})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 90, Height: 12})
	m = updated.(model)
	for range 100 {
		m = navigate(m, "d")
	}
	offset := m.detailsScroll
	updated, _ = m.Update(tea.WindowSizeMsg{Width: 35, Height: 12})
	m = updated.(model)
	m = navigate(m, "u") // Details is absent: keys do not disturb latent offset.
	if m.detailsScroll != offset || m.selectedID() != "a" {
		t.Fatalf("compact layout altered hidden details: offset=%d want %d", m.detailsScroll, offset)
	}
	updated, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m = updated.(model)
	_, details := m.panelLayout()
	want := min(offset, max(0, len(m.detailContent(details.contentWidth()))-details.rows))
	if m.detailsScroll != want {
		t.Fatalf("widened viewport did not clamp: offset=%d want %d", m.detailsScroll, want)
	}
	updated, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 150})
	m = updated.(model)
	if m.detailsScroll != 0 {
		t.Fatalf("expanded viewport retained invalid offset: %d", m.detailsScroll)
	}
	for range 100 {
		m = navigate(m, "u")
	}
	if m.detailsScroll != 0 {
		t.Fatalf("u crossed first viewport: %d", m.detailsScroll)
	}
}

type navigationProgram struct {
	model
	loaded chan struct{}
	keys   chan string
	states chan model
}

func (p navigationProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := p.model.Update(msg)
	p.model = next.(model)
	if _, ok := msg.(loadedMsg); ok {
		close(p.loaded)
	}
	if key, ok := msg.(tea.KeyMsg); ok {
		p.keys <- key.String()
		if p.states != nil {
			p.states <- p.model
		}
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
		model: legacyModel(context.Background(), loaderFunc(func(context.Context) ([]beads.Issue, error) {
			return []beads.Issue{{ID: "parent", Description: strings.Repeat("Markdown **line** to scroll.\n\n", 35)}, {ID: "child", Parent: "parent"}}, nil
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
	for _, key := range []byte("G@Gggdudq") {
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
		if got := result.(navigationProgram); got.selectedID() != "parent" || got.detailsScroll == 0 {
			t.Fatalf("real keyboard input ended on issue=%s details=%d, want parent with scrolled Details", got.selectedID(), got.detailsScroll)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("interactive program did not process keys and quit")
	}
}

func TestProgramFocusKeyboard(t *testing.T) {
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	ready := make(chan struct{})
	done := make(chan tea.Model, 1)
	keys := make(chan string, 1)
	states := make(chan model, 1)
	program := tea.NewProgram(navigationProgram{
		model: legacyModel(context.Background(), loaderFunc(func(context.Context) ([]beads.Issue, error) {
			return []beads.Issue{{ID: "root"}, {ID: "child", Parent: "root"}, {ID: "outside"}}, nil
		})),
		loaded: ready,
		keys:   keys,
		states: states,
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
	sequence := []struct {
		key, root, selected string
		rows                int
	}{
		{"g", "", "outside", 3},
		{"g", "", "outside", 3},
		{"w", "outside", "outside", 1},
		{"w", "", "outside", 3},
		{"j", "", "root", 3},
		{"w", "root", "root", 2},
		{"G", "root", "child", 2},
		{"w", "", "child", 3},
		{"q", "", "child", 3},
	}
	for _, step := range sequence {
		if _, err := writer.Write([]byte(step.key)); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-keys:
			if got != step.key {
				t.Fatalf("input %q decoded as %q", step.key, got)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("program did not process %q", step.key)
		}
		select {
		case state := <-states:
			if state.focusRootID != step.root || state.selectedID() != step.selected || len(state.rows) != step.rows {
				t.Fatalf("keyboard %q: scope=%q selected=%q rows=%d, want scope=%q selected=%q rows=%d", step.key, state.focusRootID, state.selectedID(), len(state.rows), step.root, step.selected, step.rows)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("program did not apply %q", step.key)
		}
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("interactive program did not quit")
	}
}

func searchKey(m model, key tea.KeyMsg) model {
	updated, _ := m.Update(key)
	return updated.(model)
}

func TestSearchPromptPreviewCommitAndCancel(t *testing.T) {
	issues := []beads.Issue{
		{ID: "a", Title: "Parent"},
		{ID: "b", Parent: "a", Title: "Alpha", Description: strings.Repeat("Markdown **description** with several lines.\n\n", 30)},
		{ID: "c", Title: "Other"},
		{ID: "d", Title: "alpha again"},
	}
	m := navigationModel(issues)
	m = navigate(m, "j")
	m.detailsScroll = 3
	m = navigate(m, "/")
	for _, key := range "other" {
		m = navigate(m, string(key))
	}
	if !m.searching || m.selectedID() != "c" || len(m.rows) != 4 || !strings.Contains(m.View(), "/other · 1 matches") {
		t.Fatalf("incremental preview filtered rows or failed to select match: %s", m.View())
	}
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.searching || m.selectedID() != "b" || m.detailsScroll != 3 || m.searchQuery != "" {
		t.Fatalf("escape did not restore previous selection/details: %+v", m)
	}
	m = navigate(m, "/")
	for _, key := range "alpha" {
		m = navigate(m, string(key))
	}
	if m.selectedID() != "b" || !strings.Contains(m.View(), "/alpha · 2 matches") {
		t.Fatalf("prompt did not expose match count: %s", m.View())
	}
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = navigate(m, "]")
	if m.selectedID() != "d" {
		t.Fatalf("next match = %s", m.selectedID())
	}
	m = navigate(m, "]")
	if m.selectedID() != "b" || !strings.Contains(m.View(), "Search wrapped to top") {
		t.Fatalf("next match did not wrap: %s", m.View())
	}
	m = navigate(m, "[")
	if m.selectedID() != "d" || !strings.Contains(m.View(), "Search wrapped to bottom") {
		t.Fatalf("previous match did not wrap: %s", m.View())
	}
	m = navigate(m, "/")
	m = navigate(m, "x")
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.searchQuery != "alpha" || m.selectedID() != "d" {
		t.Fatalf("cancel discarded confirmed query or origin: %+v", m)
	}
	m = navigate(m, "]")
	if m.selectedID() != "b" {
		t.Fatalf("cancel broke confirmed match navigation: %s", m.selectedID())
	}
}

func TestSearchSmartCaseLiteralScopedAndBoundaries(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "id-1", Title: "J/K [a]*"},
		{ID: "id-2", Title: "j/k [A]*"},
		{ID: "id-3", Title: "irrelevant"},
	})
	if matches := m.searchMatches("[a]*"); len(matches) != 2 {
		t.Fatalf("literal case-insensitive search matched rows %v", matches)
	}
	if matches := m.searchMatches("[A]*"); len(matches) != 1 || matches[0] != 1 {
		t.Fatalf("uppercase did not make query case sensitive: %v", matches)
	}
	if matches := m.searchMatches("ID-2"); len(matches) != 0 {
		t.Fatalf("uppercase ID query should respect case: %v", matches)
	}
	if matches := m.searchMatches("id-2"); len(matches) != 1 || matches[0] != 1 {
		t.Fatalf("ID query did not match the issue ID: %v", matches)
	}
	if start, end, ok := searchSpan("Straße", "STRAẞE", false); !ok || start != 0 || end != len("Straße") {
		t.Fatalf("Unicode literal case folding failed: span=%d:%d found=%t", start, end, ok)
	}
	m = navigate(m, "w")
	if matches := m.searchMatches("[A]*"); len(matches) != 0 {
		t.Fatalf("search escaped active scope: %v", matches)
	}
	m = navigate(m, "]")
	if !strings.Contains(m.View(), "No confirmed search query") {
		t.Fatalf("empty query feedback missing: %s", m.View())
	}
	m = navigate(m, "/")
	m = navigate(m, "[")
	m = navigate(m, "Z")
	if m.selectedID() != "id-1" || !strings.Contains(m.View(), "No matches") {
		t.Fatalf("no-match preview changed selection or hid feedback: %s", m.View())
	}
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = navigate(m, "[")
	if m.selectedID() != "id-1" || !strings.Contains(m.View(), "No matches for /[Z") {
		t.Fatalf("no-match navigation changed selection: %s", m.View())
	}
	m = navigate(m, "/")
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.searchQuery != "" || m.searching {
		t.Fatalf("empty Enter did not clear query: %+v", m)
	}
	m = navigate(m, "/")
	m = navigate(m, "id")
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 22, Height: 5})
	m = updated.(model)
	if !m.searching || m.searchInput != "id" || !strings.Contains(m.View(), "/id") {
		t.Fatalf("resize lost search prompt: %s", m.View())
	}
	m.startLoad() // a request already in flight when search opens
	updated, _ = m.Update(loadedMsg{issues: []beads.Issue{{ID: "new", Title: "id updated"}}, generation: m.watchGeneration})
	m = updated.(model)
	if m.selectedID() != "new" || len(m.searchMatches("id")) != 1 {
		t.Fatalf("load failed to recompute search for new rows: %+v", m)
	}
}

func TestSearchPromptSuppressesCommandsAndHighlights(t *testing.T) {
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(previous)
	m := navigationModel([]beads.Issue{{ID: "root", Title: "first"}, {ID: "child", Parent: "root", Title: "jkfmqr"}})
	m = navigate(m, "/")
	for _, key := range "jkfmqr" {
		m = navigate(m, string(key))
	}
	if m.quitting || !m.searching || m.searchInput != "jkfmqr" || m.selectedID() != "child" {
		t.Fatalf("prompt dispatched a normal command: %+v", m)
	}
	x, y, _, height := m.issueViewport()
	if height > 0 {
		updated, _ := m.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionMotion})
		m = updated.(model)
		if m.selectedID() != "child" {
			t.Fatal("hover changed selection while editing search")
		}
	}
	if !strings.Contains(m.View(), "38;2;250;204;21m") || !strings.Contains(ansi.Strip(m.View()), "root") {
		t.Fatalf("matching span not highlighted or hierarchy hidden: %s", m.View())
	}
	m = searchKey(m, tea.KeyMsg{Type: tea.KeyBackspace})
	if m.searchInput != "jkfmq" {
		t.Fatalf("backspace did not remove final rune: %q", m.searchInput)
	}
	updated, quit := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if quit == nil || !updated.(model).quitting {
		t.Fatal("Ctrl+C did not quit from search prompt")
	}
}

func TestProgramSearchInteraction(t *testing.T) {
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	ready := make(chan struct{})
	done := make(chan tea.Model, 1)
	keys := make(chan string, 1)
	states := make(chan model, 1)
	program := tea.NewProgram(navigationProgram{
		model: legacyModel(context.Background(), loaderFunc(func(context.Context) ([]beads.Issue, error) {
			return []beads.Issue{
				{ID: "root", Title: "first"},
				{ID: "child", Parent: "root", Title: "jkfm first match"},
				{ID: "sibling", Parent: "root", Title: "jkfm second match"},
			}, nil
		})),
		loaded: ready,
		keys:   keys,
		states: states,
	}, tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	defer program.Kill()
	go func() {
		result, _ := program.Run()
		done <- result
	}()
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("interactive program did not load")
	}
	for _, key := range []byte("/jkfm\r][]q") {
		if _, err := writer.Write([]byte{key}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-keys:
		case <-time.After(2 * time.Second):
			t.Fatalf("program did not process %q", key)
		}
		select {
		case state := <-states:
			want := "child"
			if key == ']' {
				want = "sibling"
			}
			if (key == '\r' || key == ']' || key == '[') && state.selectedID() != want {
				t.Fatalf("search key %q selected %q, want %q", key, state.selectedID(), want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("program did not report selection after %q", key)
		}
	}
	select {
	case result := <-done:
		m := result.(navigationProgram).model
		if m.selectedID() != "sibling" || m.searchQuery != "jkfm" || m.searching || m.creationOpen {
			t.Fatalf("real Bubble Tea input did not confirm and navigate search: %+v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("interactive search program did not quit")
	}
}

func TestDetailsMarkdownReflowsAndFollowsSelection(t *testing.T) {
	priority := 2
	first := beads.Issue{
		ID: "first", Title: "Markdown", IssueType: "feature", Status: "in_progress", Priority: &priority,
		Description: "# Overview\n\nA **strong** and *emphasized* [link](https://example.com/a).\n\n" +
			"- alpha\n- beta\n\n> A quoted thought.\n\n```go\nfmt.Println(\"hello\")\n```\n\n" +
			"| Name | Value |\n| --- | --- |\n| one | two |\n\n" +
			"final words that will wrap across the panel on a narrow window",
	}
	m := navigationModel([]beads.Issue{first, {ID: "second", Title: "Other", Description: "A different description."}})
	m.width, m.height = 120, 38
	_, details := m.panelLayout()
	wide := m.detailContent(details.contentWidth())
	plain := ansi.Strip(strings.Join(wide, "\n"))
	for _, want := range []string{"first · Markdown", "Type: feature", "Status: in_progress", "Priority: P2",
		"Overview", "strong", "emphasized", "example.com/a", "alpha", "beta", "A quoted thought",
		"fmt.Println", "Name", "Value", "one", "two", "final words"} {
		if !strings.Contains(plain, want) {
			t.Errorf("Markdown content missing %q: %q", want, plain)
		}
	}
	for _, line := range wide {
		if lipgloss.Width(line) > details.contentWidth() {
			t.Errorf("Markdown exceeded panel width %d: %q (%d cells)", details.contentWidth(), line, lipgloss.Width(line))
		}
	}
	cached := m.detailsCache.lines
	if len(cached) == 0 || &cached[0] != &m.detailContent(details.contentWidth())[0] {
		t.Fatal("identical render did not reuse lines across Views")
	}
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 65, Height: 38})
	m = updated.(model)
	_, details = m.panelLayout()
	narrow := m.detailContent(details.contentWidth())
	if len(narrow) <= len(wide) || !strings.Contains(ansi.Strip(strings.Join(narrow, "\n")), "final words") {
		t.Fatalf("resize did not reflow full Markdown: wide=%d narrow=%d", len(wide), len(narrow))
	}
	for _, line := range narrow {
		if lipgloss.Width(line) > details.contentWidth() {
			t.Errorf("narrow Markdown exceeded panel width %d: %q", details.contentWidth(), line)
		}
	}
	m = navigate(m, "j")
	if got := ansi.Strip(strings.Join(m.detailContent(details.contentWidth()), "\n")); !strings.Contains(got, "A different description.") || strings.Contains(got, "Overview") {
		t.Fatalf("selection displayed stale content: %q", got)
	}
	m = navigate(m, "k")
	if got := ansi.Strip(strings.Join(m.detailContent(details.contentWidth()), "\n")); !strings.Contains(got, "Overview") || strings.Contains(got, "A different description.") {
		t.Fatalf("rapid reselection displayed stale content: %q", got)
	}
}

func TestDetailsEmptyNarrowAndUntrustedControls(t *testing.T) {
	m := navigationModel([]beads.Issue{
		{ID: "a", Title: "Empty", Description: " \n "},
		{ID: "b\x1b[2J", Title: "Unsafe", Description: "# Safe\n\nText \x1b[2J &#27;[2J and \x07 bell.\n\n- item"},
	})
	if got := strings.Join(m.detailContent(28), "\n"); !strings.Contains(got, "No description provided.") {
		t.Fatalf("empty description state: %q", got)
	}
	m = navigate(m, "j")
	for _, width := range []int{28, 8, 1} {
		got := strings.Join(m.detailContent(width), "\n")
		if strings.Contains(got, "\x1b[2J") || strings.ContainsRune(got, '\x07') || strings.Contains(got, "\x1b]") {
			t.Fatalf("unsafe escape rendered at width %d: %q", width, got)
		}
		plain := strings.ReplaceAll(ansi.Strip(got), "\n", "")
		if !strings.Contains(plain, "Safe") || !strings.Contains(plain, "item") {
			t.Fatalf("narrow description lost content at width %d: %q", width, got)
		}
	}
}
