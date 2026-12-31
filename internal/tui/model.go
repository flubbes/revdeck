// Package tui implements the live terminal board.
package tui

import (
	"context"
	"errors"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/flubbes/revdeck/internal/board"
)

const (
	animInterval = 100 * time.Millisecond
	// defaultWidth/Height are used before Bubble Tea reports the real size.
	defaultWidth  = 100
	defaultHeight = 30
)

// Options configures the live model.
type Options struct {
	Scope    string
	Interval time.Duration
	Color    bool
	Context  context.Context
	Load     func(context.Context, bool) board.Result
	Open     func(string) error
	OnNewPR  func() error
	Now      func() time.Time
}

// Model is the Bubble Tea model for the live board.
type Model struct {
	state          ViewState
	width, height  int
	interval       time.Duration
	color          bool
	ctx            context.Context
	load           func(context.Context, bool) board.Result
	open           func(string) error
	onNewPR        func() error
	now            func() time.Time
	reloadPending  bool
	tickPending    bool
	hasAssignments bool
	layout         tableLayout
	// loaded holds every repository fetched successfully at least once.
	loaded map[string]bool
}

type loadResultMsg struct {
	result board.Result
}

type refreshTickMsg time.Time
type animTickMsg time.Time
type openResultMsg struct {
	err error
}

// New creates a model ready to receive load results.
func New(opts Options) Model {
	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = 60 * time.Second
	}
	return Model{
		state: ViewState{
			Scope:   opts.Scope,
			Loading: opts.Load != nil,
		},
		layout:   computeTableLayout(nil, defaultWidth, now()),
		width:    defaultWidth,
		height:   defaultHeight,
		interval: interval,
		color:    opts.Color,
		ctx:      ctx,
		load:     opts.Load,
		open:     opts.Open,
		onNewPR:  opts.OnNewPR,
		now:      now,
		loaded:   map[string]bool{},
	}
}

// Init starts the initial load and refresh timer. The animation ticker starts
// only while at least one pull request is assigned.
func (m Model) Init() tea.Cmd {
	return tea.Batch(m.refreshCmd(false), m.refreshTimerCmd())
}

func (m Model) refreshCmd(manual bool) tea.Cmd {
	load := m.load
	ctx := m.ctx
	if load == nil {
		return nil
	}
	return func() tea.Msg {
		return loadResultMsg{result: load(ctx, manual)}
	}
}

func (m Model) refreshTimerCmd() tea.Cmd {
	if m.interval <= 0 {
		return nil
	}
	return tea.Tick(m.interval, func(t time.Time) tea.Msg { return refreshTickMsg(t) })
}

func (m Model) animTickCmd() tea.Cmd {
	return tea.Tick(animInterval, func(t time.Time) tea.Msg { return animTickMsg(t) })
}

// Update handles Bubble Tea messages.
func (m Model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout = computeTableLayout(m.state.Items, m.width, m.now())
		m.ensureVisible()
		// A frame for the old size may arrive late and leave its scroll region behind.
		return m, tea.Sequence(tea.Raw(ansi.SetTopBottomMargins(0, 0)), tea.ClearScreen)
	case animTickMsg:
		m.tickPending = m.hasAssignments
		if m.hasAssignments {
			m.state.Spinner++
			return m, m.animTickCmd()
		}
		return m, nil
	case refreshTickMsg:
		timer := m.refreshTimerCmd()
		if m.state.Loading || m.load == nil {
			return m, timer
		}
		m.state.Loading = true
		return m, tea.Batch(m.refreshCmd(false), timer)
	case loadResultMsg:
		m.applyResult(msg.result)
		var cmds []tea.Cmd
		if m.reloadPending {
			m.reloadPending = false
			m.state.Loading = true
			cmds = append(cmds, m.refreshCmd(true))
		}
		if m.hasAssignments && !m.tickPending {
			m.tickPending = true
			cmds = append(cmds, m.animTickCmd())
		}
		return m, tea.Batch(cmds...)
	case openResultMsg:
		if msg.err != nil {
			m.state.Message = "Open failed: " + cleanText(msg.err.Error())
		} else {
			m.state.Message = ""
		}
		return m, nil
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m Model) hasInReview() bool {
	for _, item := range m.state.Items {
		if item.Assigned() {
			return true
		}
	}
	return false
}

