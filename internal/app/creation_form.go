package app

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"bdv/internal/beads"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

const (
	createID = iota
	createTitle
	createDescription
	createPriority
	createStatus
	createLabels
	createParent
	createDependencies
	createFieldCount
)

var creationHints = [createFieldCount]string{"I ID", "T Title", "D Description", "P Priority", "S Status", "L Labels", "A Parent", "E Dependencies"}
var creationKeys = [createFieldCount]string{"i", "t", "d", "p", "s", "l", "a", "e"}

type creationForm struct {
	values  [createFieldCount]string
	errors  [createFieldCount]string
	focused int // -1 means the letter-jump/submit layer owns the keyboard.
	cursor  int // rune offset in the focused field
	ready   bool
}

func newCreationForm() creationForm { return creationForm{focused: -1} }

func (f *creationForm) update(key tea.KeyMsg) bool {
	name := key.String()
	if f.focused < 0 {
		for i, letter := range creationKeys {
			if strings.EqualFold(name, letter) {
				f.focused = i
				f.cursor = utf8.RuneCountInString(f.values[i])
				return false
			}
		}
		if name == "esc" {
			return true
		}
		return false
	}
	i := f.focused
	if key.Type == tea.KeySpace {
		f.replace(i, f.cursor, f.cursor, " ")
		f.cursor++
		return false
	}
	switch name {
	case "esc", "enter":
		f.focused = -1
	case "left":
		f.cursor = max(0, f.cursor-1)
	case "right":
		f.cursor = min(utf8.RuneCountInString(f.values[i]), f.cursor+1)
	case "home", "ctrl+a":
		f.cursor = 0
	case "end", "ctrl+e":
		f.cursor = utf8.RuneCountInString(f.values[i])
	case "backspace", "ctrl+h":
		if f.cursor > 0 {
			f.replace(i, f.cursor-1, f.cursor, "")
			f.cursor--
		}
	case "delete":
		if f.cursor < utf8.RuneCountInString(f.values[i]) {
			f.replace(i, f.cursor, f.cursor+1, "")
		}
	case "ctrl+o":
		if i == createDescription {
			f.replace(i, f.cursor, f.cursor, "\n")
			f.cursor++
		}
	default:
		if key.Type == tea.KeyRunes {
			var text strings.Builder
			for _, r := range key.Runes {
				if r == '\n' && i == createDescription || !unicode.IsControl(r) {
					text.WriteRune(r)
				}
			}
			added := text.String()
			if added != "" {
				f.replace(i, f.cursor, f.cursor, added)
				f.cursor += utf8.RuneCountInString(added)
			}
		}
	}
	return false
}

func (f *creationForm) replace(i, start, end int, text string) {
	runes := []rune(f.values[i])
	f.values[i] = string(runes[:start]) + text + string(runes[end:])
	f.errors[i] = ""
	f.ready = false
}

// validatedRequest is the complete pre-write boundary; it annotates each
// invalid field and returns only a request that can be submitted.
func (f *creationForm) validatedRequest() (beads.CreateRequest, error) {
	f.errors = [createFieldCount]string{}
	f.ready = false
	request := beads.CreateRequest{
		ID:          strings.TrimSpace(f.values[createID]),
		Title:       strings.TrimSpace(f.values[createTitle]),
		Description: f.values[createDescription],
		Status:      strings.TrimSpace(f.values[createStatus]),
		Parent:      strings.TrimSpace(f.values[createParent]),
	}
	if request.Title == "" {
		f.errors[createTitle] = "Title is required"
	}
	if request.ID != "" {
		f.errors[createID] = creationIDError(request.ID)
	}
	if raw := strings.TrimSpace(f.values[createPriority]); raw != "" {
		if len(raw) != 1 || raw[0] < '0' || raw[0] > '4' {
			f.errors[createPriority] = "Use a number from 0 to 4"
		} else {
			priority := int(raw[0] - '0')
			request.Priority = &priority
		}
	}
	if request.Status != "" {
		switch request.Status {
		case "open", "in_progress", "blocked", "deferred", "closed":
		default:
			f.errors[createStatus] = "Use open, in_progress, blocked, deferred or closed"
		}
	}
	request.Labels = creationList(f.values[createLabels], &f.errors[createLabels], false)
	if request.Parent != "" {
		f.errors[createParent] = creationIDError(request.Parent)
	}
	request.Prerequisites = creationList(f.values[createDependencies], &f.errors[createDependencies], true)
	for i, message := range f.errors {
		if message != "" {
			return beads.CreateRequest{}, fmt.Errorf("%s: %s", creationHints[i], message)
		}
	}
	f.ready = true
	return request, nil
}

