package beads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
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
		if arg == "where" || arg == "list" || arg == "show" || arg == "update" || arg == "create" || arg == "delete" {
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
	case "parent-failure":
		if command == "update" {
			fmt.Fprintln(os.Stderr, "parent disappeared")
			os.Exit(2)
		}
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
		if os.Getenv("BD_TEST_MODE") == "status-mismatch" {
			fmt.Print(`[{"id":"--special","status":"open"}]`)
			os.Exit(0)
		}
		if os.Getenv("BD_TEST_MODE") == "status-readback-failure" {
			fmt.Fprintln(os.Stderr, "read-back unavailable")
			os.Exit(2)
		}

		mode := os.Getenv("BD_TEST_MODE")
		if strings.HasPrefix(mode, "delete-") {
			seen, _ := os.ReadFile(os.Getenv("BD_TEST_LOG"))
			showCount := strings.Count(string(seen), `"show"`)
			switch mode {
			case "delete-standalone":
				fmt.Print(`[{"id":"--special"}]`)
			case "delete-race":
				if showCount > 1 {
					fmt.Print(`[{"id":"--special","dependents":[{"id":"new-child","dependency_type":"parent-child"}]}]`)
				} else {
					fmt.Print(`[{"id":"--special","dependents":[{"id":"child","dependency_type":"parent-child"}]}]`)
				}
			case "delete-type-race":
				kind := "blocks"
				if showCount > 1 {
					kind = "parent-child"
				}
				fmt.Printf(`[{"id":"--special","dependents":[{"id":"child","dependency_type":%q}]}]`, kind)
			default:
				fmt.Print(`[{"id":"--special","dependencies":[{"id":"parent","dependency_type":"parent-child"},{"id":"prerequisite","dependency_type":"blocks"}],"dependents":[{"id":"child","dependency_type":"blocks"},{"id":"child","dependency_type":"parent-child"}]}]`)
			}
			os.Exit(0)
		}

		if os.Getenv("BD_TEST_MODE") == "label-show" || os.Getenv("BD_TEST_MODE") == "label-write-failure" {
			fmt.Print(`[{"id":"--special","title":"Keep title","description":"Keep body","status":"open","labels":["alpha","beta"]}]`)
			os.Exit(0)
		}
		fmt.Print(`[{"id":"--special","title":"Details","status":"in_progress","description":"body","created_by":"William Ye","owner":"owner-not-assignee","started_at":"2026-10-03T01:56:14Z","dependencies":[{"id":"parent","title":"Parent","priority":1,"dependency_type":"parent-child"},{"id":"prerequisite","dependency_type":"blocks"}],"dependents":[{"id":"child","dependency_type":"blocks","created_at":"0001-01-01T00:00:00Z","updated_at":"0001-01-01T00:00:00Z"}],"revision":"-3843578893762861993"}]`)
	case "update":
		if os.Getenv("BD_TEST_MODE") == "status-write-failure" {
			fmt.Fprintln(os.Stderr, "cannot close blocked issue: --special is blocked by [prerequisite]")
			os.Exit(1)
		}

		if os.Getenv("BD_TEST_MODE") == "label-write-failure" {
			fmt.Fprintln(os.Stderr, "label update refused")
			os.Exit(2)
		}
		fmt.Print(`{"success":true}`)
	case "create":
		if os.Getenv("BD_TEST_MODE") == "empty-create" {
			fmt.Print(`{}`)
		} else {
			fmt.Print(`{"id":"created-by-bd"}`)
		}
	case "delete":
		if os.Getenv("BD_TEST_MODE") == "delete-failure" {
			fmt.Fprintln(os.Stderr, "delete rejected after preview")
			os.Exit(1)
		}
		fmt.Print("deleted")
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

func TestSetStatusValidatesRequestAndConfirmsReadback(t *testing.T) {
	dir, log := fakeBD(t, "")
	client := NewClient(dir)
	for _, status := range []string{"", "deferred", "CLOSED", " open ", "custom-status"} {
		if _, err := client.SetStatus(context.Background(), "--special", status); err == nil || !strings.Contains(err.Error(), "unsupported issue status") {
			t.Fatalf("accepted unsupported status %q: %v", status, err)
		}
	}
	if _, err := client.SetStatus(context.Background(), " ", "blocked"); err == nil || !strings.Contains(err.Error(), "explicit") {
		t.Fatalf("accepted blank ID: %v", err)
	}
	if got := calls(t, log); len(got) != 0 {
		t.Fatalf("invalid status or ID reached bd: %+v", got)
	}
	issue, err := client.SetStatus(context.Background(), "--special", "in_progress")
	if err != nil || issue.Status != "in_progress" || issue.ID != "--special" {
		t.Fatalf("did not return stored status: %+v, %v", issue, err)
	}
	got := calls(t, log)
	if len(got) != 2 {
		t.Fatalf("expected one update and one read-back: %+v", got)
	}
	assertBound(t, got[0], dir, false)
	if !reflect.DeepEqual(got[0].Args, []string{"-C", dir, "--sandbox", "update", "--json", "--status", "in_progress", "--", "--special"}) {
		t.Fatalf("status update touched unrelated fields or ID: %q", got[0].Args)
	}
	assertBound(t, got[1], dir, true)
	if !reflect.DeepEqual(got[1].Args, []string{"-C", dir, "--sandbox", "--readonly", "show", "--json", "--include-dependents", "--id=--special"}) {
		t.Fatalf("wrong status read-back: %q", got[1].Args)
	}
}

func TestSetStatusReportsCLIAndReadbackFailures(t *testing.T) {
	for _, tc := range []struct {
		mode, want string
		count      int
	}{
		{"status-write-failure", "cannot close blocked issue: --special is blocked by [prerequisite]", 1},
		{"status-readback-failure", "read-back unavailable", 2},
		{"status-mismatch", `requested "closed" but bd read back "open"`, 2},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir, log := fakeBD(t, tc.mode)
			issue, err := NewClient(dir).SetStatus(context.Background(), "--special", "closed")
			if err == nil || issue.ID != "" || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "inspect the issue before retrying") {
				t.Fatalf("status failure not actionable: %+v, %v", issue, err)
			}
			if got := calls(t, log); len(got) != tc.count {
				t.Fatalf("unexpected bd calls: %+v", got)
			}
		})
	}
}