func (m Model) handleKey(message tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch message.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "up", "k":
		m.state.Message = ""
		m.moveSelection(-1)
	case "down", "j":
		m.state.Message = ""
		m.moveSelection(1)
	case "home", "g":
		m.state.Message = ""
		m.selectIndex(0)
	case "end", "G":
		m.state.Message = ""
		m.selectIndex(len(m.state.Items) - 1)
	case "pgup":
		m.state.Message = ""
		capacity := listCapacity(m.state, m.height)
		m.moveSelection(-capacity)
	case "pgdown":
		m.state.Message = ""
		capacity := listCapacity(m.state, m.height)
		m.moveSelection(capacity)
	case "r":
		if m.load == nil {
			return m, nil
		}
		if m.state.Loading {
			m.reloadPending = true
			return m, nil
		}
		m.state.Message = ""
		m.state.Loading = true
		return m, m.refreshCmd(true)
	case "o", "enter":
		index := selectedItemIndex(m.state.Items, m.state.SelectedKey)
		if index < 0 || m.open == nil {
			return m, nil
		}
		url := m.state.Items[index].URL
		if url == "" {
			m.state.Message = "Pull request has no URL."
			return m, nil
		}
		open := m.open
		return m, func() tea.Msg {
			return openResultMsg{err: open(url)}
		}
	case "esc":
		m.state.Message = ""
	}
	return m, nil
}

func (m *Model) applyResult(result board.Result) {
	previousKeys := make(map[string]bool, len(m.state.Items))
	for _, old := range m.state.Items {
		previousKeys[old.Key()] = true
	}
	previousIndex := selectedItemIndex(m.state.Items, m.state.SelectedKey)
	if result.Scope != "" {
		m.state.Scope = result.Scope
	}
	stale := map[string]time.Time{}
	failed := map[string]bool{}
	for _, repoErr := range result.Errors {
		failed[repoErr.Repository] = true
	}
	items := slices.Clone(result.Items)
	seen := map[string]bool{}
	for _, item := range items {
		seen[item.Key()] = true
	}
	// Keep the previous rows of a repository whose refresh failed, so a
	// transient error never makes a pull request disappear or change status.
	for _, old := range m.state.Items {
		if failed[old.Repository] && !seen[old.Key()] {
			last := m.state.Stale[old.Repository]
			if last.IsZero() {
				last = m.state.FetchedAt
			}
			stale[old.Repository] = last
			items = append(items, old)
			seen[old.Key()] = true
		}
	}
	board.Sort(items)
	// The first successful load of a repository only shows what already exists.
	newPR := slices.ContainsFunc(items, func(item board.Item) bool {
		return m.loaded[item.Repository] && !previousKeys[item.Key()]
	})
	for _, repository := range result.Loaded {
		m.loaded[repository] = true
	}
	m.state.Stale = stale
	m.state.Items = items
	m.hasAssignments = m.hasInReview()
	m.layout = computeTableLayout(items, m.width, m.now())
	m.state.Errors = result.Errors
	m.state.FetchedAt = result.FetchedAt
	if m.state.FetchedAt.IsZero() {
		m.state.FetchedAt = m.now()
	}
	m.state.Loading = false
	m.state.Message = ""

	if len(items) == 0 {
		m.state.SelectedKey = ""
		m.state.Offset = 0
		return
	}
	if selectedItemIndex(items, m.state.SelectedKey) < 0 {
		m.state.SelectedKey = items[min(max(0, previousIndex), len(items)-1)].Key()
	}
	m.ensureVisible()
	if newPR && m.onNewPR != nil {
		if err := m.onNewPR(); err != nil {
			m.state.Message = "Sound failed: " + cleanText(err.Error())
		}
	}
}

func (m *Model) ensureVisible() {
	capacity := listCapacity(m.state, m.height)
	index := selectedItemIndex(m.state.Items, m.state.SelectedKey)
	if index < 0 {
		m.state.Offset = 0
		return
	}
	if m.state.Offset > index {
		m.state.Offset = index
	}
	if index >= m.state.Offset+capacity {
		m.state.Offset = index - capacity + 1
	}
	maxOffset := max(0, len(m.state.Items)-capacity)
	if m.state.Offset > maxOffset {
		m.state.Offset = maxOffset
	}
	if m.state.Offset < 0 {
		m.state.Offset = 0
	}
}

func (m *Model) moveSelection(delta int) {
	index := selectedItemIndex(m.state.Items, m.state.SelectedKey)
	if index < 0 {
		return
	}
	m.selectIndex(index + delta)
}

func (m *Model) selectIndex(index int) {
	if len(m.state.Items) == 0 {
		return
	}
	index = max(0, min(len(m.state.Items)-1, index))
	m.state.SelectedKey = m.state.Items[index].Key()
	m.ensureVisible()
}

// View renders the current screen.
func (m Model) View() tea.View {
	view := tea.NewView(renderView(m.state, m.width, m.height, m.color, m.now(), m.layout))
	view.AltScreen = true
	view.WindowTitle = "revdeck"
	return view
}

// Run starts the live view until the user quits or ctx is cancelled.
func Run(ctx context.Context, opts Options) error {
	opts.Context = ctx
	model := New(opts)
	_, err := tea.NewProgram(model, tea.WithContext(ctx)).Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil
	}
	return err
}
