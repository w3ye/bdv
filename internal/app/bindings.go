package app

import "strings"

// BindingMode is the keyboard owner. Modal modes take precedence over Normal;
// typed fields own printable keys, so their parent mode's shortcuts do not run.
type BindingMode string

const (
	ModeNormal        BindingMode = "NORMAL"
	ModeSearch        BindingMode = "SEARCH"
	ModeMetadata      BindingMode = "METADATA"
	ModeCreation      BindingMode = "CREATE"
	ModeCreationField BindingMode = "CREATE FIELD"
	ModeLabels        BindingMode = "LABELS"
	ModeDelete        BindingMode = "DELETE"
	ModeStatus        BindingMode = "STATUS"
	ModeFilter        BindingMode = "FILTER"
	ModeEditor        BindingMode = "EDITOR"
)

// Binding describes an actionable key in one mode. Action is a stable semantic
// identifier for dispatch; Key is the actual Bubble Tea key string (or chord).
// Text input is deliberately not enumerated: any printable rune belongs to the
// active field, including keys that mean something else in normal mode.
type Binding struct {
	Key, Label, Group, Action string
}

var normalBindings = []Binding{
	{"j", "next issue", "Navigate", "next"},
	{"k", "previous issue", "Navigate", "previous"},
	{"gg", "first issue", "Navigate", "first"},
	{"G", "last issue", "Navigate", "last"},
	{"d", "details down", "Navigate", "details-down"},
	{"u", "details up", "Navigate", "details-up"},
	{"z", "branch (hover/selected)", "Navigate", "branch"},
	{"w", "focus marks/cursor on/off", "Navigate", "focus"},
	{"tab", "cycle List/Focused views", "Navigate", "cycle-view"},
	{"o", "hierarchy/dependency order", "Navigate", "order"},
	{" ", "Space: mark/unmark branch", "Navigate", "mark"},
	{"@", "parent", "Navigate", "parent"},
	{"p", "show parent", "Navigate", "show-parent"},
	{"P", "reveal full tree", "Navigate", "reveal-tree"},
	{"/", "search", "Find", "search"},
	{"]", "next match", "Find", "next-match"},
	{"[", "previous match", "Find", "previous-match"},
	{"n", "create", "Issues", "create"},
	{"e", "edit", "Issues", "edit"},
	{"l", "labels", "Issues", "labels"},
	{"m", "metadata", "Issues", "metadata"},
	{"c", "status", "Issues", "status"},
	{"D", "delete", "Issues", "delete"},
	{"f", "filter", "Application", "filter"},
	{"W", "watch on/off", "Application", "watch"},
	{"r", "reload", "Application", "reload"},
	{"?", "key palette", "Application", "palette"},
	{"q", "quit", "Application", "quit"},
	{"ctrl+c", "quit", "Application", "quit-force"},
}