func creationIDError(id string) string {
	if strings.IndexFunc(id, unicode.IsSpace) >= 0 || strings.ContainsAny(id, ",:") {
		return "ID cannot contain whitespace, commas or colons"
	}
	for _, r := range id {
		if unicode.IsControl(r) {
			return "ID cannot contain control characters"
		}
	}
	return ""
}

func creationList(raw string, fieldError *string, ids bool) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		item := strings.TrimSpace(part)
		if item == "" {
			*fieldError = "Remove empty comma-separated entries"
			continue
		}
		if ids {
			if problem := creationIDError(item); problem != "" {
				*fieldError = problem
				continue
			}
		}
		result = append(result, item)
	}
	return result
}

func (m model) renderCreation() string {
	width, height := max(1, m.width), max(1, m.height)
	g := newPanel(0, width, max(1, height-1))
	contentWidth := max(1, g.contentWidth())
	rows := make([]string, 0, createFieldCount*2+2)
	positions := [createFieldCount]int{}
	for i, hint := range creationHints {
		positions[i] = len(rows)
		marker := "  "
		if m.creation.focused == i {
			marker = "> "
		} else if m.creation.errors[i] != "" {
			marker = "! "
		}
		value := m.creation.values[i]
		if i == createDescription {
			value = strings.ReplaceAll(value, "\n", " ↵ ")
		}
		if value == "" && m.creation.focused != i {
			value = "(empty)"
		}
		label := hint
		if contentWidth < 32 {
			label = hint[:1]
		}
		line := marker + label + ": "
		if m.creation.focused == i {
			// Keep the insertion point visible even in a narrow terminal or
			// when editing a long field; the stored value is never truncated.
			before := m.creation.values[i]
			runes := []rune(before)
			before = string(runes[:m.creation.cursor])
			after := string(runes[m.creation.cursor:])
			if i == createDescription {
				before = strings.ReplaceAll(before, "\n", " ↵ ")
				after = strings.ReplaceAll(after, "\n", " ↵ ")
			}
			before, after = printable(before), printable(after)
			for before != "" && ansi.StringWidth(line+before+"│") > contentWidth {
				_, size := utf8.DecodeRuneInString(before)
				before = before[size:]
			}
			line += before + "│" + after
		} else {
			line += printable(value)
			if m.creation.errors[i] != "" {
				line += " · " + m.creation.errors[i]
			}
		}
		rows = append(rows, ansi.Truncate(line, contentWidth, "…"))
	}
	rows = append(rows, "", "Type task · optional fields may be blank")
	start := 0
	if m.creation.focused >= 0 && positions[m.creation.focused] >= g.rows {
		start = positions[m.creation.focused] - g.rows + 1
	}
	if m.creation.focused < 0 {
		for i, message := range m.creation.errors {
			if message != "" {
				start = max(0, positions[i]-g.rows+1)
				break
			}
		}
	}
	start = min(start, max(0, len(rows)-g.rows))
	heading := "Create issue · task"
	if start > 0 || start+g.rows < len(rows) {
		heading = fmt.Sprintf("Create issue · fields %d-%d/%d", start+1, min(start+g.rows, createFieldCount), createFieldCount)
	}
	lines := renderPanel(g, heading, rows[start:])
	if height > g.height {
		footer := "I/T/D/P/S/L/A/E jump · Enter create · Esc cancel"
		switch {
		case m.creationPending:
			footer = "Creating issue… · wait for bd to finish · Ctrl+C quit"
		case m.creation.focused >= 0:
			footer = "EDIT " + creationHints[m.creation.focused] + " · Enter/Esc leave · Ctrl+O newline in Description"
		case m.creationError != "":
			footer = printable(m.creationError)
			if m.creationWriteFailed {
				footer += " · inspect the project; Esc closes this form, no retry here"
			}
		case m.creationCreatedID != "":
			footer = "Created " + printable(m.creationCreatedID) + " · loading issue… Enter retries reload only"
		default:
			for _, problem := range m.creation.errors {
				if problem != "" {
					footer = problem + " · choose a field to correct"
					break
				}
			}
		}
		lines = append(lines, fit(footer, width))
	}
	return strings.Join(lines, "\n")
}
