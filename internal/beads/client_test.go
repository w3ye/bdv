package beads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type invocation struct {
	Args []string
	Body string
	Dir  string
}

// TestBDProcess is invoked by a fake bd executable, never by the client directly.
func TestBDProcess(t *testing.T) {
	if os.Getenv("BD_TEST_PROCESS") != "1" {
		return
	}
	args := os.Args
	for i, arg := range args {
		if arg == "--" {
			args = args[i+1:]
			break
		}
	}
	body, _ := io.ReadAll(os.Stdin)
	dir, _ := os.Getwd()
	f, err := os.OpenFile(os.Getenv("BD_TEST_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(90)
	}
	_ = json.NewEncoder(f).Encode(invocation{args, string(body), dir})
	_ = f.Close()
	command := ""
	for _, arg := range args {
		if arg == "where" || arg == "list" || arg == "show" || arg == "update" {
			command = arg
			break
		}
	}
	switch os.Getenv("BD_TEST_MODE") {
	case "cancel":
		time.Sleep(time.Minute)
	case "failure":
		fmt.Fprintln(os.Stderr, "no beads project found; run bd init")
		os.Exit(2)
	case "invalid":
		fmt.Print("not JSON")
		os.Exit(0)
	}
	fmt.Fprintln(os.Stderr, "warning: beads.role unset")
	switch command {
	case "where":
		if os.Getenv("BD_TEST_MODE") == "no-project" {
			fmt.Print(`{}`)
			os.Exit(0)
		}
		fmt.Print(`{"path":"/redirected/.beads","database_path":"/redirected/.beads/embeddeddolt","prefix":"bdv","schema_version":1}`)
	case "list":
		if os.Getenv("BD_TEST_MODE") == "invalid-list" {
			fmt.Print(`{"issues":[]}`)
			os.Exit(0)
		}
		// Simulate the CLI's independent inclusion filters and result caps.
		joined := " " + strings.Join(args, " ") + " "
		for _, flag := range []string{"--all", "--limit 0", "--max-rows 0", "--include-gates", "--include-infra", "--include-templates"} {
			if !strings.Contains(joined, " "+flag+" ") {
				fmt.Print(`[]`)
				os.Exit(0)
			}
		}
		rows := []json.RawMessage{json.RawMessage(`{"id":"bdv-yse.1.3","title":"Adapter","status":"custom-status","priority":0,"issue_type":"task","labels":["unrelated"],"updated_at":"2026-10-03T01:56:14.123+02:00","dependencies":[{"issue_id":"bdv-yse.1.3","depends_on_id":"bdv-yse.1.1","type":"blocks","metadata":"{}","created_by":"William Ye","created_at":"2026-10-03T01:50:22Z"},{"issue_id":"bdv-yse.1.3","depends_on_id":"bdv-yse.1","type":"parent-child"},{"issue_id":"bdv-yse.1.3","depends_on_id":"external","type":"future-relation"}],"parent":"bdv-yse.1","future_field":true}`)}
		for i := 0; i < 60; i++ {
			rows = append(rows, json.RawMessage(fmt.Sprintf(`{"id":"closed-%d","status":"closed","started_at":null,"created_at":"","updated_at":"0001-01-01T00:00:00Z"}`, i)))
		}
		_ = json.NewEncoder(os.Stdout).Encode(rows)
	case "show":
		if os.Getenv("BD_TEST_MODE") == "empty-show" {
			fmt.Print(`[]`)
			os.Exit(0)
		}
		fmt.Print(`[{"id":"--special","title":"Details","status":"in_progress","description":"body","created_by":"William Ye","owner":"owner-not-assignee","started_at":"2026-10-03T01:56:14Z","dependencies":[{"id":"parent","title":"Parent","priority":1,"dependency_type":"parent-child"},{"id":"prerequisite","dependency_type":"blocks"}],"dependents":[{"id":"child","dependency_type":"blocks","created_at":"0001-01-01T00:00:00Z","updated_at":"0001-01-01T00:00:00Z"}],"revision":"-3843578893762861993"}]`)
	case "update":
		fmt.Print(`{"success":true}`)
	default:
		os.Exit(91)
	}
	os.Exit(0)
}

func fakeBD(t *testing.T, mode string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Single-quote the executable path rather than interpolating caller payloads.
	script := "#!/bin/sh\nexec '" + strings.ReplaceAll(exe, "'", "'\\''") + "' -test.run=^TestBDProcess$ -- \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "calls.jsonl")
	t.Setenv("PATH", dir)
	t.Setenv("BD_TEST_PROCESS", "1")
	t.Setenv("BD_TEST_LOG", log)
	t.Setenv("BD_TEST_MODE", mode)
	return dir, log
}

func calls(t *testing.T, log string) []invocation {
	t.Helper()
	f, err := os.Open(log)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var result []invocation
	decoder := json.NewDecoder(f)
	for {
		var call invocation
		if err := decoder.Decode(&call); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		result = append(result, call)
	}
	return result
}

func assertBound(t *testing.T, call invocation, dir string, read bool) {
	t.Helper()
	if call.Dir != dir || len(call.Args) < 3 || !reflect.DeepEqual(call.Args[:3], []string{"-C", dir, "--sandbox"}) {
		t.Fatalf("invocation not bound to sandbox/project: %+v", call)
	}
	if strings.Contains(strings.Join(call.Args, " "), "--readonly") != read {
		t.Fatalf("incorrect read/write mode: %+v", call)
	}
}

func TestLoadCompleteProjectAndPreserveMetadata(t *testing.T) {
	dir, log := fakeBD(t, "")
	client := NewClient(dir)
	if len(calls(t, log)) != 0 {
		t.Fatal("constructor performed discovery")
	}
	issues, err := client.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 61 || issues[60].Status != "closed" {
		t.Fatalf("incomplete issue load: %d rows", len(issues))
	}
	issue := issues[0]
	if issue.Status != "custom-status" || issue.Priority == nil || *issue.Priority != 0 || issue.StartedAt != nil || issue.UpdatedAt == nil || issue.UpdatedAt.Nanosecond() != 123000000 {
		t.Fatalf("metadata lost or synthesized: %+v", issue)
	}
	if issues[1].Priority != nil || issues[1].CreatedAt != nil || issues[1].UpdatedAt != nil || issues[1].StartedAt != nil {
		t.Fatalf("missing metadata synthesized: %+v", issues[1])
	}
	if len(issue.Dependencies) != 3 || issue.Dependencies[0].IssueID != issue.ID || issue.Dependencies[0].DependsOnID != "bdv-yse.1.1" || issue.Dependencies[0].Metadata != "{}" || issue.Dependencies[2].Type != "future-relation" || issue.Parent != "bdv-yse.1" {
		t.Fatalf("edges lost/reversed: %+v", issue.Dependencies)
	}
	got := calls(t, log)
	if len(got) != 2 || !strings.Contains(strings.Join(got[0].Args, " "), "where --json") {
		t.Fatalf("missing context discovery: %+v", got)
	}
	for _, call := range got {
		assertBound(t, call, dir, true)
	}
}

func TestShowNormalizesRelatedRecords(t *testing.T) {
	dir, log := fakeBD(t, "")
	issue, err := NewClient(dir).Show(context.Background(), "--special")
	if err != nil {
		t.Fatal(err)
	}
	if issue.StartedAt == nil || issue.CreatedBy != "William Ye" || issue.Owner != "owner-not-assignee" || issue.Revision != "-3843578893762861993" {
		t.Fatalf("detail metadata lost: %+v", issue)
	}
	if len(issue.Dependencies) != 2 || issue.Dependencies[0].IssueID != issue.ID || issue.Dependencies[0].DependsOnID != "parent" || issue.Dependencies[0].RelatedIssue.Title != "Parent" {
		t.Fatalf("outgoing edges incorrect: %+v", issue.Dependencies)
	}
	if len(issue.Dependents) != 1 || issue.Dependents[0].IssueID != "child" || issue.Dependents[0].DependsOnID != issue.ID || issue.Dependents[0].RelatedIssue.CreatedAt != nil {
		t.Fatalf("incoming edges incorrect: %+v", issue.Dependents)
	}
	call := calls(t, log)[0]
	assertBound(t, call, dir, true)
	if !strings.Contains(strings.Join(call.Args, " "), "--id=--special") || !strings.Contains(strings.Join(call.Args, " "), "--include-dependents") {
		t.Fatalf("unsafe ID or omitted dependents: %+v", call)
	}
}

func TestUpdateExactSuppliedFieldsAndSafeID(t *testing.T) {
	for _, tc := range []struct {
		name        string
		title, body *string
	}{
		{"both", ptr("--title='$(touch nope)'\nΩ"), ptr(" body\n\"quoted\" $HOME\n")},
		{"clear", nil, ptr("")},
		{"title-only", ptr("new title"), nil},
		{"noop", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, log := fakeBD(t, "")
			if err := NewClient(dir).Update(context.Background(), "--special", tc.title, tc.body); err != nil {
				t.Fatal(err)
			}
			got := calls(t, log)
			if tc.title == nil && tc.body == nil {
				if len(got) != 0 {
					t.Fatal("no-op spawned bd")
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("unexpected calls: %+v", got)
			}
			call := got[0]
			assertBound(t, call, dir, false)
			want := []string{"-C", dir, "--sandbox", "update", "--json"}
			if tc.title != nil {
				want = append(want, "--title", *tc.title)
			}
			if tc.body != nil {
				want = append(want, "--body-file", "-")
				if *tc.body == "" {
					want = append(want, "--allow-empty-description")
				}
				if call.Body != *tc.body {
					t.Fatalf("body changed: %q", call.Body)
				}
			}
			want = append(want, "--", "--special")
			if !reflect.DeepEqual(call.Args, want) {
				t.Fatalf("update changed unrelated fields or payload: %q", call.Args)
			}
		})
	}
}

func ptr(s string) *string { return &s }

func TestErrorsAndCancellation(t *testing.T) {
	for _, mode := range []string{"failure", "invalid", "invalid-list", "no-project", "cancel", "missing"} {
		t.Run(mode, func(t *testing.T) {
			dir, _ := fakeBD(t, mode)
			if mode == "missing" {
				t.Setenv("PATH", t.TempDir())
			}
			timeout := 5 * time.Second
			if mode == "cancel" {
				timeout = 200 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			_, err := NewClient(dir).Load(ctx)
			if err == nil {
				t.Fatal("failure accepted as successful list")
			}
			if mode == "cancel" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("cancellation not preserved: %v", err)
			}
			if mode == "failure" && !strings.Contains(err.Error(), "no beads project found") {
				t.Fatalf("stderr omitted: %v", err)
			}
			if strings.HasPrefix(mode, "invalid") && !strings.Contains(err.Error(), "JSON") {
				t.Fatalf("invalid JSON not actionable: %v", err)
			}
			if mode == "missing" && !strings.Contains(err.Error(), "install") {
				t.Fatalf("missing CLI not actionable: %v", err)
			}
		})
	}
}

func TestShowNotFoundAndWriteFailure(t *testing.T) {
	t.Run("not-found", func(t *testing.T) {
		dir, _ := fakeBD(t, "empty-show")
		if _, err := NewClient(dir).Show(context.Background(), "missing-id"); err == nil || !strings.Contains(err.Error(), "missing-id") {
			t.Fatalf("empty show response accepted or missing requested ID: %v", err)
		}
	})
	t.Run("write-failure", func(t *testing.T) {
		dir, _ := fakeBD(t, "failure")
		err := NewClient(dir).Update(context.Background(), "target", nil, ptr("recover this body"))
		if err == nil || !strings.Contains(err.Error(), "no beads project found") {
			t.Fatalf("write failure/stderr lost: %v", err)
		}
	})
}

func TestEmptyIDsNeverUseLastTouchedFallback(t *testing.T) {
	dir, log := fakeBD(t, "")
	t.Setenv("BD_LAST_TOUCHED_FALLBACK", "1")
	client := NewClient(dir)
	if _, err := client.Show(context.Background(), ""); err == nil {
		t.Fatal("empty show ID accepted")
	}
	if err := client.Update(context.Background(), " ", ptr("oops"), nil); err == nil {
		t.Fatal("blank update ID accepted")
	}
	if len(calls(t, log)) != 0 {
		t.Fatal("empty ID reached CLI")
	}
}
