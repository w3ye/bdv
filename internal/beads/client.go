// Package beads adapts the supported bd JSON CLI without accessing its storage.
package beads

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Issue preserves stored status strings and optional audit metadata. Nil times
// and priority mean unavailable; StartedAt is never inferred from other fields.
type Issue struct {
	ID                 string     `json:"id"`
	Title              string     `json:"title"`
	Description        string     `json:"description"`
	Status             string     `json:"status"`
	IssueType          string     `json:"issue_type"`
	Priority           *int       `json:"priority"`
	Labels             []string   `json:"labels"`
	Parent             string     `json:"parent"`
	Owner              string     `json:"owner"`
	Assignee           string     `json:"assignee"`
	CreatedBy          string     `json:"created_by"`
	AcceptanceCriteria string     `json:"acceptance_criteria"`
	Notes              string     `json:"notes"`
	Revision           string     `json:"revision"`
	CreatedAt          *time.Time `json:"-"`
	UpdatedAt          *time.Time `json:"-"`
	StartedAt          *time.Time `json:"-"`
	ClosedAt           *time.Time `json:"-"`
	Dependencies       []Edge     `json:"-"`
	Dependents         []Edge     `json:"-"`
}

// Edge always points from the referencing issue to its prerequisite/parent.
// Type is kept verbatim, including relation types the application doesn't know.
// RelatedIssue is present for show records; it can be a partial CLI stub.
type Edge struct {
	IssueID      string     `json:"issue_id"`
	DependsOnID  string     `json:"depends_on_id"`
	Type         string     `json:"type"`
	CreatedAt    *time.Time `json:"-"`
	CreatedBy    string     `json:"created_by"`
	Metadata     string     `json:"metadata"`
	RelatedIssue *Issue     `json:"-"`
}

// Client runs each command in the selected project. Construction does no IO;
// callers can perform Load in their asynchronous UI worker with its own context.
type Client struct{ directory string }

func NewClient(directory string) *Client { return &Client{directory: directory} }

// CreateRequest supplies fields for one new task. An empty ID asks bd to
// generate one. Explicit ID plus Parent requires a second bd update call,
// because bd create refuses those flags together. Priority nil leaves bd's
// default in place, while a non-nil zero selects P0.
type CreateRequest struct {
	Title         string
	ID            string
	Description   string
	Priority      *int
	Status        string
	Labels        []string
	Parent        string
	Prerequisites []string
}

// Create sends one create command and returns the actual created ID. With an
// explicit ID and parent, bd requires a subsequent update to set parentage:
// if that update fails, the issue still exists and its ID is returned with an
// error so the caller can repair it rather than create a duplicate. Errors
// before the ID is known may be ambiguous; inspect the project before retrying.
func (c *Client) Create(ctx context.Context, request CreateRequest) (string, error) {
	if strings.TrimSpace(request.Title) == "" {
		return "", errors.New("issue title must not be blank")
	}
	if request.ID != "" {
		if err := validateID(request.ID); err != nil {
			return "", err
		}
	}
	if request.Parent != "" {
		if err := validateID(request.Parent); err != nil {
			return "", fmt.Errorf("parent: %w", err)
		}
		// An explicit ID must be created first, then reparented with update.
	}
	args := []string{"create", "--json", "--type", "task", "--title", request.Title, "--body-file", "-"}
	if request.ID != "" {
		args = append(args, "--id="+request.ID)
	}
	if request.Priority != nil {
		if *request.Priority < 0 || *request.Priority > 4 {
			return "", errors.New("issue priority must be between 0 and 4")
		}
		args = append(args, "--priority", fmt.Sprint(*request.Priority))
	}
	if request.Status != "" {
		args = append(args, "--status", request.Status)
	}
	if len(request.Labels) > 0 {
		for _, label := range request.Labels {
			if strings.TrimSpace(label) == "" || strings.Contains(label, ",") {
				return "", fmt.Errorf("invalid label %q: labels must be nonempty and cannot contain commas", label)
			}
		}
		args = append(args, "--labels", strings.Join(request.Labels, ","))
	}
	if request.Parent != "" && request.ID == "" {
		args = append(args, "--parent="+request.Parent)
	}
	for _, id := range request.Prerequisites {
		if err := validateID(id); err != nil {
			return "", fmt.Errorf("prerequisite: %w", err)
		}
		if strings.ContainsAny(id, ",:") {
			return "", fmt.Errorf("invalid prerequisite %q: IDs cannot contain commas or colons in bd --deps", id)
		}
		args = append(args, "--deps=blocked-by:"+id)
	}
	if request.Description == "" {
		args = append(args, "--allow-empty-description")
	}
	output, err := c.run(ctx, false, &request.Description, args...)
	if err != nil {
		return "", fmt.Errorf("%w; creation may have succeeded, inspect the project before retrying", err)
	}
	var result struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(output, &result); err != nil {
		return "", fmt.Errorf("bd create returned invalid JSON after a successful write: %w; inspect the project before retrying", err)
	}
	if strings.TrimSpace(result.ID) == "" {
		return "", errors.New("bd create returned no ID after a successful write; inspect the project before retrying")
	}
	if request.Parent != "" && request.ID != "" {
		_, err := c.run(ctx, false, nil, "update", "--json", "--parent="+request.Parent, "--", result.ID)
		if err != nil {
			return result.ID, fmt.Errorf("created issue %q but could not set parent %q: %w; inspect and repair the existing issue, do not create another", result.ID, request.Parent, err)
		}
	}
	return result.ID, nil
}

