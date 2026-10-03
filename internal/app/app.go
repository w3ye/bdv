// Package app owns the interactive program and its asynchronous loading state.
package app

import (
	"context"
	"errors"
	"fmt"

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
	issues []beads.Issue
	err    error
}

type model struct {
	initialized     *bool
	ctx             context.Context
	loader          Loader
	spinner         spinner.Model
	issues          []beads.Issue
	rows            []treeRow
	selected        int
	scroll          int
	detailsScroll   int
	reloadSelection string
	feedback        string
	pendingG        bool
	err             error
	loading         bool
	quitting        bool
	width           int
	height          int
}

func newModel(ctx context.Context, loader Loader) model {
	s := spinner.New(spinner.WithSpinner(spinner.Dot))
	return model{ctx: ctx, loader: loader, spinner: s, loading: true, width: 80, height: 24}
}

func (m model) Init() tea.Cmd {
	if m.initialized != nil {
		*m.initialized = true
	}
	return tea.Batch(m.load(), m.spinner.Tick)
}

func (m model) load() tea.Cmd {
	// Constructing the command never invokes the CLI. Bubble Tea executes it
	// outside Init/Update, leaving keyboard and resize events responsive.
	return func() tea.Msg {
		issues, err := m.loader.Load(m.ctx)
		return loadedMsg{issues: issues, err: err}
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.quitting {
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.KeyMsg:
		key := msg.String()
		if key == "q" || key == "ctrl+c" {
			m.quitting = true
			return m, tea.Quit
		}
		if key == "g" && m.pendingG {
			m.pendingG = false
			m.selectRow(0)
			return m, nil
		}
		m.pendingG = key == "g"
		switch key {
		case "j":
			m.selectRow(m.selected + 1)
		case "k":
			m.selectRow(m.selected - 1)
		case "G":
			m.selectRow(len(m.rows) - 1)
		case "@":
			m.jumpToParent()
		case "r":
			if !m.loading {
				m.reloadSelection = m.selectedID()
				m.loading, m.err, m.issues, m.rows = true, nil, nil, nil
				m.selected, m.scroll, m.detailsScroll = 0, 0, 0
				m.feedback = ""
				return m, tea.Batch(m.load(), m.spinner.Tick)
			}
		}
	case tea.MouseMsg:
		if msg.Action == tea.MouseActionMotion && !m.loading && m.err == nil {
			x, y, width, height := m.issueViewport()
			if msg.X >= x && msg.X < x+width && msg.Y >= y && msg.Y < y+height {
				row := m.visibleIssueStart() + msg.Y - y
				if row < len(m.rows) {
					m.selectRow(row)
				}
			}
		}
	case tea.WindowSizeMsg:
		m.width, m.height = max(1, msg.Width), max(1, msg.Height)
		m.ensureSelectedVisible()
	case loadedMsg:
		m.loading, m.issues, m.err = false, msg.issues, msg.err
		m.rows = buildTree(msg.issues)
		m.selected, m.scroll, m.detailsScroll = 0, 0, 0
		for i := range m.rows {
			if m.reloadSelection != "" && m.rows[i].Issue.ID == m.reloadSelection {
				m.selected = i
				break
			}
		}
		m.reloadSelection = ""
		m.ensureSelectedVisible()
	case spinner.TickMsg:
		if m.loading {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
	}
	return m, nil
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

func (m *model) jumpToParent() {
	issue := m.selectedIssue()
	if issue == nil {
		return
	}
	if issue.Parent == "" {
		m.feedback = "This issue has no parent."
		return
	}
	for i := range m.rows {
		if m.rows[i].Issue.ID == issue.Parent {
			m.selectRow(i)
			return
		}
	}
	m.feedback = "Parent " + printable(issue.Parent) + " is not in the issue list."
}

func (m model) View() string {
	if m.quitting {
		return ""
	}
	return m.renderPanels()
}
