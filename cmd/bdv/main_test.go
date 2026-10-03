package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"bdv/internal/app"
)

func TestCLIHelpUsesBindingCatalog(t *testing.T) {
	for _, arg := range []string{"-h", "--help"} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		old := os.Stdout
		os.Stdout = w
		runErr := run([]string{arg})
		_ = w.Close()
		os.Stdout = old
		output, readErr := io.ReadAll(r)
		_ = r.Close()
		if runErr != nil || readErr != nil {
			t.Fatalf("%s: %v / %v", arg, runErr, readErr)
		}
		text := string(output)
		if !strings.Contains(text, app.BindingHelp()) || !strings.Contains(text, "Keyboard ownership:") || strings.Contains(text, "n/N") {
			t.Fatalf("%s help is stale or omits catalog: %s", arg, text)
		}
	}
}
