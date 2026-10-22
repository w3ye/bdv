package app

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
)

// Exercise Bubble Tea's terminal-byte decoder, which emits KeySpace rather
// than the KeyRunes messages used by most navigation fixtures.
type spaceInputProgram struct{ model }

func (p spaceInputProgram) Init() tea.Cmd { return nil }

func (p spaceInputProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := p.model.Update(msg)
	p.model = next.(model)
	if _, ok := msg.(tea.KeyMsg); ok {
		return p, tea.Quit
	}
	return p, cmd
}

func TestTerminalSpaceMarksCursor(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	p := tea.NewProgram(spaceInputProgram{navigationModel([]beads.Issue{{ID: "a"}})},
		tea.WithContext(ctx), tea.WithInput(strings.NewReader(" ")), tea.WithOutput(io.Discard),
		tea.WithoutRenderer(), tea.WithoutSignalHandler())
	final, err := p.Run()
	if err != nil {
		t.Fatal(err)
	}
	assertMarked(t, final.(spaceInputProgram).model, "a")
}

func TestBindingCatalogModeRoutingAndPresentation(t *testing.T) {
	for _, mode := range []BindingMode{ModeNormal, ModeSearch, ModeMetadata, ModeCreation, ModeCreationField, ModeLabels, ModeDelete, ModeStatus, ModeFilter, ModeEditor} {
		seen := make(map[string]bool)
		for _, binding := range Bindings(mode) {
			if binding.Key == "" || binding.Label == "" || binding.Group == "" || binding.Action == "" || seen[binding.Key] {
				t.Fatalf("invalid or duplicate binding in %s: %+v", mode, binding)
			}
			seen[binding.Key] = true
			if got := BindingAction(mode, binding.Key); got != binding.Action {
				t.Fatalf("%s %s dispatch = %q; want %q", mode, binding.Key, got, binding.Action)
			}
			if !strings.Contains(BindingHelp(), binding.Key+" — "+binding.Label) {
				t.Fatalf("help omits %s %s", mode, binding.Key)
			}
			if binding.Key != "ctrl+c" && !strings.Contains(BindingSummary(mode), " · "+binding.Key+" "+binding.Label) {
				t.Fatalf("footer omits %s %s", mode, binding.Key)
			}
		}
	}
	if BindingAction(ModeNormal, "n") != "create" || BindingAction(ModeNormal, "N") != "" || BindingAction(ModeNormal, "]") != "next-match" || BindingAction(ModeNormal, "[") != "previous-match" {
		t.Fatal("normal search/creation bindings are stale")
	}
	if BindingAction(ModeSearch, "n") != "" || BindingAction(ModeLabels, "q") != "" || BindingAction(ModeCreationField, "z") != "" {
		t.Fatal("text entry improperly exposes normal shortcuts")
	}
	if status, ok := statusChordChoice("c"); !ok || status != "closed" {
		t.Fatal("status choice diverges from catalog")
	}
	if filter, ok := filterChordChoice("a"); !ok || filter != filterAll {
		t.Fatal("filter choice diverges from catalog")
	}
}

func TestSpaceOwnership(t *testing.T) {
	for _, owner := range []string{"normal", "search", "labels", "creation field", "creation", "delete", "metadata", "editor", "palette", "status", "filter", "gg", "loading", "empty"} {
		t.Run(owner, func(t *testing.T) {
			m := navigationModel([]beads.Issue{{ID: "a"}})
			switch owner {
			case "search":
				m.searching = true
			case "labels":
				m.labelsOpen = true
			case "creation", "creation field":
				m.creationOpen = true
				m.creation = newCreationForm()
				if owner == "creation field" {
					m.creation.focused = createTitle
				}
			case "delete":
				m.deleteOpen = true
			case "metadata":
				m.metadataOpen = true
			case "editor":
				m.editing = true
			case "palette":
				m.paletteOpen = true
			case "status":
				m.statusArmed, m.statusDeadline = true, time.Now().Add(time.Second)
			case "filter":
				m.filterArmed, m.filterDeadline = true, time.Now().Add(time.Second)
			case "gg":
				m = navigate(m, "g")
			case "loading":
				m.loading = true
			case "empty":
				m = navigationModel(nil)
			}
			m = markCursor(m)
			if owner == "normal" {
				assertMarked(t, m, "a")
			} else {
				assertMarked(t, m)
			}
			if owner == "search" && m.searchInput != " " || owner == "labels" && m.labelsInput != " " || owner == "creation field" && m.creation.values[createTitle] != " " {
				t.Fatal("Space was not inserted into the active field")
			}
			if owner == "delete" && m.deleteInput != " " {
				t.Fatal("Space was not inserted into delete confirmation")
			}
		})
	}
}

func TestNormalFooterUsesCatalogAndSearchTypingOwnsKeys(t *testing.T) {
	m := navigationModel([]beads.Issue{{ID: "sample", Title: "sample", IssueType: "task", Status: "open"}})
	m.width, m.height = 800, 18
	if !strings.Contains(m.View(), normalBindingFooter) {
		t.Fatal("normal footer does not render the binding catalog")
	}
	m = navigate(m, "/")
	m = navigate(m, "n")
	if m.creationOpen || m.searchInput != "n" {
		t.Fatal("normal-mode creation key escaped search text input")
	}
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(model)
	m = navigate(m, "n")
	if !m.creationOpen || !strings.Contains(m.View(), creationBindingFooter) {
		t.Fatal("creation shortcut or its catalog footer missing")
	}
}
