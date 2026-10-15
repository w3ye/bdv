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
		fmt.Fprint(os.Stdout, "Usage: bdv [project-directory]\n\nLoads issues from the current directory by default; initially shows the complete trees of open root issues.\nPress ? in NORMAL mode for the scrollable, grouped key palette (↑/↓ or j/k scroll; Page Up/Down page; Esc/? close). It shows pending c/f chords and creation field jumps without activating them. Text fields keep ? as text.\nKeyboard ownership: NORMAL is active outside prompts. SEARCH, METADATA, CREATE, LABELS and DELETE own input while open; CREATE FIELD owns typed characters after a field is selected. STATUS and FILTER own the next key for one second; an unrelated key cancels the chord. EDITOR hands keyboard input to the external editor. Ctrl+C quits in bdv-owned modes except while the palette owns input; editor shortcuts belong to the external process. Printable keys in text fields are text, never normal shortcuts.\n"+app.BindingHelp()+"\nHover over a visible Issues row to select it and target branch collapse when mouse-motion forwarding is enabled.\n")
		fmt.Fprint(os.Stdout, "Local auto-update: ./install.sh builds, publishes, and installs; ./install.sh --publish advances the local release. Each installed launcher checks that local channel, not the internet. See README.md.\n")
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
