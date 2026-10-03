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
	"golang.org/x/term"
)

type editorLoader struct {
	issues    []beads.Issue
	calls     int
	updates   int
	id        string
	title     *string
	body      *string
	updateErr error
	updated   chan struct{}
}

func (l *editorLoader) Load(context.Context) ([]beads.Issue, error) {
	l.calls++
	return l.issues, nil
}

func (l *editorLoader) Update(_ context.Context, id string, title, body *string) error {
	l.updates++
	l.id, l.title, l.body = id, title, body
	if l.updateErr != nil {
		return l.updateErr
	}
	for i := range l.issues {
		if l.issues[i].ID == id {
			if title != nil {
				l.issues[i].Title = *title
			}
			if body != nil {
				l.issues[i].Description = *body
			}
		}
	}
	if l.updated != nil {
		select {
		case l.updated <- struct{}{}:
		default:
		}
	}
	return nil
}

// titleObserver reports the first rendered frame containing the persisted title.
// Waiting for rendering avoids quitting between the editor write and async reload.
type titleObserver struct {
	seen   chan struct{}
	suffix string
}

func (o *titleObserver) Write(p []byte) (int, error) {
	text := o.suffix + string(p)
	if strings.Contains(text, "From child") {
		select {
		case o.seen <- struct{}{}:
		default:
		}
	}
	if len(text) > len("From child") {
		o.suffix = text[len(text)-len("From child"):]
	} else {
		o.suffix = text
	}
	return len(p), nil
}

func editorModel(t *testing.T, loader *editorLoader) model {
	t.Helper()
	m := legacyModel(context.Background(), loader)
	updated, _ := m.Update(m.load()())
	return updated.(model)
}

func openTestEditor(t *testing.T, m model) (model, tea.Cmd) {
	t.Helper()
	t.Setenv("EDITOR", "'"+os.Args[0]+"' -test.run=TestEditorProcessHelper -- 'argument with spaces'")
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	m = updated.(model)
	if cmd == nil || !m.editing || !m.watchPaused || m.editPath == "" || m.editIssue.ID != m.selectedID() {
		t.Fatalf("editor was not prepared or watcher kept running: editing=%v paused=%v path=%q feedback=%q", m.editing, m.watchPaused, m.editPath, m.editError)
	}
	t.Cleanup(func() { os.Remove(m.editPath) })
	return m, cmd
}

// The test binary can act as a real editor without relying on a shell. Bubble
// Tea launches it with the exact argument vector configured by the test.
func TestEditorProcessHelper(t *testing.T) {
	if os.Getenv("BDV_EDITOR_HELPER") == "" {
		return
	}
	args := os.Args
	if args[len(args)-2] != "argument with spaces" {
		os.Exit(18)
	}
	path := args[len(args)-1]
	if err := os.WriteFile(path, []byte("Title: From child\n\nDescription:\nSaved by child\n"), 0600); err != nil {
		os.Exit(19)
	}
	os.Exit(0)
}

