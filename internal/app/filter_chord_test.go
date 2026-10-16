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

func filterKey(m model, key string) (model, tea.Cmd) {
	next, cmd := m.Update(statusKey(key))
	return next.(model), cmd
}

func TestFilterChordChoicesSelectionAndWatch(t *testing.T) {
	issues := []beads.Issue{{ID: "a", IssueType: "task", Status: "open"}, {ID: "b", IssueType: "bug", Status: "blocked"}, {ID: "c", IssueType: "task", Status: "closed"}, {ID: "e", IssueType: "feature", Status: "open"}, {ID: "i", IssueType: "feature", Status: "in_progress", Description: strings.Repeat("detail line\n", 40)}}
	for _, tc := range []struct {
		key  string
		want issueFilter
		id   string
	}{{"a", filterAll, "a"}, {"o", filterOpen, "a"}, {"b", filterBlocked, "b"}, {"c", filterClosed, "c"}, {"i", filterInProgress, "i"}} {
		t.Run(tc.key, func(t *testing.T) {
			m := navigationModel(issues)
			m, tick := filterKey(m, "f")
			if tick == nil || !m.filterArmed || !strings.Contains(m.View(), "FILTER · a all · o open · b blocked · c closed · i in_progress") || m.focusRootID != "" || m.watchTickPending {
				t.Fatal("f did not arm visible filter choices independently of focus/watch")
			}
			m, cmd := filterKey(m, tc.key)
			if cmd != nil || m.filterArmed || m.filter != tc.want || m.selectedID() != tc.id || m.focusRootID != "" || m.watchTickPending || len(m.issues) != len(issues) {
				t.Fatalf("choice %q failed to project while preserving source/watch: filter=%v selected=%q", tc.key, m.filter, m.selectedID())
			}
			if tc.key == "o" {
				assertFilterIDs(t, m.scopeRows, "a", "e")
			}
		})
	}
	m := navigationModel(issues)
	m.height = 8
	m = navigate(m, "G")
	m.detailsScroll = 2
	m, _ = filterKey(m, "f")
	m, _ = filterKey(m, "i")
	if m.selectedID() != "i" || m.detailsScroll != 2 {
		t.Fatalf("matching selection/details lost: selected=%q details=%d", m.selectedID(), m.detailsScroll)
	}
	m = navigationModel(issues)
	m, _ = filterKey(m, "w")
	if m.focusRootID != "a" || m.watchEnabled || m.watchTickPending {
		t.Fatal("w focused issue but changed watch state")
	}
	m, _ = filterKey(m, "W")
	if !m.watchEnabled || !m.watchTickPending {
		t.Fatal("W did not start watch")
	}
	generation, id := m.watchGeneration, m.watchTickID
	m, _ = filterKey(m, "f")
	m, _ = filterKey(m, "b")
	if m.focusRootID != "a" || !m.watchTickPending || m.watchGeneration != generation || m.watchTickID != id {
		t.Fatal("filter change restarted or disabled focused watch")
	}
	m, _ = filterKey(m, "w")
	if m.focusRootID != "" || !m.watchEnabled || !m.watchTickPending {
		t.Fatal("w changed watch after exit from focus")
	}
}

