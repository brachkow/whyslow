// Package ui is the interactive view, built on Bubble Tea.
package ui

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/brachkow/whyslow/internal/analyze"
	"github.com/brachkow/whyslow/internal/origin"
	"github.com/brachkow/whyslow/internal/platform"
	"github.com/brachkow/whyslow/internal/proc"
	"github.com/brachkow/whyslow/internal/search"
	"github.com/brachkow/whyslow/internal/snapshot"
)

type sortKey string

const (
	sortCPU     sortKey = "cpu"
	sortMemory  sortKey = "memory"
	sortRuntime sortKey = "runtime"
)

var (
	sorters  = map[sortKey]analyze.Sorter{sortCPU: analyze.ByCPU, sortMemory: analyze.ByMemory, sortRuntime: analyze.ByRuntime}
	nextSort = map[sortKey]sortKey{sortCPU: sortMemory, sortMemory: sortRuntime, sortRuntime: sortCPU}
)

const (
	headerRows = 1
	detailRows = 7
	footerRows = 1
	// Status line, live monitor, detail pane and key hints
	chromeRows  = headerRows + monitorRows + detailRows + footerRows
	minListRows = 3
)

// A live snapshot, tagged with the live session that took it, so one from before the last toggle is dropped
type liveMsg struct {
	source   *snapshot.Live
	snapshot snapshot.Snapshot
	ready    bool
	err      error
}

type snapshotMsg struct {
	id       int
	snapshot snapshot.Snapshot
	err      error
}

type Model struct {
	system  platform.Platform
	cores   int
	selfPID int
	home    string
	width   int
	height  int

	snapshot snapshot.Snapshot
	byPid    map[int]*proc.Analyzed
	loading  bool
	// Only the newest refresh counts, so an older one that finishes late is dropped
	refreshID int
	err       string

	monitor      monitorState
	previous     sample
	recentQueues []int
	frame        int
	animating    bool

	sort        sortKey
	showQuiet   bool
	expanded    map[string]bool
	selectedKey string
	// Where a shift-selection started; the batch runs from here to the cursor. Empty without a batch
	anchorKey  string
	confirming *killTarget
	message    string
	// When the process list was last taken, shown in the header because it only refreshes on `r`
	updatedAt time.Time
	// Live mode takes a snapshot on every tick of the monitor, like htop. Nil when off
	live *snapshot.Live
	// A live snapshot is on its way, so the next tick does not start another
	liveBusy  bool
	search    textinput.Model
	searching bool
	spinner   spinner.Model
	help      help.Model
	showHelp  bool

	// Derived from the snapshot and the inputs above, rebuilt whenever those change
	matches search.Matches
	rows    []row
}

func New(system platform.Platform) *Model {
	home, _ := os.UserHomeDir()
	input := textinput.New()
	input.Prompt = "/"
	styles := input.Styles()
	styles.Focused.Prompt = cyan.Bold(true)
	input.SetStyles(styles)

	return &Model{
		system:   system,
		cores:    runtime.NumCPU(),
		selfPID:  os.Getpid(),
		home:     home,
		byPid:    map[int]*proc.Analyzed{},
		sort:     sortCPU,
		expanded: map[string]bool{},
		search:   input,
		spinner:  spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(yellow)),
		help:     help.New(),
	}
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.refresh(), prime(m.system))
}

func (m *Model) refresh() tea.Cmd {
	m.loading = true
	m.refreshID++
	id, system := m.refreshID, m.system
	take := func() tea.Msg {
		taken, err := snapshot.Take(system)
		return snapshotMsg{id: id, snapshot: taken, err: err}
	}
	if m.live != nil {
		// The footer shows "live" instead of the spinner, so it needs no ticks
		return take
	}
	return tea.Batch(take, m.spinner.Tick)
}

// Turning live mode on takes a first sample right away, so the next tick of the monitor already has CPU to compare
func (m *Model) toggleLive() tea.Cmd {
	if m.live != nil {
		m.live, m.liveBusy = nil, false
		return nil
	}
	m.live = snapshot.NewLive()
	return m.liveStep()
}

func (m *Model) liveStep() tea.Cmd {
	if m.live == nil || m.liveBusy {
		return nil
	}
	m.liveBusy = true
	source, system := m.live, m.system
	return func() tea.Msg {
		taken, ready, err := source.Next(system, time.Now())
		return liveMsg{source: source, snapshot: taken, ready: ready, err: err}
	}
}

