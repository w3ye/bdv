package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bdv/internal/beads"
)

type recordingIssueUpdater struct {
	calls       int
	id          string
	title       *string
	description *string
	err         error
}

func (u *recordingIssueUpdater) Update(_ context.Context, id string, title, description *string) error {
	u.calls++
	u.id, u.title, u.description = id, title, description
	return u.err
}

func TestEditableIssueDocumentChanges(t *testing.T) {
	original := beads.Issue{ID: "bdv-test", Title: "Old 🐚", Description: "  # Heading\n\n- a\n"}
	for _, tt := range []struct {
		name        string
		title       string
		description string
		wantUpdate  bool
		wantTitle   bool
		wantBody    bool
	}{
		{name: "unchanged", title: original.Title, description: original.Description},
		{name: "title only", title: "New café", description: original.Description, wantUpdate: true, wantTitle: true},
		{name: "description only", title: original.Title, description: "  ## 世界\n\n`code`\n\n", wantUpdate: true, wantBody: true},
		{name: "both", title: "Changed 🌈", description: "first line\nTitle: not a header\n\nDescription:\nlast", wantUpdate: true, wantTitle: true, wantBody: true},
		{name: "clear description", title: original.Title, description: "", wantUpdate: true, wantBody: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path, err := prepareIssueDocument(original)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Remove(path) })
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != documentPrefix+original.Title+descriptionMarker+original.Description {
				t.Fatalf("serialized content changed: %q", data)
			}
			if err := os.WriteFile(path, []byte(documentPrefix+tt.title+descriptionMarker+tt.description), 0600); err != nil {
				t.Fatal(err)
			}
			updater := &recordingIssueUpdater{}
			updated, err := persistIssueDocument(context.Background(), updater, original, path)
			if err != nil || updated != tt.wantUpdate || updater.calls != boolToInt(tt.wantUpdate) {
				t.Fatalf("updated=%v calls=%d err=%v", updated, updater.calls, err)
			}
			if tt.wantUpdate {
				if updater.id != original.ID || (updater.title != nil) != tt.wantTitle || (updater.description != nil) != tt.wantBody {
					t.Fatalf("incorrect update fields: %+v", updater)
				}
				if tt.wantTitle && *updater.title != tt.title || tt.wantBody && *updater.description != tt.description {
					t.Fatalf("update content changed: %+v", updater)
				}
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("processed document still exists: %v", err)
			}
		})
	}
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func TestEditableIssueDocumentInvalidRetained(t *testing.T) {
	issue := beads.Issue{ID: "bdv-test", Title: "Original", Description: "Do not lose this"}
	for _, tt := range []struct {
		name string
		text string
		want string
	}{
		{"missing title header", "Oops\n\nDescription:\nnew body", "Title: "},
		{"blank title", "Title:  \n\nDescription:\nnew body", "Title must not be blank"},
		{"missing separator", "Title: New\nDescription:\nnew body", "blank line"},
		{"missing description header", "Title: New\n\nnew body", "Description:"},
		{"malformed description header", "Title: New\n\nDescription: new body", "Description:"},
		{"truncated file", "Title: New", "missing blank line"},
		{"CRLF header", "Title: New\r\n\r\nDescription:\r\nnew body", "carriage returns"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path, err := prepareIssueDocument(issue)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Remove(path) })
			if err := os.WriteFile(path, []byte(tt.text), 0600); err != nil {
				t.Fatal(err)
			}
			updater := &recordingIssueUpdater{}
			updated, err := persistIssueDocument(context.Background(), updater, issue, path)
			if updated || err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), path) || updater.calls != 0 {
				t.Fatalf("updated=%v calls=%d err=%v", updated, updater.calls, err)
			}
			retained, err := os.ReadFile(path)
			if err != nil || string(retained) != tt.text {
				t.Fatalf("lost edited text: %q, %v", retained, err)
			}
		})
	}
}

func TestEditableIssueDocumentUpdateFailureRetainsRecovery(t *testing.T) {
	issue := beads.Issue{ID: "bdv-test", Title: "Old", Description: "old body"}
	path, err := prepareIssueDocument(issue)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(path) })
	newDocument := "Title: New\n\nDescription:\n# Keep this\n"
	if err := os.WriteFile(path, []byte(newDocument), 0600); err != nil {
		t.Fatal(err)
	}
	updater := &recordingIssueUpdater{err: context.DeadlineExceeded}
	updated, err := persistIssueDocument(context.Background(), updater, issue, path)
	if updated || !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), path) || updater.calls != 1 {
		t.Fatalf("updated=%v calls=%d err=%v", updated, updater.calls, err)
	}
	retained, err := os.ReadFile(path)
	if err != nil || string(retained) != newDocument {
		t.Fatalf("lost edited content on update error: %q, %v", retained, err)
	}
	updater.err = nil
	updated, err = persistIssueDocument(context.Background(), updater, issue, path)
	if err != nil || !updated || updater.calls != 2 {
		t.Fatalf("retry failed: updated=%v calls=%d err=%v", updated, updater.calls, err)
	}
}

func TestEditableIssueDocumentRealBDRoundTrip(t *testing.T) {
	bd, err := exec.LookPath("bd")
	if err != nil {
		t.Skip("bd CLI not installed")
	}
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	project := filepath.Join(root, "fixture")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	// A broken local bd installation must fail visibly instead of hanging the
	// entire test suite; all commands use this isolated project and sandbox.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	run := func(args ...string) string {
		t.Helper()
		command := exec.CommandContext(ctx, bd, args...)
		command.Dir = project
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("bd %s: %v (context: %v): %s", args[0], err, ctx.Err(), output)
		}
		return strings.TrimSpace(string(output))
	}
	run("--sandbox", "init", "--non-interactive", "--skip-agents", "--skip-hooks", "-p", "bdvedit")
	id := run("-C", project, "--sandbox", "create", "--silent", "--title", "Initial", "--description", "first")
	client := beads.NewClient(project)
	issue, err := client.Show(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	path, err := prepareIssueDocument(issue)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(path) })
	title := "Revised 世界"
	body := "  # Heading\n\n- 🐚\n\n"
	if err := os.WriteFile(path, []byte(documentPrefix+title+descriptionMarker+body), 0600); err != nil {
		t.Fatal(err)
	}
	updated, err := persistIssueDocument(ctx, client, issue, path)
	if err != nil || !updated {
		t.Fatalf("persist: updated=%v err=%v", updated, err)
	}
	current, err := client.Show(ctx, id)
	if err != nil || current.Title != title || current.Description != body {
		t.Fatalf("round trip: issue=%+v err=%v", current, err)
	}
}
