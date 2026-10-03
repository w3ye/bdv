package app

import (
	"strings"
	"testing"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestPaletteOwnsInputAndRestoresIssueState(t *testing.T) {
	issues := []beads.Issue{
		{ID: "parent", Title: "Parent", IssueType: "task", Status: "open", Description: strings.Repeat("details\n", 50)},
		{ID: "child", Title: "Child", IssueType: "task", Status: "open", Parent: "parent"},
	}
	m := modalModel(issues, loaderFunc(nil))
	m.width, m.height = 80, 12
	m = navigate(m, "/")
	m = navigate(m, "P")
	m, _ = modalKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = navigate(m, "w")
	m = navigate(m, "d")
	m.pendingG = true
	m.hoveredID = "child"
	selected, details, scroll, focus, query, hovered := m.selectedID(), m.detailsScroll, m.scroll, m.focusRootID, m.searchQuery, m.hoveredID
	m = navigate(m, "?")
	if !m.paletteOpen || !strings.Contains(ansi.Strip(m.View()), "KEY PALETTE") {
		t.Fatal("? did not open the palette")
	}
	for _, key := range []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune("q")}, {Type: tea.KeyRunes, Runes: []rune("r")},
		{Type: tea.KeyRunes, Runes: []rune("f")}, {Type: tea.KeyRunes, Runes: []rune("c")},
		{Type: tea.KeyRunes, Runes: []rune("/")}, {Type: tea.KeyRunes, Runes: []rune("n")},
		{Type: tea.KeyRunes, Runes: []rune("z")}, {Type: tea.KeyRunes, Runes: []rune("w")},
		{Type: tea.KeyCtrlC}, {Type: tea.KeyDown}, {Type: tea.KeyPgDown},
	} {
		var cmd tea.Cmd
		m, cmd = modalKey(m, key)
		if cmd != nil || !m.paletteOpen || m.quitting || m.searching || m.filterArmed || m.statusArmed || m.creationOpen || m.loadPending {
			t.Fatalf("%s leaked into background while palette open", key.String())
		}
	}
	updated, cmd := m.Update(tea.MouseMsg{X: 2, Y: 4, Action: tea.MouseActionMotion})
	m = updated.(model)
	if cmd != nil || m.selectedID() != selected {
		t.Fatal("mouse hover reached underlying issues")
	}
	if m.paletteScroll == 0 {
		t.Fatal("navigation did not scroll the palette")
	}
	m, cmd = modalKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if cmd != nil || m.paletteOpen || m.selectedID() != selected || m.detailsScroll != details || m.scroll != scroll || m.focusRootID != focus || m.searchQuery != query || m.hoveredID != hovered || !m.pendingG {
		t.Fatalf("palette changed underlying issue/search/focus/selection state: %+v", m)
	}
	m = navigate(m, "?")
	m = navigate(m, "?")
	if m.paletteOpen || m.quitting {
		t.Fatal("? did not close palette")
	}
	m = navigate(m, "/")
	m = navigate(m, "?")
	if m.paletteOpen || m.searchInput != "?" {
		t.Fatal("? must be literal text in search")
	}
}

func TestPaletteReflowsAndAllModeKeysAreReachable(t *testing.T) {
	m := modalModel([]beads.Issue{{ID: "a", Title: "One", IssueType: "task", Status: "open"}}, loaderFunc(nil))
	for _, size := range [][2]int{{80, 12}, {22, 7}, {12, 5}, {1, 2}} {
		updated, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m = navigate(updated.(model), "?")
		var visited strings.Builder
		for offset := 0; ; {
			view := ansi.Strip(m.View())
			visited.WriteString(view)
			visited.WriteByte('\n')
			lines := strings.Split(m.View(), "\n")
			if len(lines) != size[1] {
				t.Fatalf("%dx%d: got %d lines", size[0], size[1], len(lines))
			}
			for _, line := range lines {
				if ansi.StringWidth(line) != size[0] {
					t.Fatalf("%dx%d: line width %d: %q", size[0], size[1], ansi.StringWidth(line), line)
				}
			}
			m, _ = modalKey(m, tea.KeyMsg{Type: tea.KeyPgDown})
			if m.paletteScroll == offset {
				break
			}
			offset = m.paletteScroll
		}
		if size[0] >= 22 {
			for _, expected := range []string{"after c", "after f", "field jump letters", "CREATE FIELD", "SEARCH", "METADATA", "LABELS", "DELETE", "j  next issue", "c  closed", "a  all", "i  ID"} {
				if !strings.Contains(visited.String(), expected) {
					t.Errorf("%dx%d: %q not reachable in palette", size[0], size[1], expected)
				}
			}
		}
		m = navigate(m, "?")
		if m.paletteOpen {
			t.Fatalf("%dx%d: close failed", size[0], size[1])
		}
	}
}

func TestPaletteExplainsUnavailableIssueActions(t *testing.T) {
	m := modalModel(nil, loaderFunc(nil))
	content := strings.Join(m.paletteContent(80), "\n")
	for _, want := range []string{"m  metadata (needs loaded issue)", "STATUS — after c · 1 second · select a loaded issue first", "FILTER — after f · 1 second"} {
		if !strings.Contains(content, want) {
			t.Errorf("empty project palette omitted %q", want)
		}
	}
}