// Load discovers the active project before reading every issue, including closed
// and normally hidden classes. It does not use embedded-backend offset paging.
func (c *Client) Load(ctx context.Context) ([]Issue, error) {
	output, err := c.run(ctx, true, nil, "where", "--json")
	if err != nil {
		return nil, err
	}
	var project struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(output, &project); err != nil {
		return nil, fmt.Errorf("bd where returned invalid JSON: %w", err)
	}
	if project.Path == "" {
		return nil, errors.New("bd where returned no project path; select a beads project or run bd init there")
	}
	output, err = c.run(ctx, true, nil, "list", "--all", "--limit", "0", "--max-rows", "0", "--include-gates", "--include-infra", "--include-templates", "--json")
	if err != nil {
		return nil, err
	}
	return decodeIssues(output, false, "list")
}

func (c *Client) Show(ctx context.Context, id string) (Issue, error) {
	if err := validateID(id); err != nil {
		return Issue{}, err
	}
	output, err := c.run(ctx, true, nil, "show", "--json", "--include-dependents", "--id="+id)
	if err != nil {
		return Issue{}, err
	}
	issues, err := decodeIssues(output, true, "show")
	if err != nil {
		return Issue{}, err
	}
	if len(issues) != 1 || issues[0].ID != id {
		return Issue{}, fmt.Errorf("bd show did not return exactly the requested issue %q", id)
	}
	return issues[0], nil
}

// PreviewDelete reads direct relationships from bd's supported show command.
// Returned IDs are sorted and unique, including both prerequisites/parents
// and dependents/children: each loses a relation if id is deleted. No writes
// occur, even when bd's own delete --dry-run refuses to preview dependents.
func (c *Client) PreviewDelete(ctx context.Context, id string) ([]string, error) {
	issue, err := c.Show(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("preview deletion of %q: %w", id, err)
	}
	return deletionImpact(issue), nil
}

