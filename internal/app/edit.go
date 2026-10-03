package app

import (
	"context"
	"fmt"
	"os"
	"strings"
	"unicode"

	"bdv/internal/beads"
)

// The description begins immediately after the marker's newline; no newline is
// added to or removed from the description. The two headers are not editable.
const documentPrefix = "Title: "
const descriptionMarker = "\n\nDescription:\n"

type issueUpdater interface {
	Update(context.Context, string, *string, *string) error
}

// parseEditorArgs interprets POSIX-style quoting and escapes in an editor
// setting without expansion or a shell. The issue path is always a separate
// final argument, never part of the configured command string.
func parseEditorArgs(spec string) ([]string, error) {
	var args []string
	var word strings.Builder
	quote, active := rune(0), false
	runes := []rune(spec)
	for i := 0; i < len(runes); i++ {
		switch r := runes[i]; {
		case quote == 0 && unicode.IsSpace(r):
			if active {
				args = append(args, word.String())
				word.Reset()
				active = false
			}
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' && quote == 0:
			quote, active = r, true
		case r == '"' && quote == 0:
			quote, active = r, true
		case r == '"' && quote == '"':
			quote = 0
		case r == '\\' && quote != '\'':
			if i+1 == len(runes) {
				return nil, fmt.Errorf("trailing escape")
			}
			next := runes[i+1]
			if quote == 0 || strings.ContainsRune("$`\"\\\n", next) {
				i++
				if next != '\n' {
					word.WriteRune(next)
				}
			} else {
				word.WriteRune(r)
			}
			active = true
		default:
			word.WriteRune(r)
			active = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unclosed quote")
	}
	if active {
		args = append(args, word.String())
	}
	if len(args) == 0 || args[0] == "" {
		return nil, fmt.Errorf("missing executable")
	}
	return args, nil
}

// prepareIssueDocument creates a private editor file. The caller passes its
// path to the editor and then to persistIssueDocument with this same snapshot.
func prepareIssueDocument(issue beads.Issue) (string, error) {
	if err := validateDocumentTitle(issue.Title); err != nil {
		return "", fmt.Errorf("cannot edit issue %q: %w", issue.ID, err)
	}
	file, err := os.CreateTemp("", "bdv-issue-*.md")
	if err != nil {
		return "", fmt.Errorf("create editable issue document: %w", err)
	}
	path := file.Name()
	if _, err = file.WriteString(documentPrefix + issue.Title + descriptionMarker + issue.Description); err != nil {
		file.Close()
		os.Remove(path)
		return "", fmt.Errorf("write editable issue document: %w", err)
	}
	if err = file.Close(); err != nil {
		// The written document might still be usable; keep it for recovery.
		return "", fmt.Errorf("close editable issue document %q (file retained): %w", path, err)
	}
	return path, nil
}

// persistIssueDocument validates the entire file before updating either field.
// On any read, parse or update error the file stays in place for recovery. The
// bool reports whether bd was updated; success (including unchanged content)
// removes the file. Callers should re-read the issue after a successful update.
func persistIssueDocument(ctx context.Context, updater issueUpdater, issue beads.Issue, path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("read edited issue document %q: %w; restore the file or reopen the editor", path, err)
	}
	title, description, err := parseIssueDocument(string(data))
	if err != nil {
		return false, fmt.Errorf("invalid edited issue document %q: %w; correct it and retry (file retained)", path, err)
	}
	var changedTitle, changedDescription *string
	if title != issue.Title {
		changedTitle = &title
	}
	if description != issue.Description {
		changedDescription = &description
	}
	if changedTitle != nil || changedDescription != nil {
		if err := updater.Update(ctx, issue.ID, changedTitle, changedDescription); err != nil {
			return false, fmt.Errorf("update issue %q: %w; edited document retained at %q for recovery", issue.ID, err, path)
		}
	}
	if err := os.Remove(path); err != nil {
		return changedTitle != nil || changedDescription != nil, fmt.Errorf("issue document processed, but could not remove temporary file %q: %w", path, err)
	}
	return changedTitle != nil || changedDescription != nil, nil
}

func parseIssueDocument(document string) (string, string, error) {
	if !strings.HasPrefix(document, documentPrefix) {
		return "", "", fmt.Errorf("first line must start with %q", documentPrefix)
	}
	line, remainder, found := strings.Cut(document[len(documentPrefix):], "\n")
	if !found {
		return "", "", fmt.Errorf("missing blank line and Description: header after title")
	}
	if err := validateDocumentTitle(line); err != nil {
		return "", "", err
	}
	if !strings.HasPrefix(remainder, descriptionMarker[1:]) {
		return "", "", fmt.Errorf("expected a blank line followed by Description: on its own line; no fields were updated")
	}
	return line, remainder[len(descriptionMarker)-1:], nil
}

func validateDocumentTitle(title string) error {
	if strings.TrimSpace(title) == "" {
		return fmt.Errorf("Title must not be blank")
	}
	if strings.ContainsAny(title, "\r\n\x00") {
		return fmt.Errorf("Title must be a single line without carriage returns or NUL bytes")
	}
	return nil
}