func (m *Model) applySnapshot(taken snapshot.Snapshot) {
	m.err = ""
	m.snapshot = taken
	m.updatedAt = time.Now()
	m.byPid = proc.ByPID(m.snapshot.Processes)
	m.rebuild()
}

// Groups matched through some of their processes open by default; toggling flips that
func (m *Model) isExpanded(group *proc.Group) bool {
	match, matched := m.matches[group.ID]
	autoExpanded := matched && !match.All
	return m.expanded[group.ID] != autoExpanded
}

func (m *Model) rebuild() {
	m.matches = search.Groups(m.snapshot.Groups, m.search.Value(), m.snapshot.Ports)
	groups := m.snapshot.Groups
	if m.matches != nil {
		groups = slices.DeleteFunc(slices.Clone(groups), func(group proc.Group) bool {
			_, matched := m.matches[group.ID]
			return !matched
		})
	}

	sorter := sorters[m.sort]
	rows := []row{}
	// Search looks through quiet groups too, otherwise matches would hide behind the counter
	for _, view := range origin.ArrangeSections(groups, sorter, m.showQuiet || m.matches != nil) {
		rows = append(rows, row{kind: sectionRow, key: "section:" + string(view.Section), section: view.Section, count: len(view.Groups) + view.QuietCount})
		for index := range view.Groups {
			group := &view.Groups[index]
			rows = append(rows, row{kind: groupRow, key: group.ID, group: group})
			if !m.isExpanded(group) {
				continue
			}
			processes := group.Processes
			// A search that matched single processes shows only those, so there is no whole tree to draw
			if match := m.matches[group.ID]; match.PIDs != nil {
				processes = slices.DeleteFunc(slices.Clone(processes), func(process proc.Analyzed) bool { return !match.PIDs[process.PID] })
			}
			processes, labels := processTree(processes, sorter)
			for position := range processes {
				process := &processes[position]
				rows = append(rows, row{kind: processRow, key: fmt.Sprintf("%s/%d", group.ID, process.PID), group: group, process: process, label: labels[position]})
			}
		}
		if view.QuietCount > 0 {
			rows = append(rows, row{kind: quietRow, key: "quiet:" + string(view.Section), count: view.QuietCount})
		}
	}
	m.rows = rows
}

// An error takes a line of its own between the monitor and the list
func (m *Model) errorRows() int {
	if m.err != "" {
		return 1
	}
	return 0
}

func (m *Model) listHeight() int {
	return max(minListRows, m.height-chromeRows-m.errorRows())
}

// The line the list starts on, counted from the top of the screen
func (m *Model) listTop() int {
	return headerRows + monitorRows + m.errorRows()
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case snapshotMsg:
		if msg.id != m.refreshID {
			return m, nil
		}
		m.loading = false
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		m.applySnapshot(msg.snapshot)
		return m, nil

	case liveMsg:
		if msg.source != m.live {
			return m, nil
		}
		m.liveBusy = false
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		if msg.ready {
			m.applySnapshot(msg.snapshot)
		}
		return m, nil

	case primeMsg:
		m.previous = sample(msg)
		m.monitor.memory = &m.previous.memory
		m.monitor.diskFree, m.monitor.diskFreeKnown = msg.diskFree, msg.diskFreeKnown
		return m, poll(m.system)

	case sampleMsg:
		m.applySample(sample(msg))
		next := []tea.Cmd{poll(m.system), m.liveStep()}
		// Quiet pipes are empty, so the frame timer only runs while something moves
		if m.monitor.swapMoves() && !m.animating {
			m.animating = true
			next = append(next, nextFrame())
		}
		return m, tea.Batch(next...)

	case frameMsg:
		if !m.monitor.swapMoves() {
			m.animating = false
			return m, nil
		}
		m.frame++
		return m, nextFrame()

	case spinner.TickMsg:
		if !m.loading {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case zombieMsg:
		return m, m.zombiesResolved(msg)

	case tea.KeyPressMsg:
		cmd := m.handleKey(msg)
		m.rebuild()
		return m, cmd

	case tea.MouseWheelMsg:
		m.handleWheel(msg.Mouse())
		return m, nil

	case tea.MouseClickMsg:
		m.handleClick(msg.Mouse())
		m.rebuild()
		return m, nil
	}

	// Anything else, like the cursor blink, belongs to the search field
	if m.searching {
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		return m, cmd
	}
	return m, nil
}