var searchBindings = []Binding{
	{"enter", "confirm query", "Search", "confirm"},
	{"esc", "cancel search", "Search", "cancel"},
	{"backspace", "erase character", "Search", "erase"},
	{"ctrl+h", "erase character", "Search", "erase"},
	{"ctrl+c", "quit", "Application", "quit-force"},
}
var metadataBindings = []Binding{
	{"j", "line down", "Scroll", "line-down"}, {"down", "line down", "Scroll", "line-down"},
	{"k", "line up", "Scroll", "line-up"}, {"up", "line up", "Scroll", "line-up"},
	{"d", "half page down", "Scroll", "page-down"}, {"pgdown", "half page down", "Scroll", "page-down"},
	{"u", "half page up", "Scroll", "page-up"}, {"pgup", "half page up", "Scroll", "page-up"},
	{"m", "close", "Metadata", "close"}, {"esc", "close", "Metadata", "close"},
	{"ctrl+c", "quit", "Application", "quit-force"},
}
var creationBindings = []Binding{
	{"i", "ID", "Fields", "field-id"}, {"t", "Title", "Fields", "field-title"},
	{"d", "Description", "Fields", "field-description"}, {"p", "Priority", "Fields", "field-priority"},
	{"s", "Status", "Fields", "field-status"}, {"l", "Labels", "Fields", "field-labels"},
	{"a", "Parent", "Fields", "field-parent"}, {"e", "Dependencies", "Fields", "field-dependencies"},
	{"enter", "create / retry reload", "Form", "submit"}, {"esc", "cancel form", "Form", "cancel"},
	{"ctrl+c", "quit", "Application", "quit-force"},
}
var creationFieldBindings = []Binding{
	{"enter", "leave field", "Field", "leave"}, {"esc", "leave field", "Field", "leave"},
	{"ctrl+o", "newline (Description only)", "Field", "newline"},
	{"left", "cursor left", "Edit text", "left"}, {"right", "cursor right", "Edit text", "right"},
	{"home", "start", "Edit text", "home"}, {"ctrl+a", "start", "Edit text", "home"},
	{"end", "end", "Edit text", "end"}, {"ctrl+e", "end", "Edit text", "end"},
	{"backspace", "erase left", "Edit text", "erase-left"}, {"ctrl+h", "erase left", "Edit text", "erase-left"},
	{"delete", "erase right", "Edit text", "erase-right"},
	{"ctrl+c", "quit", "Application", "quit-force"},
}
var labelBindings = []Binding{
	{"enter", "save / retry reload", "Labels", "save"}, {"esc", "cancel", "Labels", "cancel"},
	{"left", "cursor left", "Edit text", "left"}, {"right", "cursor right", "Edit text", "right"},
	{"home", "start", "Edit text", "home"}, {"ctrl+a", "start", "Edit text", "home"},
	{"end", "end", "Edit text", "end"}, {"ctrl+e", "end", "Edit text", "end"},
	{"backspace", "erase left", "Edit text", "erase-left"}, {"ctrl+h", "erase left", "Edit text", "erase-left"},
	{"delete", "erase right", "Edit text", "erase-right"},
	{"ctrl+c", "quit", "Application", "quit-force"},
}
var deleteBindings = []Binding{
	{"enter", "confirm / retry reload", "Delete", "confirm"},
	{"esc", "cancel", "Delete", "cancel"}, {"n", "cancel if not typing ID", "Delete", "cancel-conditional"},
	{"down", "impact down", "Scroll", "down"}, {"pgdown", "impact down", "Scroll", "down"},
	{"up", "impact up", "Scroll", "up"}, {"pgup", "impact up", "Scroll", "up"},
	{"backspace", "erase character", "Input", "erase"}, {"ctrl+h", "erase character", "Input", "erase"},
	{"ctrl+c", "quit", "Application", "quit-force"},
}
var statusBindings = []Binding{
	{"c", "closed", "Status", "closed"}, {"o", "open", "Status", "open"},
	{"i", "in_progress", "Status", "in_progress"}, {"b", "blocked", "Status", "blocked"},
	{"esc", "cancel (1s timeout)", "Status", "cancel"},
	{"ctrl+c", "quit", "Application", "quit-force"},
}
var filterBindings = []Binding{
	{"a", "all", "Filter", "all"}, {"o", "open", "Filter", "open"},
	{"b", "blocked", "Filter", "blocked"}, {"c", "closed", "Filter", "closed"},
	{"i", "in_progress", "Filter", "in_progress"},
	{"esc", "cancel (1s timeout)", "Filter", "cancel"},
	{"ctrl+c", "quit", "Application", "quit-force"},
}

// During editor handoff there are no bdv shortcuts: the external process owns
// the terminal until it exits.
var editorBindings = []Binding{}