// Delete removes exactly id, never its dependents. approvedImpact must be the
// exact (order-independent) set of direct IDs losing relationships; nil denies
// any relation loss. Only incoming children/dependents lose a parent or
// prerequisite, while outgoing parents/prerequisites merely lose this link.
// A fresh read checks approval; a second read before --force rejects
// changed edges, including changed relation types. Neither read/write pair is
// atomic: another writer can modify links between the final read and bd delete.
// After any CLI failure inspect the project before retrying; a write can be
// ambiguous. bd --force also updates text references in connected issues.
func (c *Client) Delete(ctx context.Context, id string, approvedImpact []string) error {
	if err := validateID(id); err != nil {
		return fmt.Errorf("delete issue %q: %w", id, err)
	}
	for _, approved := range approvedImpact {
		if err := validateID(approved); err != nil {
			return fmt.Errorf("delete issue %q: invalid approved impact: %w", id, err)
		}
	}
	initial, err := c.Show(ctx, id)
	if err != nil {
		return fmt.Errorf("delete issue %q: read current impact: %w", id, err)
	}
	impact := deletionImpact(initial)
	if !sameImpact(impact, approvedImpact) {
		return fmt.Errorf("delete issue %q refused: current impacted IDs %v do not match approved IDs %v", id, impact, approvedImpact)
	}
	current, err := c.Show(ctx, id)
	if err != nil {
		return fmt.Errorf("delete issue %q: re-check impact %v: %w", id, impact, err)
	}
	freshImpact := deletionImpact(current)
	if !sameImpact(impact, freshImpact) || !sameDeletionEdges(initial, current) {
		return fmt.Errorf("delete issue %q refused: impacted relations changed from %v to %v; preview again", id, impact, freshImpact)
	}
	_, err = c.run(ctx, false, nil, "delete", "--force", "--", id)
	if err != nil {
		return fmt.Errorf("delete issue %q (impacted IDs %v): %w; inspect the project before retrying", id, impact, err)
	}
	return nil
}

func deletionImpact(issue Issue) []string {
	if len(issue.Dependencies) == 0 && len(issue.Dependents) == 0 {
		return nil
	}
	ids := make(map[string]struct{}, len(issue.Dependencies)+len(issue.Dependents))
	for _, edge := range issue.Dependencies {
		ids[edge.DependsOnID] = struct{}{}
	}
	for _, edge := range issue.Dependents {
		ids[edge.IssueID] = struct{}{}
	}
	result := make([]string, 0, len(ids))
	for id := range ids {
		result = append(result, id)
	}
	sort.Strings(result)
	return result
}

func sameImpact(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]bool, len(b))
	for _, id := range b {
		if seen[id] {
			return false
		}
		seen[id] = true
	}
	for _, id := range a {
		if !seen[id] {
			return false
		}
	}
	return true
}

func sameDeletionEdges(a, b Issue) bool {
	edges := func(issue Issue) map[string]int {
		result := make(map[string]int, len(issue.Dependencies)+len(issue.Dependents))
		for _, edge := range issue.Dependencies {
			result["out\x00"+edge.DependsOnID+"\x00"+edge.Type]++
		}
		for _, edge := range issue.Dependents {
			result["in\x00"+edge.IssueID+"\x00"+edge.Type]++
		}
		return result
	}
	first, second := edges(a), edges(b)
	if len(first) != len(second) {
		return false
	}
	for edge, count := range first {
		if second[edge] != count {
			return false
		}
	}
	return true
}

// Update writes only supplied fields, together in one command. Callers supply
// changed values and should re-read Show after success; bd's write JSON is not
// used as an optimistic concurrency guarantee or a complete issue response.
func (c *Client) Update(ctx context.Context, id string, title *string, description *string) error {
	if title == nil && description == nil {
		return nil
	}
	if err := validateID(id); err != nil {
		return err
	}
	args := []string{"update", "--json"}
	if title != nil {
		args = append(args, "--title", *title)
	}
	if description != nil {
		args = append(args, "--body-file", "-")
		if *description == "" {
			args = append(args, "--allow-empty-description")
		}
	}
	// Cobra's -- boundary prevents a flag-looking ID being parsed as an option.
	args = append(args, "--", id)
	_, err := c.run(ctx, false, description, args...)
	return err
}