func TestFilterChordCancellationDeadlineAndGeneration(t *testing.T) {
	for _, key := range []string{"esc", "x", "w", "q", "f"} {
		m := navigationModel([]beads.Issue{{ID: "a", IssueType: "task", Status: "open"}})
		m.setFilter(filterOpenTrees)
		m, _ = filterKey(m, "f")
		m, cmd := filterKey(m, key)
		if cmd != nil || m.filterArmed || m.filter != filterOpenTrees || m.focusRootID != "" || m.quitting {
			t.Fatalf("%q escaped filter chord: cmd=%v armed=%t filter=%v focus=%q quitting=%t", key, cmd, m.filterArmed, m.filter, m.focusRootID, m.quitting)
		}
	}
	m := navigationModel([]beads.Issue{{ID: "a", IssueType: "task", Status: "open"}})
	m.setFilter(filterOpenTrees)
	m, _ = filterKey(m, "f")
	m.filterDeadline = time.Now().Add(-time.Millisecond)
	m, _ = filterKey(m, "a")
	if m.filter != filterOpenTrees || m.filterArmed {
		t.Fatal("choice past deadline changed filter")
	}
	m, _ = filterKey(m, "f")
	stale := m.filterGeneration
	m, _ = filterKey(m, "esc")
	m, _ = filterKey(m, "f")
	next, _ := m.Update(filterTickMsg{generation: stale})
	m = next.(model)
	if !m.filterArmed {
		t.Fatal("stale timer cancelled new chord")
	}
	next, _ = m.Update(filterTickMsg{generation: m.filterGeneration})
	m = next.(model)
	if m.filterArmed || m.filter != filterOpenTrees {
		t.Fatal("current timer failed to cancel chord")
	}
	m, tick := filterKey(m, "f")
	started := time.Now()
	next, _ = m.Update(tick())
	m = next.(model)
	if m.filterArmed || time.Since(started) < 900*time.Millisecond {
		t.Fatal("tea.Tick did not wait one second")
	}
	m, _ = filterKey(m, "f")
	m, quit := filterKey(m, "ctrl+c")
	if !m.quitting || quit == nil || m.filterArmed {
		t.Fatal("Ctrl+C did not quit armed chord")
	}
}

func TestFilterChordClearsRevealEvenForSameFilter(t *testing.T) {
	for _, tc := range []struct {
		key    string
		filter issueFilter
		status string
	}{
		{"a", filterAll, "open"}, {"o", filterOpen, "open"}, {"b", filterBlocked, "blocked"}, {"c", filterClosed, "closed"}, {"i", filterInProgress, "in_progress"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			m := filteredModel([]beads.Issue{{ID: "root", Status: "deferred"}, {ID: "child", Parent: "root", Status: tc.status}, {ID: "outside", Status: tc.status}})
			m.setFilter(tc.filter)
			if !m.selectScopedIssue("child") {
				t.Fatal("missing fixture child")
			}
			m = navigate(m, "P")
			assertFilterIDs(t, m.rows, "root", "child")
			if m.treeRootID != "root" || m.selectedID() != "root" {
				t.Fatal("P unavailable in explicit filter")
			}
			m, _ = filterKey(m, "f")
			m, _ = filterKey(m, "esc")
			if m.treeRootID != "root" {
				t.Fatal("cancelled chord cleared reveal")
			}
			m, _ = filterKey(m, "f")
			m, _ = filterKey(m, tc.key)
			if m.treeRootID != "" || m.filter != tc.filter || !m.rowContains("outside") {
				t.Fatal("same-filter choice failed to clear reveal")
			}
			if tc.filter != filterAll && m.rowContains("root") {
				t.Fatal("cleared reveal still bypasses status filter")
			}
		})
	}
}

func TestFilterChordModalIsolation(t *testing.T) {
	for _, mode := range []string{"search", "creation", "labels", "metadata", "delete", "editing"} {
		m := navigationModel([]beads.Issue{{ID: "a", IssueType: "task", Status: "open"}})
		m.setFilter(filterOpenTrees)
		switch mode {
		case "search":
			m.searching = true
		case "creation":
			m.creationOpen = true
			m.creation = newCreationForm()
		case "labels":
			m.labelsOpen = true
		case "metadata":
			m.metadataOpen = true
		case "delete":
			m.deleteOpen = true
		case "editing":
			m.editing = true
		}
		m, _ = filterKey(m, "f")
		m, _ = filterKey(m, "a")
		if m.filterArmed || m.filter != filterOpenTrees || m.focusRootID != "" {
			t.Fatalf("filter chord leaked through %s: armed=%t filter=%v focus=%q", mode, m.filterArmed, m.filter, m.focusRootID)
		}
	}
}

