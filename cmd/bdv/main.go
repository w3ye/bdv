package main

import (
	"context"
	"fmt"
	"os"

	"bdv/internal/app"
	"bdv/internal/beads"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "bdv:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: bdv [project-directory]")
	}
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(os.Stdout, "Usage: bdv [project-directory]\n\nLoads issues from the current directory by default. Initially shows open tasks; f then a/b/c/i within one second filters all/blocked/closed/in_progress issues (Esc cancels).\nKeys: j/k select; z collapse/expand hovered Issues parent (otherwise selected parent); d/u scroll Details half a viewport; D delete with confirmation; c then c/o/i/b within one second sets closed/open/in_progress/blocked (Esc cancels); m open metadata; n open creation form; / search; ]/[ matches; gg/G first/last; w focus (press again to exit); W toggle live watch on/off; @ parent; r retry / reload; q / Ctrl+C quit.\nBranches: ▾ expanded, ▸ collapsed; leaves do not collapse. The parent stays selected and visible; z in an input or modal belongs to that input.\nDeletion: D previews the exact selected issue and affected links; type its exact ID then Enter. If links are lost, type ORPHAN for incoming child/dependent links or LINKS for outgoing links only, then Enter. Esc cancels; no related issues are deleted.\nCreation form: I/T/D/P/S/L/A/E select fields; Enter/Esc leave a focused field; Ctrl+O inserts a description newline; Esc cancels from unfocused state. Enter in unfocused state validates and creates one task; blank ID lets bd generate it. E lists existing issues blocking the new task. Failed writes retain the editable form; inspect the project before retrying.\nMetadata is modal: j/k or arrows scroll by line; d/u or PgDn/PgUp scroll half a page; m/Esc closes; only Ctrl+C quits while open. The selected issue, Details scroll, and search/focus state remain unchanged when it closes.\nLive watch starts off; W enables periodic full-project reloads in any filter or focus, normally showing external changes within about two seconds. W again stops automatic reloads; r always reloads without changing watch preference. The Issues heading shows watch off/on/updating/error/paused, and failed reads retain the last good issues.\nHover over a visible Issues row to select it and target z in terminals with mouse motion support; borders, blank rows, footer and Details are not targets.")
		return nil
	}
	directory, err := os.Getwd()
	if len(args) == 1 {
		directory, err = args[0], nil
	}
	if err != nil {
		return fmt.Errorf("find current directory: %w", err)
	}
	return app.Run(context.Background(), beads.NewClient(directory))
}
