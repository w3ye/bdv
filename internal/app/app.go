// Package app owns the interactive program and its asynchronous loading state.
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"bdv/internal/beads"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
)

// Loader is the I/O boundary between the UI and the selected beads project.
type Loader interface {
	Load(context.Context) ([]beads.Issue, error)
}

// Run restores the terminal through Bubble Tea's lifecycle and cancels pending
// CLI work on every exit path, including startup errors and external shutdown.
func Run(ctx context.Context, loader Loader, options ...tea.ProgramOption) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	options = append([]tea.ProgramOption{tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithContext(ctx)}, options...)
	initialized := false
	m := newModel(ctx, loader)
	m.initialized = &initialized
	program := tea.NewProgram(m, options...)
	_, err := program.Run()
	if err != nil {
		// Bubble Tea can return during startup after entering the alternate
		// screen but before its normal shutdown. Kill only cancels; explicitly
		// release the terminal as well. With no read loop, this may take 500ms.
		program.Kill()
		// Before Init, the renderer may exist without having started; releasing
		// it would block forever trying to stop its nonexistent render loop.
		if initialized {
			if restoreErr := program.ReleaseTerminal(); restoreErr != nil {
				return errors.Join(err, fmt.Errorf("restore terminal: %w", restoreErr))
			}
		}
	}
	return err
}

type loadedMsg struct {
	issues     []beads.Issue
	err        error
	generation uint64
}

type watchTickMsg struct {
	generation uint64
	id         uint64
}
type statusTickMsg struct {
	generation uint64
}
type filterTickMsg struct {
	generation uint64
}

type statusSavedMsg struct {
	id     string
	status string
	issue  beads.Issue
	err    error
}

type editorExitMsg struct {
	err error
}

type editorPersistedMsg struct {
	changed bool
	err     error
}
type metadataMsg struct {
	id         string
	generation uint64
	issue      beads.Issue
	err        error
}

type createdMsg struct {
	id  string
	err error
}
type labelsSavedMsg struct {
	id  string
	err error
}

// issueFilter describes the active projection of the complete bd issue list.
// The zero value deliberately starts with the complete trees of open roots.
type issueFilter uint8

const (
	filterOpenTrees issueFilter = iota
	filterAll
	filterOpen
	filterBlocked
	filterClosed
	filterInProgress
)

func (f issueFilter) name() string {
	switch f {
	case filterAll:
		return "all"
	case filterOpen:
		return "open"
	case filterBlocked:
		return "blocked"
	case filterClosed:
		return "closed"
	case filterInProgress:
		return "in_progress"
	default:
		return "open trees"
	}
}

// matches reports whether an issue qualifies its tree for a status filter.
// filterOpenTrees matches roots only instead (see openTreeScope),
// so callers must not route it through here.
func (f issueFilter) matches(issue beads.Issue) bool {
	switch f {
	case filterOpen:
		return issue.Status == "open"
	case filterBlocked:
		return issue.Status == "blocked"
	case filterClosed:
		return issue.Status == "closed"
	case filterInProgress:
		return issue.Status == "in_progress"
	default:
		return true
	}
}

// filterAdmits reports whether the active filter includes the issue in the
// unfocused projection. Tree eligibility always comes from the complete
// tree, so focus cannot admit a descendant of a non-open global root.
func (m *model) filterAdmits(issue beads.Issue) bool {
	if m.treeRootID != "" {
		return m.rowContains(issue.ID)
	}
	if m.filter == filterOpenTrees {
		return openTreeMembership(m.fullRows)[issue.ID]
	}
	return matchingTreeMembership(m.fullRows, m.filter.matches)[issue.ID]
}

type model struct {
	initialized         *bool
	ctx                 context.Context
	loader              Loader
	spinner             spinner.Model
	issues              []beads.Issue
	rows                []treeRow
	fullRows            []treeRow
	scopeRows           []treeRow
	dependencyView      bool
	dependencyContexts  map[string]string
	filter              issueFilter
	collapsed           map[string]map[string]bool
	hasLoaded           bool
	loadPending         bool
	loadGeneration      uint64
	loadCancel          context.CancelFunc
	pendingReload       bool
	watchEnabled        bool
	watchGeneration     uint64
	watchTickPending    bool
	watchTickID         uint64
	watchPaused         bool
	statusArmed         bool
	statusGeneration    uint64
	statusDeadline      time.Time
	statusID            string
	filterArmed         bool
	filterGeneration    uint64
	filterDeadline      time.Time
	statusPending       bool
	statusReloadID      string
	statusReloadValue   string
	statusMessage       string
	editing             bool
	editError           string
	editIssue           beads.Issue
	editPath            string
	focusRootID         string
	focusIDs            map[string]bool
	focusSnapshotKey    string
	snapshotCollapsed   map[string]map[string]bool
	markedIDs           map[string]bool
	treeRootID          string
	focusReturnScroll   int
	focusReturnTopID    string
	focusedView         bool
	listView            *viewState
	retainedFocus       *viewState
	selected            int
	hoveredID           string
	scroll              int
	detailsScroll       int
	metadataOpen        bool
	metadataID          string
	metadataScroll      int
	metadataShown       *beads.Issue
	metadataError       string
	metadataPending     bool
	metadataGeneration  uint64
	metadataCancel      context.CancelFunc
	creationOpen        bool
	creation            creationForm
	creationPending     bool
	creationWriteFailed bool
	creationCreatedID   string
	creationReloadID    string
	creationError       string
	labelsOpen          bool
	labelsID            string
	labelsInput         string
	labelsCursor        int
	labelsPending       bool
	labelsSavedID       string
	labelsReloadID      string
	labelsError         string
	deleteOpen          bool
	deleteID            string
	deleteTitle         string
	deleteInput         string
	deleteScroll        int
	deleteStage         int
	deletePreview       deletePreview
	deleteError         string
	deleteWriting       bool
	deletePending       bool
	deleteSaved         bool
	deleteGeneration    uint64
	deleteNextID        string
	deletePreviousID    string
	detailsCache        *detailRenderCache
	feedback            string
	searching           bool
	searchInput         string
	searchQuery         string
	searchOriginID      string
	searchOriginTopID   string
	searchOpened        map[string]bool
	searchOpenedScope   map[string]bool
	searchScopeFeedback string
	searchOriginScroll  int
	searchOriginDetails int
	pendingG            bool
	paletteOpen         bool
	paletteScroll       int
	err                 error
	loading             bool
	quitting            bool
	width               int
	height              int
}

func newModel(ctx context.Context, loader Loader) model {
	s := spinner.New(spinner.WithSpinner(spinner.Dot))
	return model{ctx: ctx, loader: loader, spinner: s, loading: true, loadPending: true, width: 80, height: 24, detailsCache: new(detailRenderCache)}
}

func (m model) Init() tea.Cmd {
	if m.initialized != nil {
		*m.initialized = true
	}
	return tea.Batch(m.load(), m.spinner.Tick)
}