// SetStatus writes one explicitly selected issue's stored status, then returns
// the value read back from bd. Readiness from dependencies is a separate,
// derived condition: blocked is written as a status, never synthesized from
// prerequisites. A write failure may be ambiguous; inspect before retrying.
func (c *Client) SetStatus(ctx context.Context, id, status string) (Issue, error) {
	if err := validateID(id); err != nil {
		return Issue{}, err
	}
	switch status {
	case "open", "in_progress", "blocked", "closed":
	default:
		return Issue{}, fmt.Errorf("unsupported issue status %q: use open, in_progress, blocked, or closed", status)
	}
	_, err := c.run(ctx, false, nil, "update", "--json", "--status", status, "--", id)
	if err != nil {
		return Issue{}, fmt.Errorf("set status of %q to %q: %w; inspect the issue before retrying", id, status, err)
	}
	issue, err := c.Show(ctx, id)
	if err != nil {
		return Issue{}, fmt.Errorf("status update of %q succeeded, but read-back failed: %w; inspect the issue before retrying", id, err)
	}
	if issue.Status != status {
		return Issue{}, fmt.Errorf("status update of %q requested %q but bd read back %q; inspect the issue before retrying", id, status, issue.Status)
	}
	return issue, nil
}

// SetLabels replaces an issue's full label set from a comma-separated input.
// Empty or whitespace-only input clears it. Each value is trimmed, duplicates
// retain their first occurrence, and empty components are rejected before IO.
// It reads the current issue before writing, skipping equivalent sets (label
// order has no meaning). A successful write should be followed by Show by the
// caller; a CLI error can be ambiguous, so inspect before retrying.
func (c *Client) SetLabels(ctx context.Context, id, input string) error {
	if err := validateID(id); err != nil {
		return err
	}
	labels, err := parseLabels(input)
	if err != nil {
		return err
	}
	current, err := c.Show(ctx, id)
	if err != nil {
		return fmt.Errorf("read current labels for %q: %w", id, err)
	}
	if sameLabels(current.Labels, labels) {
		return nil
	}
	_, err = c.run(ctx, false, nil, "update", "--json", "--set-labels", strings.Join(labels, ","), "--", id)
	if err != nil {
		return fmt.Errorf("replace labels for %q: %w; inspect the issue before retrying", id, err)
	}
	return nil
}

func parseLabels(input string) ([]string, error) {
	if strings.TrimSpace(input) == "" {
		return nil, nil
	}
	seen := make(map[string]struct{})
	var labels []string
	for _, part := range strings.Split(input, ",") {
		label := strings.TrimSpace(part)
		if label == "" {
			return nil, errors.New("invalid comma-separated labels: empty label; remove extra commas")
		}
		if _, exists := seen[label]; !exists {
			seen[label] = struct{}{}
			labels = append(labels, label)
		}
	}
	return labels, nil
}

func sameLabels(current, desired []string) bool {
	if len(current) != len(desired) {
		return false
	}
	seen := make(map[string]struct{}, len(desired))
	for _, label := range desired {
		seen[label] = struct{}{}
	}
	for _, label := range current {
		if _, exists := seen[label]; !exists {
			return false
		}
		delete(seen, label)
	}
	return len(seen) == 0
}

func validateID(id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("an explicit nonempty issue ID is required; last-touched fallback is not supported")
	}
	return nil
}

