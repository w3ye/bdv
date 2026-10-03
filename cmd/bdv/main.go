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
		fmt.Fprintln(os.Stdout, "Usage: bdv [project-directory]\n\nLoads issues from the current directory by default.\nKeys: j/k select; d/u scroll Details half a viewport; / search; n/N matches; gg/G first/last; f focus and watch (press again to exit); @ parent; r retry / reload; q / Ctrl+C quit.\nWhile focused, external bd changes refresh automatically, normally within about two seconds; the heading shows watch state and errors retain the last good issues.\nHover over an issue to select it in terminals with mouse motion support.")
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