func (m model) load() tea.Cmd {
	return m.loadWithContext(m.ctx)
}

func (m model) loadWithContext(ctx context.Context) tea.Cmd {
	// Constructing the command never invokes the CLI. Bubble Tea executes it
	// outside Init/Update, leaving keyboard and resize events responsive.
	generation := m.watchGeneration
	return func() tea.Msg {
		issues, err := m.loader.Load(ctx)
		return loadedMsg{issues: issues, err: err, generation: generation}
	}
}

func (m *model) startLoad() tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	m.loadCancel = cancel
	m.loadGeneration = m.watchGeneration
	m.loadPending = true
	return m.loadWithContext(ctx)
}

// Only one timer is scheduled at a time. A tick schedules its successor rather
// than starting an independent loop; generation tags retire old timers.
func (m *model) scheduleWatch() tea.Cmd {
	if !m.watchEnabled || m.watchPaused || m.quitting || m.watchTickPending || m.ctx.Err() != nil {
		return nil
	}
	m.watchTickPending = true
	m.watchTickID++
	generation, id := m.watchGeneration, m.watchTickID
	return tea.Tick(time.Second, func(time.Time) tea.Msg {
		return watchTickMsg{generation: generation, id: id}
	})
}

func (m *model) invalidateWatch() {
	m.watchGeneration++
	m.watchTickPending = false
	if m.loadPending && m.loadCancel != nil {
		m.loadCancel()
	}
}

func (m *model) toggleWatch() tea.Cmd {
	m.watchEnabled = !m.watchEnabled
	if !m.watchEnabled {
		if m.loadPending && m.loadCancel == nil {
			// Init's first load has no cancellation handle. Retire its timer
			// without invalidating the result needed to populate the view.
			m.watchTickPending = false
			return nil
		}
		m.invalidateWatch()
		return nil
	}
	return m.scheduleWatch()
}

// pauseWatch prevents refreshes while another process owns the terminal.
// resumeWatch starts a new generation so editor-era results cannot replace it.
func (m *model) pauseWatch() {
	m.watchPaused = true
	m.pendingReload = false
	m.invalidateWatch()
}

func (m *model) resumeWatch() tea.Cmd {
	m.watchPaused = false
	m.invalidateWatch()
	if m.ctx.Err() != nil {
		return nil
	}
	if m.loadPending {
		m.pendingReload = true
		return m.scheduleWatch()
	}
	m.loading = !m.hasLoaded
	return tea.Batch(m.startLoad(), m.scheduleWatch(), m.spinner.Tick)
}

// reloadCreated never repeats a write. A known ID remains on the form until a
// fresh project list actually contains it, including after failed refreshes.
func (m *model) reloadCreated() tea.Cmd {
	m.creationReloadID = m.creationCreatedID
	return m.resumeWatch()
}