func TestEditorArgsAndUnavailableLoader(t *testing.T) {
	for _, tt := range []struct {
		spec    string
		want    []string
		invalid bool
	}{
		{`nvim -u 'file with spaces' -c "set number"`, []string{"nvim", "-u", "file with spaces", "-c", "set number"}, false},
		{`'some path/editor' a\ b "x\\y"`, []string{"some path/editor", "a b", `x\y`}, false},
		{`editor '`, nil, true},
		{`""`, nil, true},
		{`editor trailing\`, nil, true},
	} {
		got, err := parseEditorArgs(tt.spec)
		if (err != nil) != tt.invalid || !equalStrings(got, tt.want) {
			t.Errorf("%q: got %q, err %v; want %q invalid=%v", tt.spec, got, err, tt.want, tt.invalid)
		}
	}
	m := navigationModel([]beads.Issue{{ID: "a", Title: "Original"}})
	m = navigate(m, "e")
	if !strings.Contains(m.View(), "loader does not support bd update") || m.editing || m.watchPaused {
		t.Fatalf("non-updatable loader did not give a useful error: %q", m.View())
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestEditorFallbackAndInvalidConfiguration(t *testing.T) {
	loader := &editorLoader{issues: []beads.Issue{{ID: "a", Title: "Original"}}}
	m := editorModel(t, loader)
	t.Setenv("EDITOR", "definitely-not-an-editor-bdv")
	m = navigate(m, "e")
	if !strings.Contains(m.View(), "$EDITOR") || !strings.Contains(m.View(), "not found") || m.editing {
		t.Fatalf("missing editor: %q", m.View())
	}
	t.Setenv("EDITOR", "nvim '")
	m = navigate(m, "e")
	if !strings.Contains(m.View(), "Invalid $EDITOR") || m.editing {
		t.Fatalf("invalid editor: %q", m.View())
	}
	// $VISUAL takes precedence over the documented vi fallback when EDITOR is empty.
	t.Setenv("EDITOR", "")
	t.Setenv("VISUAL", "definitely-not-a-visual-bdv")
	m = navigate(m, "e")
	if !strings.Contains(m.View(), "$VISUAL") {
		t.Fatalf("visual fallback: %q", m.View())
	}
}

func TestEditorHandoffAndPersistence(t *testing.T) {
	long := strings.Repeat("Old details\n\n", 35)
	revised := strings.Repeat("New body\n\n", 35)
	loader := &editorLoader{issues: []beads.Issue{{ID: "a", Title: "Root"}, {ID: "b", Parent: "a", Title: "Original", Description: long}}}
	m := editorModel(t, loader)
	m = navigate(m, "w")
	m = navigate(m, "W")
	m = navigate(m, "j")
	m.detailsScroll = 3
	m, cmd := openTestEditor(t, m)
	path := m.editPath
	// The returned command asks Bubble Tea to release the terminal, run the
	// process and restore the terminal. Executing the command just queues it.
	if msg := cmd(); msg == nil {
		t.Fatal("missing terminal-handoff command")
	}
	if _, duplicate := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}}); duplicate != nil {
		t.Fatal("opened a second editor")
	}
	if updated, stale := m.Update(watchTickMsg{generation: m.watchGeneration - 1, id: m.watchTickID}); stale != nil || updated.(model).loadPending {
		t.Fatal("watcher ran during editor handoff")
	}
	if err := os.WriteFile(m.editPath, []byte("Title: Revised\n\nDescription:\n"+revised), 0600); err != nil {
		t.Fatal(err)
	}
	updated, persist := m.Update(editorExitMsg{})
	m = updated.(model)
	if persist == nil || loader.updates != 0 || !m.editing || !m.watchPaused {
		t.Fatal("update blocked the event loop or watcher resumed before persistence")
	}
	updated, reload := m.Update(persist())
	m = updated.(model)
	if loader.updates != 1 || loader.id != "b" || loader.title == nil || *loader.title != "Revised" || loader.body == nil || *loader.body != revised {
		t.Fatalf("wrong bd update: %+v", loader)
	}
	if reload == nil || m.watchPaused || m.editing || !m.watchTickPending || m.focusRootID != "a" {
		t.Fatal("watcher and focus not restored")
	}
	if m.editPath != "" {
		t.Fatal("finished editor still owns its document")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("processed document remains: %v", err)
	}
	batch := reload().(tea.BatchMsg)
	updated, _ = m.Update(batch[0]())
	m = updated.(model)
	if m.selectedID() != "b" || m.rows[1].Issue.Title != "Revised" || m.focusRootID != "a" || m.detailsScroll != 3 {
		t.Fatalf("selection or refreshed issue lost: %+v", m)
	}
}

func TestEditorDiskSemanticsAndRecovery(t *testing.T) {
	for _, tt := range []struct {
		name, text       string
		exit             error
		updateErr        error
		changes, recover bool
	}{
		{"q unchanged", "", nil, nil, false, false},
		{"wq changed", "Title: Saved\n\nDescription:\nOld", nil, nil, true, false},
		{"nonzero", "Title: Saved\n\nDescription:\nOld", errors.New("exit status 8"), nil, false, true},
		{"invalid file", "Not a document", nil, nil, false, true},
		{"bd failure", "Title: Saved\n\nDescription:\nOld", nil, errors.New("bd unavailable"), false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			loader := &editorLoader{issues: []beads.Issue{{ID: "a", Title: "Old", Description: "Old"}}, updateErr: tt.updateErr}
			m, _ := openTestEditor(t, editorModel(t, loader))
			path := m.editPath
			if tt.text != "" {
				if err := os.WriteFile(path, []byte(tt.text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			updated, cmd := m.Update(editorExitMsg{err: tt.exit})
			m = updated.(model)
			if tt.exit == nil {
				if !m.watchPaused || cmd == nil || loader.updates != 0 {
					t.Fatal("CLI update was synchronous")
				}
				updated, cmd = m.Update(cmd())
				m = updated.(model)
			}
			if cmd == nil || m.watchPaused || m.editing || (loader.updates == 1) != tt.changes && tt.updateErr == nil {
				t.Fatalf("wrong update/resume behavior: calls=%d state=%+v", loader.updates, m)
			}
			_, err := os.Stat(path)
			if tt.recover {
				if err != nil || !strings.Contains(m.editError, path) || !strings.Contains(m.View(), "retained") {
					t.Fatalf("edited file not recoverable: %v %q", err, m.View())
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unchanged/updated file was not removed: %v", err)
			}
		})
	}
}

func TestEditorPauseCancelsStaleLoadBeforePostEditRefresh(t *testing.T) {
	loader := &editorLoader{issues: []beads.Issue{{ID: "a", Title: "A"}}}
	m := editorModel(t, loader)
	m = navigate(m, "w")
	staleCtx, cancel := context.WithCancel(context.Background())
	m.loadCancel, m.loadPending = cancel, true
	staleGeneration := m.watchGeneration
	m, _ = openTestEditor(t, m)
	select {
	case <-staleCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("in-flight load not canceled")
	}
	updated, _ := m.Update(loadedMsg{generation: staleGeneration, issues: []beads.Issue{{ID: "stale"}}})
	m = updated.(model)
	if m.selectedID() != "a" || m.loadPending {
		t.Fatal("stale load overwrote editor-era state")
	}
	updated, cmd := m.Update(editorExitMsg{})
	updated, reload := updated.Update(cmd())
	m = updated.(model)
	if reload == nil || !m.loadPending || m.watchEnabled || m.watchTickPending {
		t.Fatal("post-edit refresh not started")
	}
	batch := reload().(tea.BatchMsg)
	updated, _ = m.Update(batch[0]())
	m = updated.(model)
	if m.selectedID() != "a" || m.rows[0].Issue.Title != "A" || m.watchEnabled || m.watchTickPending {
		t.Fatal("post-edit state not reconciled")
	}
}

// Running Bubble Tea itself verifies that ExecProcess releases and restores
// the program's input around an actual child process. With a PTY this also
// exercises the real terminal state; otherwise a regular file supplies input.
func TestEditorHandoffRealProgram(t *testing.T) {
	if os.Getenv("BDV_NVIM_SMOKE") == "" {
		t.Setenv("BDV_EDITOR_HELPER", "1")
	} else if !term.IsTerminal(int(os.Stdin.Fd())) {
		t.Skip("Neovim smoke requires a PTY")
	} else if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("Neovim is not installed")
	}
	input := os.Stdin
	if !term.IsTerminal(int(input.Fd())) {
		var err error
		input, err = os.CreateTemp(t.TempDir(), "editor-input")
		if err != nil {
			t.Fatal(err)
		}
		defer input.Close()
	}
	notice := make(chan struct{}, 1)
	loader := &editorLoader{issues: []beads.Issue{{ID: "a", Title: "Original"}}, updated: notice}
	m := editorModel(t, loader)
	if os.Getenv("BDV_NVIM_SMOKE") != "" {
		t.Setenv("EDITOR", `nvim -es -n -c ':%s/Original/From child/' -c wq`)
	} else {
		t.Setenv("EDITOR", "'"+os.Args[0]+"' -test.run=TestEditorProcessHelper -- 'argument with spaces'")
	}
	output := &titleObserver{seen: make(chan struct{}, 1)}
	program := tea.NewProgram(m, tea.WithInput(input), tea.WithOutput(output), tea.WithoutSignalHandler())
	type result struct {
		final tea.Model
		err   error
	}
	done := make(chan result, 1)
	go func() {
		final, err := program.Run()
		done <- result{final, err}
	}()
	program.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	select {
	case <-notice:
	case r := <-done:
		t.Fatalf("editor quit before update: %v", r.err)
	case <-time.After(5 * time.Second):
		program.Kill()
		select {
		case r := <-done:
			t.Fatalf("real editor process did not finish: error=%v state=%+v", r.err, r.final)
		case <-time.After(time.Second):
			t.Fatal("real editor process stalled during terminal handoff")
		}
	}
	select {
	case <-output.seen:
	case r := <-done:
		t.Fatalf("editor quit before updated issue appeared: %v", r.err)
	case <-time.After(5 * time.Second):
		program.Kill()
		t.Fatal("terminal did not render persisted issue after editor exit")
	}
	program.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		final := r.final.(model)
		if final.rows[0].Issue.Title != "From child" || final.selectedID() != "a" {
			t.Fatalf("terminal did not restore updated issue: %+v", final)
		}
	case <-time.After(5 * time.Second):
		program.Kill()
		t.Fatal("terminal was not restored after editor exit")
	}
}

func TestEditorLaunchFailureRetainsFileAndRestoresProgram(t *testing.T) {
	editor := filepath.Join(t.TempDir(), "bad-editor")
	if err := os.WriteFile(editor, []byte("#!/no-such-editor-bdv\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", editor)
	documentDir := t.TempDir()
	t.Setenv("TMPDIR", documentDir)
	input, err := os.CreateTemp(t.TempDir(), "editor-input")
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	loader := &editorLoader{issues: []beads.Issue{{ID: "a", Title: "Original"}}}
	m := editorModel(t, loader)
	program := tea.NewProgram(m, tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	type result struct {
		final tea.Model
		err   error
	}
	done := make(chan result, 1)
	go func() {
		final, err := program.Run()
		done <- result{final, err}
	}()
	program.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	deadline := time.After(5 * time.Second)
	var document string
	for document == "" {
		entries, err := os.ReadDir(documentDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "bdv-issue-") {
				document = filepath.Join(documentDir, entry.Name())
				break
			}
		}
		if document != "" {
			break
		}
		select {
		case <-deadline:
			program.Kill()
			t.Fatal("editor document was never prepared")
		case <-time.After(10 * time.Millisecond):
		}
	}
	deadline = time.After(5 * time.Second)
	for {
		program.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
		select {
		case r := <-done:
			if r.err != nil {
				t.Fatal(r.err)
			}
			final := r.final.(model)
			if loader.updates != 0 || !strings.Contains(final.editError, document) || !strings.Contains(final.editError, "editor exited") || final.watchPaused {
				t.Fatalf("launch failure did not restore TUI or expose recovery path: %+v", final)
			}
			if _, err := os.Stat(document); err != nil {
				t.Fatalf("editor document not retained: %v", err)
			}
			return
		case <-deadline:
			program.Kill()
			t.Fatal("launch failure did not restore program control")
		case <-time.After(20 * time.Millisecond):
		}
	}
}