func TestSetLabelsReplacesOnlyLabelsAndSkipsEquivalentSets(t *testing.T) {
	for _, tc := range []struct {
		name, input, value string
		write              bool
	}{
		{"replacement", " beta, gamma, beta,delta ", "beta,gamma,delta", true},
		{"clear", "  ", "", true},
		{"unchanged", " beta,alpha, beta ", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, log := fakeBD(t, "label-show")
			if err := NewClient(dir).SetLabels(context.Background(), "--special", tc.input); err != nil {
				t.Fatal(err)
			}
			got := calls(t, log)
			wantCalls := 1
			if tc.write {
				wantCalls++
			}
			if len(got) != wantCalls {
				t.Fatalf("expected fresh show and optional write: %+v", got)
			}
			assertBound(t, got[0], dir, true)
			if !reflect.DeepEqual(got[0].Args, []string{"-C", dir, "--sandbox", "--readonly", "show", "--json", "--include-dependents", "--id=--special"}) {
				t.Fatalf("show wrong issue: %v", got[0].Args)
			}
			if tc.write {
				assertBound(t, got[1], dir, false)
				if !reflect.DeepEqual(got[1].Args, []string{"-C", dir, "--sandbox", "update", "--json", "--set-labels", tc.value, "--", "--special"}) {
					t.Fatalf("update changed unrelated fields or ID: %v", got[1].Args)
				}
			}
		})
	}
}

func TestSetLabelsRejectsMalformedInputBeforeIOAndReportsFailures(t *testing.T) {
	dir, log := fakeBD(t, "label-show")
	client := NewClient(dir)
	for _, input := range []string{"alpha,,beta", ",alpha", "alpha, ", " , "} {
		if err := client.SetLabels(context.Background(), "--special", input); err == nil || !strings.Contains(err.Error(), "empty label") {
			t.Fatalf("accepted malformed labels %q: %v", input, err)
		}
	}
	if err := client.SetLabels(context.Background(), "", "gamma"); err == nil || !strings.Contains(err.Error(), "explicit") {
		t.Fatalf("accepted missing ID: %v", err)
	}
	if got := calls(t, log); len(got) != 0 {
		t.Fatalf("malformed labels or ID reached bd: %+v", got)
	}
	t.Setenv("BD_TEST_MODE", "failure")
	if err := client.SetLabels(context.Background(), "--special", "gamma"); err == nil || !strings.Contains(err.Error(), "read current labels") {
		t.Fatalf("show failure did not prevent write: %v", err)
	}
	if got := calls(t, log); len(got) != 1 {
		t.Fatalf("show failure wrote: %+v", got)
	}
	t.Setenv("BD_TEST_MODE", "label-write-failure")
	if err := client.SetLabels(context.Background(), "--special", "gamma"); err == nil ||
		!strings.Contains(err.Error(), "label update refused") || !strings.Contains(err.Error(), "inspect the issue before retrying") {
		t.Fatalf("write failure not actionable: %v", err)
	}
	if got := calls(t, log); len(got) != 3 {
		t.Fatalf("unexpected calls after CLI failure: %+v", got)
	}
}