func (m model) rowContains(id string) bool {
	for i := range m.scopeRows {
		if m.scopeRows[i].Issue.ID == id {
			return true
		}
	}
	return false
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.quitting {
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if m.paletteOpen {
			m.updatePalette(msg.String())
			return m, nil
		}
		key := msg.String()
		normalAction := BindingAction(ModeNormal, key)
		if normalAction != "branch" && normalAction != "palette" {
			m.hoveredID = ""
		}
		if normalAction == "quit-force" {
			m.quitting = true
			m.invalidateWatch()
			m.cancelStatusChord()
			m.cancelFilterChord()
			return m, tea.Quit
		}
		if m.editing {
			return m, nil
		}
		if m.deleteOpen {
			return m, m.updateDelete(msg)
		}
		if m.creationOpen {
			if m.creationPending {
				return m, nil
			}
			if key == "enter" && m.creation.focused < 0 {
				if m.creationWriteFailed {
					return m, nil
				}
				if m.creationCreatedID != "" {
					m.creationError = ""
					return m, m.reloadCreated()
				}
				request, err := m.creation.validatedRequest()
				if err != nil {
					return m, nil
				}
				creator, ok := m.loader.(interface {
					Create(context.Context, beads.CreateRequest) (string, error)
				})
				if !ok {
					m.creationError = "Creation unavailable: this project loader does not support bd create."
					return m, nil
				}
				m.creationPending = true
				m.creationError = ""
				m.pauseWatch()
				ctx := m.ctx
				return m, func() tea.Msg {
					id, err := creator.Create(ctx, request)
					return createdMsg{id: id, err: err}
				}
			}
			if m.creation.update(msg) {
				m.creationOpen = false
				m.creationError = ""
			}
			return m, nil
		}
		if m.labelsOpen {
			return m, m.updateLabels(msg)
		}
		if m.metadataOpen {
			switch BindingAction(ModeMetadata, key) {
			case "close":
				m.closeMetadata()
			case "line-down":
				m.scrollMetadata(1)
			case "line-up":
				m.scrollMetadata(-1)
			case "page-down":
				m.scrollMetadata(max(1, m.metadataGeometry().rows/2))
			case "page-up":
				m.scrollMetadata(-max(1, m.metadataGeometry().rows/2))
			}
			return m, nil
		}
		if m.searching {
			m.updateSearch(msg)
			return m, nil
		}
		if m.filterArmed {
			if time.Now().Before(m.filterDeadline) {
				if filter, ok := filterChordChoice(key); ok {
					m.cancelFilterChord()
					m.setFilter(filter)
					return m, nil
				}
			}
			m.cancelFilterChord()
			return m, nil
		}
		if m.statusArmed {
			if key == "esc" {
				m.cancelStatusChord()
				return m, nil
			}
			if time.Now().Before(m.statusDeadline) {
				if status, ok := statusChordChoice(key); ok {
					id := m.statusID
					m.cancelStatusChord()
					m.statusPending = true
					m.statusID = id
					m.statusMessage = "Updating " + printable(id) + " to " + status + "…"
					m.pauseWatch()
					updater := m.loader.(interface {
						SetStatus(context.Context, string, string) (beads.Issue, error)
					})
					ctx := m.ctx
					return m, func() tea.Msg {
						issue, err := updater.SetStatus(ctx, id, status)
						return statusSavedMsg{id: id, status: status, issue: issue, err: err}
					}
				}
			}
			m.cancelStatusChord()
			return m, nil
		}
		if normalAction == "palette" {
			m.paletteOpen = true
			m.paletteScroll = 0
			return m, nil
		}
		action := normalAction
		if m.statusPending {
			// Status writes leave navigation available, but must finish before
			// another write can acquire the shared watcher pause.
			switch action {
			case "status", "create", "labels", "delete", "edit":
				return m, nil
			}
		} else if action != "" {
			m.statusMessage = ""
		}
		if action == "status" {
			return m, m.armStatusChord()
		}
		if action == "filter" {
			return m, m.armFilterChord()
		}
		if action == "metadata" {
			return m, m.openMetadata()
		}
		if action == "quit" {
			m.quitting = true
			m.invalidateWatch()
			return m, tea.Quit
		}
		if action == "search" {
			m.searching = true
			m.searchInput = ""
			m.searchOriginScroll, m.searchOriginDetails = m.scroll, m.detailsScroll
			m.searchOriginID = m.selectedID()
			m.searchOriginTopID = ""
			if top := m.visibleIssueStart(); top < len(m.rows) {
				m.searchOriginTopID = m.rows[top].Issue.ID
			}
			m.searchOpened = nil
			m.pendingG = false
			m.feedback = ""
			return m, nil
		}
		// The first key of the normal-mode first-issue chord arms the second.
		if m.pendingG && action == "mark" {
			m.pendingG = false
			return m, nil
		}
		if len(normalFirstChord) == 2 && key == normalFirstChord[:1] && m.pendingG {
			m.pendingG = false
			m.selectRow(0)
			return m, nil
		}
		m.pendingG = len(normalFirstChord) == 2 && key == normalFirstChord[:1]
		switch action {
		case "delete":
			return m, m.openDelete()
		case "create":
			m.creationOpen = true
			m.creation = newCreationForm()
			m.creationPending = false
			m.creationWriteFailed = false
			m.creationCreatedID = ""
			m.creationReloadID = ""
			m.creationError = ""
			m.pendingG = false
			return m, nil
		case "labels":
			m.openLabels()
			return m, nil
		case "edit":
			return m.openEditor()
		case "details-down":
			m.scrollDetails(1)
		case "details-up":
			m.scrollDetails(-1)
		case "next":
			m.selectRow(m.selected + 1)
		case "branch":
			id := m.hoveredID
			row := -1
			for i := range m.rows {
				if m.rows[i].Issue.ID == id && id != "" {
					row = i
					break
				}
			}
			if row < 0 {
				id = m.selectedID()
				row = m.selected
			}
			if id == "" {
				m.feedback = "No issue selected to collapse."
			} else if !m.canCollapse(id) {
				m.feedback = "Issue " + printable(id) + " has no children to collapse."
			} else {
				m.selectRow(row)
				m.toggleCollapse()
				m.feedback = ""
			}
		case "previous":
			m.selectRow(m.selected - 1)
		case "last":
			m.selectRow(len(m.rows) - 1)
		case "focus":
			m.toggleFocus()
		case "cycle-view":
			m.cycleView()
		case "order":
			m.toggleOrder()
		case "mark":
			m.toggleMarks()
		case "watch":
			return m, m.toggleWatch()
		case "parent":
			m.jumpToParent()
		case "show-parent":
			m.showParent()
		case "reveal-tree":
			m.revealTree()
		case "next-match":
			m.nextMatch(1)
		case "previous-match":
			m.nextMatch(-1)
		case "reload":
			if !m.watchPaused {
				m.invalidateWatch()
				m.feedback = ""
				m.err = nil
				if m.loadPending {
					m.pendingReload = true
					return m, m.scheduleWatch()
				}
				m.loading = !m.hasLoaded
				return m, tea.Batch(m.startLoad(), m.scheduleWatch(), m.spinner.Tick)
			}
		}
	case statusSavedMsg:
		if !m.statusPending || msg.id != m.statusID {
			return m, nil
		}
		m.statusPending = false
		m.statusID = ""
		if msg.err != nil {
			m.statusMessage = "Status update failed for " + printable(msg.id) + ": " + printable(msg.err.Error()) + " · inspect the issue before retrying."
			return m, m.resumeWatch()
		}
		if msg.issue.ID != msg.id || msg.issue.Status != msg.status {
			m.statusMessage = "Status update for " + printable(msg.id) + " returned unexpected issue/status; inspect the issue before retrying."
			return m, m.resumeWatch()
		}
		for i := range m.issues {
			if m.issues[i].ID == msg.id {
				m.issues[i] = msg.issue
				m.reconcileIssues(m.issues)
				break
			}
		}
		m.statusReloadID, m.statusReloadValue = msg.id, msg.status
		m.statusMessage = "Status " + printable(msg.status) + " saved for " + printable(msg.id) + "; refreshing…"
		return m, m.resumeWatch()
	case createdMsg:
		if !m.creationPending {
			return m, nil
		}
		m.creationPending = false
		m.creationCreatedID = msg.id
		if msg.err != nil {
			m.creationWriteFailed = true
			m.creationError = msg.err.Error()
			return m, m.resumeWatch()
		}
		if msg.id == "" {
			m.creationWriteFailed = true
			m.creationError = "bd create returned no issue ID; inspect the project before attempting another create."
			return m, m.resumeWatch()
		}
		return m, m.reloadCreated()
	case labelsSavedMsg:
		if !m.labelsOpen || !m.labelsPending || msg.id != m.labelsID {
			return m, nil
		}
		m.labelsPending = false
		if msg.err != nil {
			m.labelsError = msg.err.Error()
			return m, m.resumeWatch()
		}
		m.labelsSavedID = msg.id
		m.labelsReloadID = msg.id
		m.labelsError = ""
		return m, m.resumeWatch()
	case deletePreviewMsg:
		if !m.deleteOpen || !m.deletePending || msg.generation != m.deleteGeneration {
			return m, nil
		}
		m.deletePending = false
		if msg.err != nil {
			m.deleteError = msg.err.Error()
			return m, nil
		}
		if msg.confirm {
			if !slices.Equal(m.deletePreview.relations, msg.preview.relations) || !slices.Equal(m.deletePreview.ids, msg.preview.ids) {
				m.deletePreview = msg.preview
				m.deleteInput, m.deleteStage = "", 0
				m.deleteError = "Relationships changed; review the new impact and confirm the exact ID again."
				return m, nil
			}
			m.deletePending = true
			m.pauseWatch()
			m.deleteWriting = true
			deleter := m.loader.(issueDeleter)
			id, approved, generation, ctx := m.deleteID, slices.Clone(msg.preview.ids), m.deleteGeneration, m.ctx
			return m, func() tea.Msg {
				return deletedMsg{generation: generation, err: deleter.Delete(ctx, id, approved)}
			}
		}
		m.deletePreview = msg.preview
		return m, nil
	case deletedMsg:
		if !m.deleteOpen || !m.deletePending || msg.generation != m.deleteGeneration {
			return m, nil
		}
		m.deletePending = false
		m.deleteWriting = false
		if msg.err != nil {
			m.deleteError = msg.err.Error() + " · inspect the issue before retrying; Esc closes."
			m.deleteInput, m.deleteStage = "", 0
			m.deletePreview = deletePreview{}
			return m, m.resumeWatch()
		}
		m.deleteSaved = true
		m.deleteInput = ""
		m.deleteError = ""
		m.closeMetadata()
		return m, m.resumeWatch()
	case editorExitMsg:
		if !m.editing {
			return m, nil
		}
		if msg.err != nil {
			m.finishEdit(fmt.Errorf("editor exited: %w", msg.err))
			return m, m.resumeWatch()
		}
		issue, path := m.editIssue, m.editPath
		updater := m.loader.(issueUpdater)
		ctx := m.ctx
		return m, func() tea.Msg {
			changed, err := persistIssueDocument(ctx, updater, issue, path)
			return editorPersistedMsg{changed: changed, err: err}
		}
	case editorPersistedMsg:
		if !m.editing {
			return m, nil
		}
		issueID := m.editIssue.ID
		m.finishEdit(msg.err)
		if msg.err == nil && msg.changed {
			m.feedback = "Issue " + printable(issueID) + " updated."
		}
		return m, m.resumeWatch()
	case tea.MouseMsg:
		if m.paletteOpen {
			return m, nil
		}
		if msg.Action == tea.MouseActionMotion {
			m.hoveredID = ""
		}
		if m.editing || m.searching || m.metadataOpen || m.creationOpen || m.labelsOpen || m.deleteOpen {
			return m, nil
		}
		if m.statusArmed {
			m.cancelStatusChord()
			return m, nil
		}
		if m.filterArmed {
			m.cancelFilterChord()
			return m, nil
		}
		if msg.Action == tea.MouseActionMotion {
			if !m.loading && (m.err == nil || m.hasLoaded) {
				x, y, width, height := m.issueViewport()
				if msg.X >= x && msg.X < x+width && msg.Y >= y && msg.Y < y+height {
					row := m.visibleIssueStart() + msg.Y - y
					if row < len(m.rows) {
						m.hoveredID = m.rows[row].Issue.ID
						m.selectRow(row)
					}
				}
			}
		}
	case tea.WindowSizeMsg:
		m.hoveredID = ""
		m.width, m.height = max(1, msg.Width), max(1, msg.Height)
		m.ensureSelectedVisible()
		m.clampDetailsScroll()
		m.clampMetadataScroll()
	case statusTickMsg:
		if m.statusArmed && msg.generation == m.statusGeneration {
			m.cancelStatusChord()
		}
		return m, nil
	case filterTickMsg:
		if m.filterArmed && msg.generation == m.filterGeneration {
			m.cancelFilterChord()
		}
		return m, nil
	case watchTickMsg:
		if msg.generation != m.watchGeneration || msg.id != m.watchTickID || !m.watchTickPending || !m.watchEnabled || m.watchPaused || m.ctx.Err() != nil {
			return m, nil
		}
		m.watchTickPending = false
		tick := m.scheduleWatch()
		if m.loadPending {
			return m, tick
		}
		return m, tea.Batch(m.startLoad(), tick)
	case loadedMsg:
		// Only the active request can release its pending slot. A canceled
		// generation may finish after a newer request has already begun.
		if !m.loadPending || msg.generation != m.loadGeneration {
			return m, nil
		}
		m.loadPending = false
		if m.loadCancel != nil {
			m.loadCancel()
			m.loadCancel = nil
		}
		if m.pendingReload && !m.watchPaused && m.ctx.Err() == nil {
			m.pendingReload = false
			return m, tea.Batch(m.startLoad(), m.scheduleWatch(), m.spinner.Tick)
		}
		if msg.generation != m.watchGeneration || m.watchPaused || m.ctx.Err() != nil {
			return m, nil
		}
		m.loading, m.err = false, msg.err
		if msg.err != nil && !m.statusPending && m.statusReloadID == "" {
			m.statusMessage = ""
		}
		if msg.err == nil {
			m.hasLoaded = true
			m.reconcileIssues(msg.issues)
			if m.statusReloadID != "" {
				id, status := m.statusReloadID, m.statusReloadValue
				m.statusReloadID, m.statusReloadValue = "", ""
				found := false
				for i := range m.issues {
					if m.issues[i].ID == id {
						found = true
						if m.issues[i].Status == status {
							m.statusMessage = "Status " + printable(status) + " saved for " + printable(id) + "."
						} else {
							m.statusMessage = "Status changed for " + printable(id) + " during refresh; inspect the issue before retrying."
						}
						break
					}
				}
				if !found {
					m.statusMessage = "Updated issue " + printable(id) + " is missing from the refreshed list; inspect the issue before retrying."
				}
			}
			if m.labelsReloadID != "" {
				id := m.labelsReloadID
				found := false
				visible := false
				for i := range m.issues {
					if m.issues[i].ID != id {
						continue
					}
					found = true
					if m.focusActive() && !m.rowContains(id) {
						m.exitFocus(id)
					}
					m.revealIssue(id)
					for row := range m.rows {
						if m.rows[row].Issue.ID == id {
							m.selected = row
							m.ensureSelectedVisible()
							visible = true
							break
						}
					}
					break
				}
				if found {
					m.labelsOpen = false
					m.labelsSavedID = ""
					m.labelsReloadID = ""
					m.labelsError = ""
					m.feedback = "Labels updated for " + printable(id) + "."
					if !visible {
						m.feedback += " Issue is outside the current view."
					}
				} else {
					m.labelsError = "Updated issue " + printable(id) + " is not in the refreshed list. Enter retries reload; Esc closes."
					m.labelsReloadID = ""
				}
			}
			if m.creationReloadID != "" {
				id := m.creationReloadID
				for i := range m.issues {
					if m.issues[i].ID == id {
						m.revealIssue(id)
						if row := m.visibleIndex(id); row >= 0 {
							m.selected = row
							m.detailsScroll = 0
							m.ensureSelectedVisible()
						}
						m.closeMetadata()
						m.creationOpen = false
						m.creationReloadID = ""
						m.creationCreatedID = ""
						m.creationError = ""
						m.feedback = "Issue " + printable(id) + " created."
						if !m.rowContains(id) {
							m.feedback += " Issue is outside the current view."
						}
						break
					}
				}
				if m.creationReloadID != "" {
					m.creationError = "Created issue " + printable(id) + " is not in the refreshed list. Press Enter to reload, or Esc to inspect the project; do not create it again."
					m.creationReloadID = ""
				}
			}
			if m.deleteOpen && m.deleteSaved {
				// reconcileIssues already restored the full scope if the
				// entire focus disappeared from the refreshed source.
				for _, id := range []string{m.deleteNextID, m.deletePreviousID} {
					if row := m.visibleIndex(id); row >= 0 {
						m.selected = row
						m.detailsScroll = 0
						m.ensureSelectedVisible()
						goto deletedReconciled
					}
				}
				m.selected, m.detailsScroll = 0, 0
				m.ensureSelectedVisible()
			deletedReconciled:
				id := m.deleteID
				m.closeDelete()
				m.feedback = "Issue " + printable(id) + " deleted; related issues retained."
			}
			if m.searching {
				m.previewSearch()
			}
			if m.metadataOpen {
				return m, m.refreshMetadata()
			}
		} else if m.creationReloadID != "" {
			m.creationError = "Issue " + printable(m.creationReloadID) + " was created, but reload failed: " + msg.err.Error() + ". Press Enter to reload; do not create it again."
			m.creationReloadID = ""
		}
		if msg.err != nil && m.deleteOpen && m.deleteSaved {
			m.deleteError = "Issue " + printable(m.deleteID) + " was deleted, but reload failed: " + printable(msg.err.Error()) + ". Enter retries reload only; Esc closes to inspect."
		}
		if msg.err != nil && m.labelsReloadID != "" {
			m.labelsError = "Labels were saved for " + printable(m.labelsReloadID) + ", but reload failed: " + msg.err.Error() + ". Enter retries reload; Esc closes."
			m.labelsReloadID = ""
		}
		if msg.err != nil && m.statusReloadID != "" {
			m.statusMessage = "Saved " + printable(m.statusReloadID) + "; reload failed: " + printable(msg.err.Error()) + " · r retries; don't repeat update."
			m.statusReloadID, m.statusReloadValue = "", ""
		}
	case metadataMsg:
		if m.metadataOpen && msg.generation == m.metadataGeneration && msg.id == m.metadataID && msg.id == m.selectedID() {
			m.metadataPending = false
			m.metadataCancel = nil
			if msg.err != nil {
				m.metadataError = msg.err.Error()
			} else {
				m.metadataShown = &msg.issue
				m.metadataError = ""
			}
			m.clampMetadataScroll()
		}
		return m, nil
	case spinner.TickMsg:
		if m.loading {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
	}
	return m, nil
}

// openEditor keeps the snapshot and file until the process has exited and the
// final on-disk document has been processed. ExecProcess hands the TTY to the
// child and reacquires it before delivering editorExitMsg.
func (m model) openEditor() (tea.Model, tea.Cmd) {
	if m.loading || m.selectedIssue() == nil {
		m.feedback = "Select a loaded issue before pressing e to edit."
		return m, nil
	}
	if _, ok := m.loader.(issueUpdater); !ok {
		m.editError = "Editing unavailable: this project loader does not support bd update."
		return m, nil
	}
	spec, source := os.Getenv("EDITOR"), "$EDITOR"
	if strings.TrimSpace(spec) == "" {
		spec, source = os.Getenv("VISUAL"), "$VISUAL"
	}
	if strings.TrimSpace(spec) == "" {
		spec, source = "vi", "vi"
	}
	args, err := parseEditorArgs(spec)
	if err != nil {
		m.editError = fmt.Sprintf("Invalid %s: %v. Set it to an executable and arguments.", source, err)
		return m, nil
	}
	executable, err := exec.LookPath(args[0])
	if err != nil {
		m.editError = fmt.Sprintf("Editor %q from %s not found: %v. Set $EDITOR to an installed executable.", args[0], source, err)
		return m, nil
	}
	issue := *m.selectedIssue()
	path, err := prepareIssueDocument(issue)
	if err != nil {
		m.editError = fmt.Sprintf("Cannot prepare issue %q for editing: %v", issue.ID, err)
		return m, nil
	}
	m.editIssue, m.editPath = issue, path
	m.editing, m.editError = true, ""
	m.feedback = ""
	m.pendingG = false
	m.pauseWatch()
	command := exec.Command(executable, append(args[1:], path)...)
	return m, tea.ExecProcess(command, func(err error) tea.Msg {
		return editorExitMsg{err: err}
	})
}

func (m *model) finishEdit(err error) {
	m.editing = false
	if err != nil {
		m.editError = fmt.Sprintf("Edit failed; document retained at %s: %v", m.editPath, err)
	} else {
		m.editError = ""
	}
	m.editIssue = beads.Issue{}
	m.editPath = ""
}

// reconcileIssues rebuilds the current scope from a fresh successful issue
// set, preserving selection and viewport by issue ID rather than row index.
func (m *model) reconcileIssues(issues []beads.Issue) {
	hadFocus := m.focusActive()
	m.hoveredID = ""
	selectedID, detailsScroll := m.selectedID(), m.detailsScroll
	topID := ""
	if start := m.visibleIssueStart(); start < len(m.rows) {
		topID = m.rows[start].Issue.ID
	}
	m.issues = issues
	m.restoreSearchBranches()
	m.rebuildRows()
	m.reconcileSavedViews()
	if hadFocus && !m.focusActive() && m.focusedView && m.listView != nil {
		message, _, _ := strings.Cut(m.feedback, "; showing ")
		m.focusedView, m.retainedFocus = false, nil
		m.restoreView(m.listView)
		scope := m.filter.name()
		if m.treeRootID != "" {
			scope = "tree " + printable(m.treeRootID)
		}
		message += "; showing " + scope + "."
		m.feedback = message
		if m.searching {
			m.searchOriginID, m.searchOriginTopID = m.selectedID(), ""
			m.searchOriginScroll, m.searchOriginDetails = m.scroll, m.detailsScroll
			m.searchScopeFeedback = message
		}
		return
	}
	if selectedID != "" && !m.searching {
		m.revealIssue(selectedID)
	}
	index := m.visibleIndex(selectedID)
	m.selected, m.detailsScroll = 0, 0
	if index >= 0 {
		m.selected = index
		if m.rows[index].Issue.ID == selectedID {
			m.detailsScroll = detailsScroll
		}
	}
	if top := m.visibleIndex(topID); top >= 0 {
		m.scroll = top
	}
	m.ensureSelectedVisible()
	m.clampDetailsScroll()
}

// rebuildRows derives reveal membership from the complete normalized tree.
// Otherwise it filters the focused subtree or snapshot, then applies collapse.
// Missing focus membership restores the active filter without changing it.
func (m *model) rebuildRows() {
	m.hoveredID = ""
	m.fullRows = buildTree(m.issues)
	m.reconcileMarks()
	// Restore previews before pruning their original scope or its members.
	m.restoreSearchBranches()
	surviving := make(map[string]bool, len(m.fullRows))
	for _, row := range m.fullRows {
		surviving[row.Issue.ID] = true
	}
	if m.collapsed != nil {
		for scope, ids := range m.collapsed {
			if scope != "" && !surviving[scope] {
				delete(m.collapsed, scope)
				continue
			}
			for id := range ids {
				if !surviving[id] {
					delete(ids, id)
				}
			}
		}
	}
	for _, ids := range m.snapshotCollapsed {
		for id := range ids {
			if !surviving[id] {
				delete(ids, id)
			}
		}
	}
	if m.treeRootID != "" {
		root, members := normalizedTree(m.fullRows, m.treeRootID)
		if root != "" {
			m.treeRootID = root
			m.scopeRows = revealedTreeScope(m.fullRows, members)
			m.projectRows()
			return
		}
		m.feedback = "Tree root " + printable(m.treeRootID) + " is no longer in the issue list; showing " + m.filter.name() + "."
		if m.searching {
			m.searchScopeFeedback = m.feedback
		}
		m.treeRootID = ""
	}
	source := m.focusedSource()
	m.scopeRows = source
	switch m.filter {
	case filterAll:
	case filterOpenTrees:
		// Eligibility comes from the complete tree, before focus narrows the
		// source: focusing an open descendant cannot rescue a non-open root.
		m.scopeRows = openTreeScope(m.fullRows, source)
	default:
		eligible := matchingTreeMembership(m.fullRows, m.filter.matches)
		m.scopeRows = filterTree(source, func(issue beads.Issue) bool { return eligible[issue.ID] })
	}
	m.projectRows()
}

// Scope remains hierarchical for membership, marks and ancestor navigation.
// Only the visible projection and search traversal change ordering.
func (m *model) projectRows() {
	m.dependencyContexts = nil
	if !m.dependencyView {
		collapsed := m.collapseScope()
		if m.treeRootID != "" {
			collapsed = m.collapsed[""]
		}
		m.rows = projectTree(m.scopeRows, collapsed)
		return
	}
	issues := make([]beads.Issue, 0, len(m.scopeRows))
	visible := make(map[string]bool, len(m.scopeRows))
	known := make(map[string]bool, len(m.issues))
	for _, issue := range m.issues {
		known[issue.ID] = true
	}
	for _, row := range m.scopeRows {
		issues = append(issues, row.Issue)
		visible[row.Issue.ID] = true
	}
	epics := buildDependencyContext(m.issues)
	m.rows = make([]treeRow, 0, len(issues))
	m.dependencyContexts = make(map[string]string, len(issues))
	for _, row := range dependencyOrder(issues) {
		prerequisites := make([]string, 0, len(row.Prerequisites))
		for _, id := range row.Prerequisites {
			label := id
			if !known[id] {
				label += " (missing)"
			} else if !visible[id] {
				label += " (outside scope)"
			}
			prerequisites = append(prerequisites, label)
		}
		m.dependencyContexts[row.Issue.ID] = formatDependencyContext(epics[row.Issue.ID], prerequisites, row.InCycle, row.BlockedByCycle)
		m.rows = append(m.rows, treeRow{Issue: row.Issue, IsLast: true})
	}
}

func (m *model) toggleOrder() {
	id := m.selectedID()
	m.restoreSearchBranches()
	m.hoveredID, m.feedback = "", ""
	m.dependencyView = !m.dependencyView
	m.projectRows()
	m.selected, m.detailsScroll = 0, 0
	// Do not reveal the old selection when returning to hierarchy: that would
	// erase the user's saved collapse state. Select its visible ancestor.
	if row := m.visibleIndex(id); row >= 0 {
		m.selected = row
	}
	m.ensureSelectedVisible()
	m.clampDetailsScroll()
}

func (m model) searchRows() []treeRow {
	if m.dependencyView {
		return m.rows
	}
	return m.scopeRows
}

func (m model) visibleIndex(id string) int {
	if m.dependencyView {
		for i, row := range m.rows {
			if row.Issue.ID == id {
				return i
			}
		}
		return -1
	}
	return visibleTreeIndex(m.scopeRows, m.rows, id)
}

// setFilter changes the visible projection without discarding source issues,
// selection identity, focused subtree, search query, or collapsed branches.
func (m *model) setFilter(filter issueFilter) {
	if m.filter == filter && m.treeRootID == "" {
		return
	}
	m.treeRootID = ""
	m.filter = filter
	m.feedback = ""
	m.reconcileIssues(m.issues)
	if m.searching {
		m.previewSearch()
	}
}

// canCollapse reports actual children in the complete active scope; stale
// collapsed IDs on leaves do not make leaves collapsible.
func (m *model) canCollapse(id string) bool {
	if m.dependencyView {
		return false
	}
	for i := range m.scopeRows {
		if m.scopeRows[i].Issue.ID == id {
			return i+1 < len(m.scopeRows) && m.scopeRows[i+1].Depth > m.scopeRows[i].Depth
		}
	}
	return false
}

func (m *model) isCollapsed(id string) bool {
	return m.canCollapse(id) && m.collapseScope()[id]
}

// toggleCollapse projects the selected branch without removing source issues.
// The selected branch stays visible; descendants are recovered on expansion.
func (m *model) toggleCollapse() {
	id := m.selectedID()
	if !m.canCollapse(id) {
		return
	}
	collapsed := m.writableCollapseScope()
	if collapsed[id] {
		delete(collapsed, id)
	} else {
		collapsed[id] = true
	}
	m.hoveredID = ""
	m.projectRows()
	m.ensureSelectedVisible()
}

// revealIssue expands only the ancestor path inside the active scope.
// Preview expansions are tracked so Esc and query edits can restore them.
func (m *model) revealIssue(id string) {
	if m.dependencyView {
		return
	}
	if m.visibleIndex(id) < 0 {
		return
	}
	for i := range m.scopeRows {
		if m.scopeRows[i].Issue.ID != id {
			continue
		}
		changed := false
		for depth, j := m.scopeRows[i].Depth-1, i-1; j >= 0 && depth >= 0; j-- {
			if m.scopeRows[j].Depth == depth {
				ancestor := m.scopeRows[j].Issue.ID
				if m.collapseScope()[ancestor] {
					delete(m.collapseScope(), ancestor)
					changed = true
					if m.searching {
						if m.searchOpened == nil {
							m.searchOpened = make(map[string]bool)
							m.searchOpenedScope = m.collapseScope()
						}
						m.searchOpened[ancestor] = true
					}
				}
				depth--
			}
		}
		if changed {
			m.projectRows()
		}
		return
	}
}

func (m *model) restoreSearchBranches() bool {
	if len(m.searchOpened) == 0 {
		return false
	}
	for id := range m.searchOpened {
		m.searchOpenedScope[id] = true
	}
	m.searchOpened = nil
	m.searchOpenedScope = nil
	return true
}

// focusedRows takes the contiguous preorder subtree and rebases its guides
// so the focused issue appears as a root rather than an indented child.
func focusedRows(full []treeRow, root int) []treeRow {
	depth := full[root].Depth
	end := root + 1
	for end < len(full) && full[end].Depth > depth {
		end++
	}
	rows := make([]treeRow, end-root)
	for i, row := range full[root:end] {
		row.Depth -= depth
		if i == 0 {
			row.AncestorHasNext = nil
			row.IsLast = true
		} else {
			row.AncestorHasNext = append([]bool(nil), row.AncestorHasNext[depth:]...)
			row.AncestorHasNext[0] = false
		}
		rows[i] = row
	}
	return rows
}

func (m *model) toggleFocus() {
	if m.loading || (m.err != nil && !m.hasLoaded) {
		return
	}
	if m.focusActive() {
		m.exitFocus(m.selectedID())
		return
	}
	if len(m.markedIDs) == 0 && m.selectedIssue() == nil {
		m.feedback = "No issue selected to focus."
		return
	}
	// A full-project read remains valid after changing the visible scope.
	previousID := m.selectedID()
	m.restoreSearchBranches()
	if !m.focusedView {
		m.listView = m.captureView()
		m.focusedView = true
		// Keep dormant per-focus collapse choices when w deliberately takes a
		// new snapshot; the List workspace's full-tree choices remain isolated.
		if m.retainedFocus != nil {
			if m.collapsed == nil {
				m.collapsed = make(map[string]map[string]bool)
			}
			for scope, ids := range cloneCollapse(m.retainedFocus.collapsed) {
				if scope != "" {
					m.collapsed[scope] = ids
				}
			}
			m.snapshotCollapsed = cloneCollapse(m.retainedFocus.snapshotCollapsed)
		}
	}
	m.treeRootID = ""
	if len(m.markedIDs) > 0 {
		m.snapshotFocus()
	} else {
		m.focusRootID = m.selectedID()
	}
	m.focusReturnScroll = m.scroll
	if top := m.visibleIssueStart(); top < len(m.rows) {
		m.focusReturnTopID = m.rows[top].Issue.ID
	}
	m.rebuildRows()
	m.selected, m.scroll = 0, 0
	if m.selectedID() != previousID {
		m.detailsScroll = 0
	}
	m.clampDetailsScroll()
	m.feedback = ""
}

// exitFocus keeps the current issue (or the requested parent) selected and
// preserves its screen position when the original viewport cannot be reused.
func (m *model) exitFocus(selectedID string) {
	if m.focusedView && m.listView != nil {
		previousID, details := m.selectedID(), m.detailsScroll
		m.retainedFocus = m.captureView()
		m.focusedView = false
		m.restoreViewSelecting(m.listView, selectedID)
		if m.selectedID() == selectedID && previousID == selectedID {
			m.detailsScroll = details
		}
		m.clampDetailsScroll()
		return
	}
	offset := m.selected - m.visibleIssueStart()
	previousID, rootID := m.selectedID(), m.focusRootID
	markedFocus := m.focusIDs != nil
	m.restoreSearchBranches()
	m.clearFocus()
	m.rebuildRows()
	m.revealIssue(selectedID)
	index := m.visibleIndex(selectedID)
	if index < 0 {
		index = 0
	}
	if previousID != selectedID || len(m.rows) == 0 || m.rows[index].Issue.ID != selectedID {
		m.detailsScroll = 0
	}
	m.selected = index
	if markedFocus || selectedID == rootID {
		m.scroll = m.focusReturnScroll
		if top := m.visibleIndex(m.focusReturnTopID); top >= 0 {
			m.scroll = top
		}
	} else {
		m.scroll = max(0, index-offset)
	}
	m.focusReturnScroll = 0
	m.focusReturnTopID = ""
	m.feedback = ""
	m.ensureSelectedVisible()
	m.clampDetailsScroll()
}

// searchSpan checks literal ID/title matches and returns highlight byte offsets.
// EqualFold provides Unicode-aware case folding without regex interpretation.
func searchSpan(text, query string, sensitive bool) (int, int, bool) {
	if query == "" {
		return 0, 0, false
	}
	if sensitive {
		at := strings.Index(text, query)
		return at, at + len(query), at >= 0
	}
	count := utf8.RuneCountInString(query)
	for start := range text {
		end := start
		complete := true
		for range count {
			if end >= len(text) {
				complete = false
				break
			}
			_, size := utf8.DecodeRuneInString(text[end:])
			end += size
		}
		if complete && strings.EqualFold(text[start:end], query) {
			return start, end, true
		}
	}
	return 0, 0, false
}

func (m model) activeSearch() string {
	if m.searching {
		return m.searchInput
	}
	return m.searchQuery
}

func (m model) matchesSearch(row int, query string, sensitive bool) bool {
	issue := &m.searchRows()[row].Issue
	if _, _, ok := searchSpan(issue.ID, query, sensitive); ok {
		return true
	}
	_, _, ok := searchSpan(issue.Title, query, sensitive)
	return ok
}

func (m model) searchMatchCount(query string) int {
	if query == "" {
		return 0
	}
	sensitive := strings.IndexFunc(query, unicode.IsUpper) >= 0
	count := 0
	for i := range m.searchRows() {
		if m.matchesSearch(i, query, sensitive) {
			count++
		}
	}
	return count
}

func (m model) searchMatches(query string) []int {
	if query == "" {
		return nil
	}
	sensitive := strings.IndexFunc(query, unicode.IsUpper) >= 0
	var matches []int
	for i := range m.searchRows() {
		if m.matchesSearch(i, query, sensitive) {
			matches = append(matches, i)
		}
	}
	return matches
}

func (m *model) selectScopedIssue(id string) bool {
	if m.visibleIndex(id) < 0 {
		return false
	}
	m.revealIssue(id)
	if row := m.visibleIndex(id); row >= 0 {
		m.selectRow(row)
		return true
	}
	return false
}

func (m *model) restoreSearchOrigin() {
	if m.restoreSearchBranches() {
		m.projectRows()
	}
	if !m.selectScopedIssue(m.searchOriginID) {
		m.selectRow(0)
	}
}

func (m *model) previewSearch() {
	// Search selection and no-match feedback must not erase a refresh-driven
	// scope exit before the user has finished searching.
	defer func() {
		if m.searchScopeFeedback != "" {
			m.feedback = m.searchScopeFeedback
		}
	}()
	if m.searchInput == "" {
		m.restoreSearchOrigin()
		return
	}
	if m.restoreSearchBranches() {
		m.projectRows()
	}
	sensitive := strings.IndexFunc(m.searchInput, unicode.IsUpper) >= 0
	origin := 0
	for i := range m.searchRows() {
		if m.searchRows()[i].Issue.ID == m.searchOriginID {
			origin = i
			break
		}
	}
	first, next := -1, -1
	for i := range m.searchRows() {
		if m.matchesSearch(i, m.searchInput, sensitive) {
			if first < 0 {
				first = i
			}
			if i >= origin && next < 0 {
				next = i
			}
		}
	}
	if first < 0 {
		m.restoreSearchOrigin()
		m.feedback = "No matches for /" + printable(m.searchInput)
		return
	}
	if next < 0 {
		next = first
	}
	m.selectScopedIssue(m.searchRows()[next].Issue.ID)
}

func (m *model) updateSearch(msg tea.KeyMsg) {
	defer func() {
		if m.searchScopeFeedback != "" {
			m.feedback = m.searchScopeFeedback
			if !m.searching {
				m.searchScopeFeedback = ""
			}
		}
	}()
	switch msg.String() {
	case "esc":
		m.restoreSearchOrigin()
		m.searching, m.searchInput = false, ""
		if top := m.visibleIndex(m.searchOriginTopID); top >= 0 {
			m.scroll = top
		} else {
			m.scroll = m.searchOriginScroll
		}
		if m.selectedID() == m.searchOriginID {
			m.detailsScroll = m.searchOriginDetails
		}
		m.clampDetailsScroll()
		m.ensureSelectedVisible()
	case "enter":
		m.searchQuery = m.searchInput
		if m.searchQuery == "" {
			m.restoreSearchOrigin()
		}
		m.searching, m.searchInput = false, ""
		m.searchOpened = nil
		if m.searchQuery != "" && m.searchMatchCount(m.searchQuery) == 0 {
			m.feedback = "No matches for /" + printable(m.searchQuery)
		} else {
			m.feedback = ""
		}
	case "backspace", "ctrl+h":
		if m.searchInput != "" {
			_, size := utf8.DecodeLastRuneInString(m.searchInput)
			m.searchInput = m.searchInput[:len(m.searchInput)-size]
			m.previewSearch()
		}
	case " ":
		m.searchInput += " "
		m.previewSearch()
	default:
		if msg.Type == tea.KeyRunes && len(msg.Runes) != 0 {
			m.searchInput += string(msg.Runes)
			m.previewSearch()
		}
	}
}

func (m *model) nextMatch(direction int) {
	if m.searchQuery == "" {
		m.feedback = "No confirmed search query. Press / to search."
		return
	}
	sensitive := strings.IndexFunc(m.searchQuery, unicode.IsUpper) >= 0
	selected := -1
	for i := range m.searchRows() {
		if m.searchRows()[i].Issue.ID == m.selectedID() {
			selected = i
			break
		}
	}
	first, last, next := -1, -1, -1
	for i := range m.searchRows() {
		if !m.matchesSearch(i, m.searchQuery, sensitive) {
			continue
		}
		if first < 0 {
			first = i
		}
		last = i
		if direction > 0 && i > selected && next < 0 {
			next = i
		}
		if direction < 0 && i < selected {
			next = i
		}
	}
	if first < 0 {
		m.feedback = "No matches for /" + printable(m.searchQuery)
		return
	}
	if next >= 0 {
		m.selectScopedIssue(m.searchRows()[next].Issue.ID)
		return
	}
	if direction > 0 {
		m.selectScopedIssue(m.searchRows()[first].Issue.ID)
		m.feedback = "Search wrapped to top."
	} else {
		m.selectScopedIssue(m.searchRows()[last].Issue.ID)
		m.feedback = "Search wrapped to bottom."
	}
}

// Details navigation leaves issue selection and the Issues viewport untouched.
// Hidden Details retain their position until a wider layout can clamp it.
func (m *model) scrollDetails(direction int) {
	_, details := m.panelLayout()
	if details.width == 0 || details.rows == 0 || m.loading || m.selectedIssue() == nil {
		return
	}
	limit := max(0, len(m.detailContent(details.contentWidth()))-details.rows)
	m.detailsScroll = min(max(0, m.detailsScroll), limit)
	m.detailsScroll = min(max(0, m.detailsScroll+direction*max(1, details.rows/2)), limit)
}

func (m *model) clampDetailsScroll() {
	_, details := m.panelLayout()
	if details.width > 0 && details.rows > 0 {
		m.detailsScroll = min(max(0, m.detailsScroll), max(0, len(m.detailContent(details.contentWidth()))-details.rows))
	}
}

// selectRow changes the Details issue only when the selected issue changes.
func (m *model) selectRow(index int) {
	if len(m.rows) == 0 || m.loading {
		return
	}
	index = max(0, min(index, len(m.rows)-1))
	if m.selected != index {
		m.selected = index
		m.detailsScroll = 0
	}
	m.feedback = ""
	m.ensureSelectedVisible()
}

func (m *model) ensureSelectedVisible() {
	height := m.issueViewportHeight()
	m.scroll = m.visibleIssueStart()
	if height <= 0 || m.selected < 0 || m.selected >= len(m.rows) {
		return
	}
	if m.selected < m.scroll {
		m.scroll = m.selected
	} else if m.selected >= m.scroll+height {
		m.scroll = m.selected - height + 1
	}
}

// showParent navigates by the raw parent without changing filter or scope.
func (m *model) showParent() {
	issue := m.selectedIssue()
	if issue == nil {
		m.feedback = "No issue selected to show parent."
		return
	}
	parent := issue.Parent
	if parent == "" {
		m.feedback = "This issue has no parent."
		return
	}
	for _, candidate := range m.issues {
		if candidate.ID != parent {
			continue
		}
		if !m.focusContains(parent) {
			m.feedback = "Parent " + printable(parent) + " is outside the focused subtree."
			if m.focusIDs != nil {
				m.feedback = "Parent " + printable(parent) + " is outside the focused selection."
			}
			return
		}
		if !m.rowContains(parent) {
			m.feedback = "Parent " + printable(parent) + " is filtered out by " + m.filter.name() + "."
			return
		}
		m.selectScopedIssue(parent)
		return
	}
	m.feedback = "Parent " + printable(parent) + " is not in the issue list."
}

func (m *model) revealTree() {
	issue := m.selectedIssue()
	if issue == nil {
		m.feedback = "No issue selected to reveal tree."
		return
	}
	root, members := normalizedTree(m.fullRows, issue.ID)
	if root == "" {
		m.feedback = "Selected issue is not in the issue list."
		return
	}
	m.restoreSearchBranches()
	m.clearFocus()
	m.focusReturnScroll, m.focusReturnTopID = 0, ""
	m.treeRootID = root
	for _, row := range members {
		if !m.dependencyView {
			delete(m.collapsed[""], row.Issue.ID)
		}
	}
	m.rebuildRows()
	m.selected, m.scroll, m.detailsScroll = 0, 0, 0
	m.selectScopedIssue(root)
}

func (m *model) jumpToParent() {
	issue := m.selectedIssue()
	if issue == nil {
		return
	}
	if issue.Parent == "" {
		m.feedback = "This issue has no parent."
		return
	}
	parent := issue.Parent
	for i := range m.issues {
		if m.issues[i].ID != parent {
			continue
		}
		hidden := m.filter != filterAll && !m.filterAdmits(m.issues[i])
		if hidden {
			m.setFilter(filterAll)
		}
		if m.focusActive() && !m.rowContains(parent) {
			m.exitFocus(parent)
			// List owns its own filter/reveal, which may exclude a parent that
			// the outgoing focused workspace admitted.
			if !m.rowContains(parent) {
				m.setFilter(filterAll)
				m.selectScopedIssue(parent)
				hidden = true
			}
		} else {
			m.selectScopedIssue(parent)
		}
		if hidden {
			m.feedback = "Showing all issues to reveal parent " + printable(parent) + "."
		}
		return
	}
	m.feedback = "Parent " + printable(parent) + " is not in the issue list."
}

func (m model) View() string {
	if m.quitting {
		return ""
	}
	if m.paletteOpen {
		return m.renderPalette()
	}
	if m.creationOpen {
		return m.renderCreation()
	}
	view := m.renderPanels()
	if m.deleteOpen {
		return m.renderDelete(view)
	}
	if m.labelsOpen {
		return m.renderLabels(view)
	}
	if m.metadataOpen {
		return m.renderMetadata(view)
	}
	return view
}
