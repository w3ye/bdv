package beads

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestDeleteRejectsUnapprovedOrChangedImpactWithoutWriting(t *testing.T) {
	for _, tc := range []struct {
		mode     string
		approved []string
		want     string
	}{
		{"delete-linked", nil, "child"},
		{"delete-linked", []string{"parent", "prerequisite"}, "child"},
		{"delete-linked", []string{"child", "parent", "parent", "prerequisite"}, "approved IDs"},
		{"delete-race", []string{"child"}, "new-child"},
		{"delete-type-race", []string{"child"}, "relations changed"},
	} {
		t.Run(tc.mode+fmt.Sprint(tc.approved), func(t *testing.T) {
			dir, log := fakeBD(t, tc.mode)
			err := NewClient(dir).Delete(context.Background(), "--special", tc.approved)
			if err == nil || !strings.Contains(err.Error(), "--special") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("impact refusal missing ID/details: %v", err)
			}
			for _, call := range calls(t, log) {
				assertBound(t, call, dir, true)
				if len(call.Args) > 3 && call.Args[3] == "delete" {
					t.Fatalf("refusal wrote to bd: %+v", call)
				}
			}
		})
	}
	dir, log := fakeBD(t, "delete-linked")
	if err := NewClient(dir).Delete(context.Background(), "", nil); err == nil {
		t.Fatal("blank target accepted")
	}
	if len(calls(t, log)) != 0 {
		t.Fatal("blank target reached bd")
	}
}

func TestDeleteUsesOnlyOneExplicitIDAndReportsCLIFailure(t *testing.T) {
	for _, mode := range []string{"delete-standalone", "delete-linked", "delete-failure"} {
		t.Run(mode, func(t *testing.T) {
			dir, log := fakeBD(t, mode)
			client := NewClient(dir)
			impact, err := client.PreviewDelete(context.Background(), "--special")
			if err != nil {
				t.Fatal(err)
			}
			want := []string(nil)
			if mode != "delete-standalone" {
				want = []string{"child", "parent", "prerequisite"}
			}
			if !reflect.DeepEqual(impact, want) {
				t.Fatalf("impact %v, want %v", impact, want)
			}
			err = client.Delete(context.Background(), "--special", impact)
			if mode == "delete-failure" {
				if err == nil || !strings.Contains(err.Error(), "--special") ||
					!strings.Contains(err.Error(), "child") || !strings.Contains(err.Error(), "delete rejected after preview") ||
					!strings.Contains(err.Error(), "inspect the project") {
					t.Fatalf("CLI failure lost ID, impact or stderr: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			recorded := calls(t, log)
			if len(recorded) != 4 {
				t.Fatalf("expected preview, two re-reads, write; got %+v", recorded)
			}
			for _, call := range recorded[:3] {
				assertBound(t, call, dir, true)
			}
			last := recorded[3]
			assertBound(t, last, dir, false)
			if !reflect.DeepEqual(last.Args[3:], []string{"delete", "--force", "--", "--special"}) {
				t.Fatalf("unexpected delete options/IDs: %v", last.Args)
			}
		})
	}
}

// TestDeleteRealBDRoundTrip writes only to an initialized disposable project.
func TestDeleteRealBDRoundTrip(t *testing.T) {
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
		t.Fatal("deletion tests require a disposable project inside a temporary directory")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	client := NewClient(dir)
	standalone, err := client.Create(ctx, CreateRequest{Title: "Standalone deletion"})
	if err != nil {
		t.Fatal(err)
	}
	if impact, err := client.PreviewDelete(ctx, standalone); err != nil || len(impact) != 0 {
		t.Fatalf("standalone impact %v: %v", impact, err)
	}
	if err := client.Delete(ctx, standalone, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Show(ctx, standalone); err == nil {
		t.Fatal("standalone still exists")
	}
	parent, err := client.Create(ctx, CreateRequest{Title: "Deletion parent"})
	if err != nil {
		t.Fatal(err)
	}
	prerequisite, err := client.Create(ctx, CreateRequest{Title: "Deletion prerequisite"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := client.Create(ctx, CreateRequest{Title: "Retained child", Parent: parent, Prerequisites: []string{prerequisite}})
	if err != nil {
		t.Fatal(err)
	}
	expected := []string{parent, prerequisite}
	sort.Strings(expected)
	if impact, err := client.PreviewDelete(ctx, child); err != nil || !reflect.DeepEqual(impact, expected) {
		t.Fatalf("child outgoing impact %v: %v", impact, err)
	}
	for _, target := range []string{parent, prerequisite} {
		impact, err := client.PreviewDelete(ctx, target)
		if err != nil || !reflect.DeepEqual(impact, []string{child}) {
			t.Fatalf("incoming impact for %s: %v, %v", target, impact, err)
		}
		if err := client.Delete(ctx, target, nil); err == nil || !strings.Contains(err.Error(), child) {
			t.Fatalf("orphan deletion not denied: %v", err)
		}
		if _, err := client.Show(ctx, target); err != nil {
			t.Fatalf("refusal deleted %s: %v", target, err)
		}
		if err := client.Delete(ctx, target, impact); err != nil {
			t.Fatalf("approved delete %s: %v", target, err)
		}
		if _, err := client.Show(ctx, target); err == nil {
			t.Fatalf("target %s still exists", target)
		}
		retained, err := client.Show(ctx, child)
		if err != nil {
			t.Fatalf("child cascaded away: %v", err)
		}
		if retained.Parent == target {
			t.Fatalf("child still points to deleted parent %s", target)
		}
	}
	retained, err := client.Show(ctx, child)
	if err != nil || len(retained.Dependencies) != 0 {
		t.Fatalf("child not retained as orphan: %+v, %v", retained, err)
	}
	raceTarget, err := client.Create(ctx, CreateRequest{Title: "Race target"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := client.Create(ctx, CreateRequest{Title: "First dependent", Prerequisites: []string{raceTarget}})
	if err != nil {
		t.Fatal(err)
	}
	approved, err := client.PreviewDelete(ctx, raceTarget)
	if err != nil || !reflect.DeepEqual(approved, []string{first}) {
		t.Fatalf("initial race preview: %v, %v", approved, err)
	}
	second, err := client.Create(ctx, CreateRequest{Title: "Later dependent", Prerequisites: []string{raceTarget}})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Delete(ctx, raceTarget, approved); err == nil ||
		!strings.Contains(err.Error(), raceTarget) || !strings.Contains(err.Error(), second) {
		t.Fatalf("stale approval did not refuse new dependent: %v", err)
	}
	if _, err := client.Show(ctx, raceTarget); err != nil {
		t.Fatalf("race target deleted on refusal: %v", err)
	}
	if _, err := client.Show(ctx, first); err != nil {
		t.Fatalf("first dependent deleted on refusal: %v", err)
	}
	if _, err := client.Show(ctx, second); err != nil {
		t.Fatalf("new dependent deleted on refusal: %v", err)
	}
}