func (c *Client) run(ctx context.Context, readonly bool, body *string, args ...string) ([]byte, error) {
	if strings.TrimSpace(c.directory) == "" {
		return nil, errors.New("select a beads project directory before running bd")
	}
	directory, err := filepath.Abs(c.directory)
	if err != nil {
		return nil, fmt.Errorf("resolve beads project directory: %w", err)
	}
	base := []string{"-C", directory, "--sandbox"}
	if readonly {
		base = append(base, "--readonly")
	}
	cmd := exec.CommandContext(ctx, "bd", append(base, args...)...)
	cmd.Dir = directory
	if body != nil {
		cmd.Stdin = strings.NewReader(*body)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("bd %s canceled: %w", args[0], ctx.Err())
		}
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("bd CLI not found; install bd and ensure it is on PATH: %w", err)
		}
		return nil, fmt.Errorf("bd %s in %q failed: %w; %s", args[0], c.directory, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// The wire relationships differ between list (edges) and show (issue records).
// Keep those decoders distinct while sharing the common issue field contract.
type issueFields Issue
type wireIssue struct {
	issueFields
	CreatedAt      *string           `json:"created_at"`
	UpdatedAt      *string           `json:"updated_at"`
	StartedAt      *string           `json:"started_at"`
	ClosedAt       *string           `json:"closed_at"`
	DependencyType string            `json:"dependency_type"`
	Dependencies   []json.RawMessage `json:"dependencies"`
	Dependents     []json.RawMessage `json:"dependents"`
}

func decodeIssues(output []byte, show bool, operation string) ([]Issue, error) {
	var rows []wireIssue
	if err := json.Unmarshal(output, &rows); err != nil {
		return nil, fmt.Errorf("bd %s returned invalid JSON: %w", operation, err)
	}
	if rows == nil {
		return nil, fmt.Errorf("bd %s returned invalid JSON issue array (null)", operation)
	}
	result := make([]Issue, 0, len(rows))
	for _, row := range rows {
		issue, err := row.issue(show)
		if err != nil {
			return nil, fmt.Errorf("bd %s returned invalid JSON issue %q: %w", operation, row.ID, err)
		}
		if issue.ID == "" {
			return nil, fmt.Errorf("bd %s returned an issue without an ID", operation)
		}
		result = append(result, issue)
	}
	return result, nil
}

func (w wireIssue) issue(show bool) (Issue, error) {
	issue := Issue(w.issueFields)
	for _, field := range []struct {
		raw    *string
		target **time.Time
	}{
		{w.CreatedAt, &issue.CreatedAt}, {w.UpdatedAt, &issue.UpdatedAt},
		{w.StartedAt, &issue.StartedAt}, {w.ClosedAt, &issue.ClosedAt},
	} {
		parsed, err := timestamp(field.raw)
		if err != nil {
			return Issue{}, err
		}
		*field.target = parsed
	}
	var err error
	issue.Dependencies, err = decodeEdges(w.Dependencies, issue.ID, false, show)
	if err != nil {
		return Issue{}, err
	}
	issue.Dependents, err = decodeEdges(w.Dependents, issue.ID, true, show)
	return issue, err
}

func decodeEdges(rows []json.RawMessage, id string, incoming, show bool) ([]Edge, error) {
	if rows == nil {
		return nil, nil
	}
	edges := make([]Edge, 0, len(rows))
	for _, raw := range rows {
		var edge Edge
		if show {
			var related wireIssue
			if err := json.Unmarshal(raw, &related); err != nil {
				return nil, err
			}
			issue, err := related.issue(true)
			if err != nil {
				return nil, err
			}
			if issue.ID == "" {
				return nil, errors.New("related issue missing ID")
			}
			edge = Edge{IssueID: id, DependsOnID: issue.ID, Type: related.DependencyType, RelatedIssue: &issue}
			if incoming {
				edge.IssueID, edge.DependsOnID = issue.ID, id
			}
		} else {
			var wire struct {
				Edge
				CreatedAt *string `json:"created_at"`
			}
			if err := json.Unmarshal(raw, &wire); err != nil {
				return nil, err
			}
			edge = wire.Edge
			var err error
			edge.CreatedAt, err = timestamp(wire.CreatedAt)
			if err != nil {
				return nil, err
			}
			if edge.IssueID == "" || edge.DependsOnID == "" {
				return nil, errors.New("list relationship missing issue_id or depends_on_id")
			}
		}
		edges = append(edges, edge)
	}
	return edges, nil
}

func timestamp(raw *string) (*time.Time, error) {
	if raw == nil || *raw == "" {
		return nil, nil
	}
	value, err := time.Parse(time.RFC3339Nano, *raw)
	if err != nil {
		return nil, fmt.Errorf("invalid timestamp %q: %w", *raw, err)
	}
	if value.IsZero() {
		return nil, nil
	}
	return &value, nil
}
