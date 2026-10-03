package app

import (
	"strings"
	"testing"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
)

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