// This optional smoke exercises the actual bd adapter through a running TUI.
func TestRealBDFilterChordProgram(t *testing.T) {
	dir := os.Getenv("BDV_TEST_ISOLATED_BEADS_PROJECT")
	if dir == "" {
		t.Skip("set BDV_TEST_ISOLATED_BEADS_PROJECT to an initialized disposable project")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	systemTmp, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(resolved, tmp+string(os.PathSeparator)) && !strings.HasPrefix(resolved, systemTmp+string(os.PathSeparator)) {
		t.Fatal("smoke requires disposable project under temporary directory")
	}
	if _, err := exec.LookPath("bd"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := beads.NewClient(dir)
	id, err := client.Create(ctx, beads.CreateRequest{Title: "bdv filter chord TUI smoke"})
	if err != nil {
		t.Fatal(err)
	}
	if output, err := exec.CommandContext(ctx, "bd", "-C", dir, "--sandbox", "create", "--type", "feature", "--title", "bdv open feature filter smoke", "--json").CombinedOutput(); err != nil {
		t.Fatalf("create open feature: %v: %s", err, output)
	}
	allIssues, err := client.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	featureID := ""
	for _, issue := range allIssues {
		if issue.Title == "bdv open feature filter smoke" {
			featureID = issue.ID
			break
		}
	}
	if featureID == "" {
		t.Fatal("created open feature not returned by bd")
	}
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	ready := make(chan model, 1)
	keys := make(chan model, 1)
	done := make(chan error, 1)
	program := tea.NewProgram(filterProgram{model: newModel(ctx, client), ready: ready, keys: keys}, tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	go func() { _, e := program.Run(); done <- e }()
	defer program.Kill()
	await := func(ch <-chan model) model {
		t.Helper()
		select {
		case m := <-ch:
			return m
		case <-ctx.Done():
			t.Fatal("filter TUI timed out")
			return model{}
		}
	}
	send := func(key byte) model {
		t.Helper()
		if _, e := writer.Write([]byte{key}); e != nil {
			t.Fatal(e)
		}
		return await(keys)
	}
	m := await(ready)
	for i := 0; m.selectedID() != id && i < len(m.rows); i++ {
		m = send('j')
	}
	if m.selectedID() != id {
		t.Fatalf("new issue %q not selectable", id)
	}
	if !m.rowContains(featureID) || !m.rowContains(id) {
		t.Fatal("default open-trees view excluded an open standalone root")
	}
	m = send('f')
	if !m.filterArmed || m.focusRootID != "" || !strings.Contains(m.View(), "FILTER · a all") {
		t.Fatal("terminal f failed to arm filter")
	}
	m = send('o')
	if m.filter != filterOpen || !m.rowContains(featureID) || !m.rowContains(id) || m.selectedID() != id {
		t.Fatal("terminal fo did not show open feature and task while retaining selection")
	}
	m = send('f')
	m = send('a')
	if m.filter != filterAll || m.selectedID() != id || m.focusRootID != "" {
		t.Fatalf("terminal fa failed: filter=%v selected=%q focus=%q", m.filter, m.selectedID(), m.focusRootID)
	}
	m = send('w')
	if m.focusRootID != id || m.watchEnabled || m.watchTickPending {
		t.Fatal("terminal w changed watch")
	}
	m = send('w')
	if m.focusRootID != "" || m.watchEnabled || m.watchTickPending {
		t.Fatal("terminal w failed to exit focus")
	}
	m = send('W')
	if !m.watchEnabled || !m.watchTickPending || m.focusRootID != "" {
		t.Fatal("terminal W did not enable full-view watch")
	}
	m = await(ready)
	if m.loadPending || m.selectedID() != id || m.filter != filterAll {
		t.Fatal("live bd reload lost current view")
	}
	m = send('W')
	if m.watchEnabled || m.watchTickPending || m.selectedID() != id {
		t.Fatal("terminal W did not stop watch and retain view")
	}
	m = send('q')
	if !m.quitting {
		t.Fatal("terminal q failed to quit")
	}
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-ctx.Done():
		t.Fatal("TUI did not quit")
	}
}

type filterProgram struct {
	model
	ready, keys chan model
}

func (p filterProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := p.model.Update(msg)
	p.model = next.(model)
	switch msg.(type) {
	case loadedMsg:
		if p.model.hasLoaded {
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