// Bindings returns the ordered, grouped catalog for a keyboard owner. Treat the
// returned slice as read-only. Callers can render a palette without duplicating
// shortcut labels or guessing which layer receives keystrokes.
func Bindings(mode BindingMode) []Binding {
	switch mode {
	case ModeNormal:
		return normalBindings
	case ModeSearch:
		return searchBindings
	case ModeMetadata:
		return metadataBindings
	case ModeCreation:
		return creationBindings
	case ModeCreationField:
		return creationFieldBindings
	case ModeLabels:
		return labelBindings
	case ModeDelete:
		return deleteBindings
	case ModeStatus:
		return statusBindings
	case ModeFilter:
		return filterBindings
	case ModeEditor:
		return editorBindings
	default:
		return nil
	}
}

// BindingAction returns the semantic action for a key in the owning mode.
func BindingAction(mode BindingMode, key string) string {
	for _, binding := range Bindings(mode) {
		if binding.Key == key {
			return binding.Action
		}
	}
	return ""
}

// BindingKey finds a mode's key by semantic action (useful for chord prefixes).
func BindingKey(mode BindingMode, action string) string {
	for _, binding := range Bindings(mode) {
		if binding.Action == action {
			return binding.Key
		}
	}
	return ""
}

// BindingSummary renders short, consistent mode hints for footers and CLI help.
func BindingSummary(mode BindingMode) string {
	var out strings.Builder
	out.WriteString(string(mode))
	for _, binding := range Bindings(mode) {
		if binding.Key == "ctrl+c" {
			continue // global emergency quit is explained in CLI help, not every footer.
		}
		out.WriteString(" · ")
		out.WriteString(binding.Key)
		out.WriteByte(' ')
		out.WriteString(binding.Label)
	}
	return out.String()
}

// BindingHelp lists grouped, mode-specific shortcuts. It shares the catalog
// with BindingSummary and action lookup, rather than retyping a second key map.
func BindingHelp() string {
	var out strings.Builder
	for _, mode := range []BindingMode{ModeNormal, ModeSearch, ModeMetadata, ModeCreation, ModeCreationField, ModeLabels, ModeDelete, ModeStatus, ModeFilter, ModeEditor} {
		out.WriteString("\n")
		out.WriteString(string(mode))
		if mode == ModeEditor {
			out.WriteString(": external editor owns all keys until it exits.\n")
			continue
		}
		out.WriteString(" (groups):\n")
		lastGroup := ""
		for _, binding := range Bindings(mode) {
			if binding.Group != lastGroup {
				lastGroup = binding.Group
				out.WriteString("  ")
				out.WriteString(lastGroup)
				out.WriteString(":\n")
			}
			out.WriteString("    ")
			out.WriteString(binding.Key)
			out.WriteString(" — ")
			out.WriteString(binding.Label)
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// Creation's eight letter jumps must remain visible on an 80-column form.
// Compress only that group; the full per-field labels stay in the catalog/help.
func creationFooter() string {
	var out strings.Builder
	out.WriteString(string(ModeCreation))
	first := true
	for _, binding := range Bindings(ModeCreation) {
		if binding.Group == "Fields" {
			if first {
				out.WriteString(" · ")
				first = false
			} else {
				out.WriteByte('/')
			}
			out.WriteString(strings.ToUpper(binding.Key))
		} else if binding.Group == "Form" {
			if !first {
				out.WriteString(" jump")
				first = true
			}
			out.WriteString(" · ")
			out.WriteString(binding.Key)
			out.WriteByte(' ')
			out.WriteString(binding.Label)
		}
	}
	return out.String()
}

var (
	normalBindingFooter        = BindingSummary(ModeNormal)
	statusBindingFooter        = strings.TrimPrefix(BindingSummary(ModeStatus), string(ModeStatus))
	filterBindingFooter        = BindingSummary(ModeFilter)
	creationBindingFooter      = creationFooter()
	creationFieldBindingFooter = strings.TrimPrefix(BindingSummary(ModeCreationField), string(ModeCreationField))
	metadataBindingFooter      = BindingSummary(ModeMetadata)
	labelBindingFooter         = BindingSummary(ModeLabels)
	deleteBindingFooter        = BindingSummary(ModeDelete)
)
var normalFirstChord = BindingKey(ModeNormal, "first")