// TestSetLabelsRealBDRoundTrip requires an initialized disposable Beads project.
func TestSetLabelsRealBDRoundTrip(t *testing.T) {
	dir := os.Getenv("BDV_TEST_ISOLATED_BEADS_PROJECT")
	if dir == "" {
		t.Skip("set BDV_TEST_ISOLATED_BEADS_PROJECT to an initialized disposable project")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	systemTemp, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(resolved, temp+string(os.PathSeparator)) &&
		!strings.HasPrefix(resolved, systemTemp+string(os.PathSeparator)) {
		t.Fatal("integration writes require a disposable project inside a temporary directory")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	client := NewClient(dir)
	id, err := client.Create(ctx, CreateRequest{Title: "Retain this title", Labels: []string{"old", "keep"}})
	if err != nil {
		t.Fatal(err)
	}
	check := func(want []string) {
		t.Helper()
		issue, err := client.Show(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if issue.Title != "Retain this title" || issue.Status != "open" || !reflect.DeepEqual(issue.Labels, want) {
			t.Fatalf("labels replacement changed other fields or returned wrong labels: %+v; want %v", issue, want)
		}
	}
	if err := client.SetLabels(ctx, id, " keep, new, keep "); err != nil {
		t.Fatal(err)
	}
	check([]string{"keep", "new"})
	if err := client.SetLabels(ctx, id, "new,keep"); err != nil {
		t.Fatal(err)
	}
	if err := client.SetLabels(ctx, id, "new,,keep"); err == nil {
		t.Fatal("accepted malformed labels")
	}
	check([]string{"keep", "new"})
	if err := client.SetLabels(ctx, id, " "); err != nil {
		t.Fatal(err)
	}
	check(nil)
	if err := client.SetLabels(ctx, id+"-missing", "other"); err == nil || !strings.Contains(err.Error(), "read current labels") {
		t.Fatalf("missing issue should fail before writing: %v", err)
	}
	check(nil)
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

func TestCreateSafeArgumentsAndAmbiguousFailure(t *testing.T) {
	for _, mode := range []string{"", "invalid", "empty-create", "failure"} {
		t.Run(mode, func(t *testing.T) {
			dir, log := fakeBD(t, mode)
			body := "**body**\n\n$(touch nope)\n"
			title := "--title='$(touch nope)'"
			id, err := NewClient(dir).Create(context.Background(), CreateRequest{
				Title: title, ID: "--special", Description: body, Status: "open",
				Labels: []string{"first", "second"}, Prerequisites: []string{"previous"},
			})
			if mode == "" {
				if err != nil || id != "created-by-bd" {
					t.Fatalf("create ID from bd: %q, %v", id, err)
				}
			} else if err == nil || id != "" || !strings.Contains(err.Error(), "inspect the project before retrying") {
				t.Fatalf("ambiguous failure must not claim creation or retry: %q, %v", id, err)
			}
			got := calls(t, log)
			if len(got) != 1 {
				t.Fatalf("create must issue exactly one write: %+v", got)
			}
			assertBound(t, got[0], dir, false)
			if got[0].Body != body {
				t.Fatalf("stdin Markdown changed: %q", got[0].Body)
			}
			want := []string{"-C", dir, "--sandbox", "create", "--json", "--type", "task", "--title", title, "--body-file", "-", "--id=--special", "--status", "open", "--labels", "first,second", "--deps=blocked-by:previous"}
			if !reflect.DeepEqual(got[0].Args, want) {
				t.Fatalf("unsafe or unexpected create args: %q", got[0].Args)
			}
		})
	}
}

func TestCreateRejectsInvalidInputWithoutWriting(t *testing.T) {
	for _, request := range []CreateRequest{
		{Title: " \n"},
		{Title: "title", ID: "  "},
		{Title: "title", ID: "explicit", Parent: " "},
		{Title: "title", Parent: " "},
		{Title: "title", Prerequisites: []string{""}},
		{Title: "title", Prerequisites: []string{"blocks:wrong-direction"}},
		{Title: "title", Labels: []string{"contains,comma"}},
		{Title: "title", Priority: intPtr(5)},
	} {
		dir, log := fakeBD(t, "")
		if id, err := NewClient(dir).Create(context.Background(), request); err == nil || id != "" {
			t.Fatalf("invalid request accepted: %+v: %q, %v", request, id, err)
		}
		if len(calls(t, log)) != 0 {
			t.Fatalf("invalid request wrote to bd: %+v", request)
		}
	}
}

func TestCreateExplicitIDParentPartialFailure(t *testing.T) {
	for _, mode := range []string{"", "parent-failure", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			dir, log := fakeBD(t, mode)
			id, err := NewClient(dir).Create(context.Background(), CreateRequest{
				Title: "Child", ID: "zz-child", Parent: "zz-parent",
			})
			got := calls(t, log)
			if mode == "invalid" {
				if id != "" || err == nil || len(got) != 1 {
					t.Fatalf("unreadable create result must not reparent or retry: %q %v %+v", id, err, got)
				}
				return
			}
			if len(got) != 2 {
				t.Fatalf("expected one create then one reparent: %+v", got)
			}
			if strings.Contains(strings.Join(got[0].Args, " "), "--parent") {
				t.Fatalf("bd create rejects explicit ID and parent together: %q", got[0].Args)
			}
			want := []string{"-C", dir, "--sandbox", "update", "--json", "--parent=zz-parent", "--", "created-by-bd"}
			if !reflect.DeepEqual(got[1].Args, want) {
				t.Fatalf("reparented wrong issue: %q", got[1].Args)
			}
			if mode == "parent-failure" {
				if id != "created-by-bd" || err == nil ||
					!strings.Contains(err.Error(), "parent disappeared") ||
					!strings.Contains(err.Error(), "do not create another") {
					t.Fatalf("partially created issue must retain ID and actionable failure: %q, %v", id, err)
				}
			} else if id != "created-by-bd" || err != nil {
				t.Fatalf("explicit child create: %q, %v", id, err)
			}
		})
	}
}

func intPtr(n int) *int { return &n }

func TestCreateRealBDRoundTrip(t *testing.T) {
	dir := os.Getenv("BDV_TEST_ISOLATED_BEADS_PROJECT")
	if dir == "" {
		t.Skip("set BDV_TEST_ISOLATED_BEADS_PROJECT to a disposable initialized bd project to run real bd integration")
	}
	if _, err := exec.LookPath("bd"); err != nil {
		t.Skip("bd CLI is not installed")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	systemTemp, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(resolved, temp+string(os.PathSeparator)) &&
		!strings.HasPrefix(resolved, systemTemp+string(os.PathSeparator)) {
		t.Fatal("integration writes require a disposable project inside a temporary directory")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	prefix := fmt.Sprintf("zz-integration-%d", time.Now().UnixNano())
	client := NewClient(dir)
	parent, err := client.Create(ctx, CreateRequest{Title: "Parent"})
	if err != nil {
		t.Fatal(err)
	}
	prerequisite, err := client.Create(ctx, CreateRequest{Title: "Prerequisite"})
	if err != nil {
		t.Fatal(err)
	}
	explicit, err := client.Create(ctx, CreateRequest{Title: "Explicit", ID: prefix + "-explicit"})
	if err != nil || explicit != prefix+"-explicit" {
		t.Fatalf("explicit ID: %q, %v", explicit, err)
	}
	explicitChild, err := client.Create(ctx, CreateRequest{
		Title: "Explicit child", ID: prefix + "-explicit-child", Parent: parent,
	})
	if err != nil || explicitChild != prefix+"-explicit-child" {
		t.Fatalf("explicit ID with parent: %q, %v", explicitChild, err)
	}
	reparented, err := client.Show(ctx, explicitChild)
	if err != nil || reparented.Parent != parent {
		t.Fatalf("explicit child relation: %+v, %v", reparented, err)
	}
	body := "## Acceptance\n\n- **real** Markdown\n"
	created, err := client.Create(ctx, CreateRequest{
		Title: "Child", Description: body, Priority: intPtr(0), Status: "in_progress",
		Labels: []string{"alpha", "beta"}, Parent: parent,
		Prerequisites: []string{prerequisite, explicit},
	})
	if err != nil {
		t.Fatal(err)
	}
	issue, err := client.Show(ctx, created)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created, parent+".") || issue.ID != created || issue.Title != "Child" ||
		issue.Description != body || issue.Priority == nil || *issue.Priority != 0 ||
		issue.Status != "in_progress" || issue.IssueType != "task" || issue.Parent != parent {
		t.Fatalf("created task fields not persisted: %+v", issue)
	}
	if !reflect.DeepEqual(issue.Labels, []string{"alpha", "beta"}) {
		t.Fatalf("labels not persisted: %v", issue.Labels)
	}
	edges := make(map[string]string)
	for _, edge := range issue.Dependencies {
		edges[edge.DependsOnID] = edge.Type
	}
	if edges[parent] != "parent-child" || edges[prerequisite] != "blocks" || edges[explicit] != "blocks" || len(edges) != 3 {
		t.Fatalf("wrong dependency directions: %+v", issue.Dependencies)
	}
	prior, err := client.Show(ctx, prerequisite)
	if err != nil {
		t.Fatal(err)
	}
	if len(prior.Dependents) != 1 || prior.Dependents[0].IssueID != created || prior.Dependents[0].DependsOnID != prerequisite {
		t.Fatalf("prerequisite must block created task: %+v", prior.Dependents)
	}
	if _, err := client.Create(ctx, CreateRequest{Title: "Duplicate", ID: explicit}); err == nil || !strings.Contains(err.Error(), "inspect the project before retrying") {
		t.Fatalf("duplicate ID failure not surfaced: %v", err)
	}
	if _, err := client.Create(ctx, CreateRequest{Title: "Bad dependency", Prerequisites: []string{"zz-missing"}}); err == nil || !strings.Contains(err.Error(), "inspect the project before retrying") {
		t.Fatalf("invalid prerequisite failure not surfaced: %v", err)
	}
}

// TestSetStatusRealBDRoundTrip exercises persisted status, not derived readiness.
func TestSetStatusRealBDRoundTrip(t *testing.T) {
	dir := os.Getenv("BDV_TEST_ISOLATED_BEADS_PROJECT")
	if dir == "" {
		t.Skip("set BDV_TEST_ISOLATED_BEADS_PROJECT to an initialized disposable project")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	systemTemp, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(resolved, temp+string(os.PathSeparator)) &&
		!strings.HasPrefix(resolved, systemTemp+string(os.PathSeparator)) {
		t.Fatal("integration writes require a disposable project inside a temporary directory")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	client := NewClient(dir)
	id, err := client.Create(ctx, CreateRequest{Title: "Transition target"})
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"blocked", "in_progress", "closed", "open"} {
		issue, err := client.SetStatus(ctx, id, status)
		if err != nil || issue.ID != id || issue.Status != status {
			t.Fatalf("set %s with no prerequisite: %+v, %v", status, issue, err)
		}
	}
	prerequisite, err := client.Create(ctx, CreateRequest{Title: "Prerequisite"})
	if err != nil {
		t.Fatal(err)
	}
	dependent, err := client.Create(ctx, CreateRequest{Title: "Dependent", Prerequisites: []string{prerequisite}})
	if err != nil {
		t.Fatal(err)
	}
	issue, err := client.Show(ctx, dependent)
	if err != nil || issue.Status != "open" || len(issue.Dependencies) != 1 || issue.Dependencies[0].DependsOnID != prerequisite {
		t.Fatalf("live dependency did not preserve stored open status: %+v, %v", issue, err)
	}
	issue, err = client.SetStatus(ctx, dependent, "blocked")
	if err != nil || issue.Status != "blocked" {
		t.Fatalf("blocked status not stored with live prerequisite: %+v, %v", issue, err)
	}
	if _, err := client.SetStatus(ctx, dependent, "closed"); err == nil ||
		!strings.Contains(err.Error(), "cannot close blocked issue") ||
		!strings.Contains(err.Error(), prerequisite) {
		t.Fatalf("closure refusal lost bd's precise blocker: %v", err)
	}
	issue, err = client.Show(ctx, dependent)
	if err != nil || issue.Status != "blocked" {
		t.Fatalf("failed close changed stored status: %+v, %v", issue, err)
	}
	if _, err := client.SetStatus(ctx, prerequisite, "closed"); err != nil {
		t.Fatal(err)
	}
	issue, err = client.Show(ctx, dependent)
	if err != nil || issue.Status != "blocked" {
		t.Fatalf("closing prerequisite changed stored blocked status: %+v, %v", issue, err)
	}
	if issue, err = client.SetStatus(ctx, dependent, "open"); err != nil || issue.Status != "open" {
		t.Fatalf("unable to reopen formerly blocked issue: %+v, %v", issue, err)
	}
}
