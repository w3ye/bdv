// Package app owns the interactive program and its asynchronous loading state.
package app

import (
	"context"
	"errors"
	"fmt"

	"bdv/internal/beads"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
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
	options = append([]tea.ProgramOption{tea.WithAltScreen(), tea.WithContext(ctx)}, options...)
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
	initialized *bool
	ctx         context.Context
	loader      Loader
	spinner     spinner.Model
	issues      []beads.Issue
	err         error
	loading     bool
	quitting    bool
	width       int
	height      int
}

func newModel(ctx context.Context, loader Loader) model {
	s := spinner.New(spinner.WithSpinner(spinner.Dot))
	return model{ctx: ctx, loader: loader, spinner: s, loading: true, width: 80}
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
		switch msg.String() {
		case "q", "ctrl+c":
			m.quitting = true
			return m, tea.Quit
		case "r":
			if !m.loading {
				m.loading, m.err, m.issues = true, nil, nil
				return m, tea.Batch(m.load(), m.spinner.Tick)
			}
		}
	case tea.WindowSizeMsg:
		m.width, m.height = max(1, msg.Width), max(1, msg.Height)
	case loadedMsg:
		m.loading, m.issues, m.err = false, msg.issues, msg.err
	case spinner.TickMsg:
		if m.loading {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
	}
	return m, nil
}

func (m model) View() string {
	if m.quitting {
		return ""
	}
	var body string
	switch {
	case m.loading:
		body = m.spinner.View() + " Loading issues…"
	case m.err != nil:
		body = fmt.Sprintf("Could not load issues: %s\n\nInstall bd and ensure it is on PATH.\nOpen a beads project, pass its directory to bdv, or run bd init there.", m.err)
	case len(m.issues) == 0:
		body = "No issues in this project.\nCreate one with bd create, then press r to reload."
	default:
		noun := "issues"
		if len(m.issues) == 1 {
			noun = "issue"
		}
		body = fmt.Sprintf("Loaded %d %s.", len(m.issues), noun)
	}
	help := "q / Ctrl+C quit"
	if !m.loading {
		help = "r retry / reload · " + help
	}
	style := lipgloss.NewStyle().Width(m.width).MaxWidth(m.width)
	if m.height > 0 {
		style = style.MaxHeight(m.height)
	}
	return style.Render("bdv\n\n" + body + "\n\n" + help)
}
