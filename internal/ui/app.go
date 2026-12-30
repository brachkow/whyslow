// Package ui is the interactive view, built on Bubble Tea.
package ui

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"charm.land/bubbles/v2/help"
	input "charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/brachkow/whyslow/internal/analyze"
	"github.com/brachkow/whyslow/internal/flow"
	"github.com/brachkow/whyslow/internal/kill"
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
	sorters     = map[sortKey]analyze.Sorter{sortCPU: analyze.ByCPU, sortMemory: analyze.ByMemory, sortRuntime: analyze.ByRuntime}
	nextSort    = map[sortKey]sortKey{sortCPU: sortMemory, sortMemory: sortRuntime, sortRuntime: sortCPU}
	killKeys    = map[string]syscall.Signal{"y": syscall.SIGTERM, "f": syscall.SIGKILL}
	signalNames = map[syscall.Signal]string{syscall.SIGTERM: "SIGTERM", syscall.SIGKILL: "SIGKILL"}
)

const (
	// Enough for a parent to handle SIGCHLD and collect its children
	zombieNudgeWait = time.Second
	selfReason      = "Nothing to kill: that is whyslow itself"

	headerRows = 1
	detailRows = 7
	footerRows = 1
	// Status line, live monitor, detail pane and key hints
	chromeRows  = headerRows + monitorRows + detailRows + footerRows
	minListRows = 3
)

// What a kill would hit. A prompt replaces the plain kill question, e.g. when stopping a zombie's parent is only the last resort
type killTarget struct {
	label  string
	pids   []int
	prompt string
}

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

// What came of asking parents to collect their zombies
type zombieMsg struct {
	names      string
	them       string
	parentPIDs []int
	collected  bool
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
	styles.Focused.Prompt = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Cyan)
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
		spinner:  spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(lipgloss.NewStyle().Foreground(lipgloss.Yellow))),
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
	m.byPid = make(map[int]*proc.Analyzed, len(m.snapshot.Processes))
	for index := range m.snapshot.Processes {
		m.byPid[m.snapshot.Processes[index].PID] = &m.snapshot.Processes[index]
	}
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

// Where the cursor and the shift-selection are in the current rows
type selection struct {
	selectable []int
	// Index of the cursor's row, or -1 for an empty list
	current int
	// Nil for an empty list. A list without selectable rows leaves it on a row that is not selectable
	selected *row
	anchor   int
	batch    []row
}

func (s selection) isBatch() bool {
	return len(s.batch) > 1
}

func (s selection) covers(key string) bool {
	return slices.ContainsFunc(s.batch, func(entry row) bool { return entry.key == key })
}

func (m *Model) indexOf(key string) int {
	return slices.IndexFunc(m.rows, func(entry row) bool { return entry.key == key && isSelectable(entry) })
}

func (m *Model) selection() selection {
	result := selection{current: -1, anchor: -1}
	for index, entry := range m.rows {
		if isSelectable(entry) {
			result.selectable = append(result.selectable, index)
		}
	}
	if len(m.rows) == 0 {
		return result
	}

	result.current = m.indexOf(m.selectedKey)
	if result.current == -1 && len(result.selectable) > 0 {
		result.current = result.selectable[0]
	}
	result.current = max(0, result.current)
	result.selected = &m.rows[result.current]
	if m.anchorKey != "" {
		result.anchor = m.indexOf(m.anchorKey)
	}
	result.batch = rowsInRange(m.rows, result.anchor, result.current)
	return result
}

func (m *Model) listHeight() int {
	errorRows := 0
	if m.err != "" {
		errorRows = 1
	}
	return max(minListRows, m.height-chromeRows-errorRows)
}

// The line the list starts on, counted from the top of the screen
func (m *Model) listTop() int {
	if m.err != "" {
		return headerRows + monitorRows + 1
	}
	return headerRows + monitorRows
}

// With `extend` the cursor moves and the anchor stays, otherwise any batch is dropped
func (m *Model) selectRow(target row, extend bool, current selection) {
	if extend && current.anchor == -1 && current.selected != nil {
		m.anchorKey = current.selected.key
	}
	if !extend {
		m.anchorKey = ""
	}
	m.selectedKey = target.key
}

func (m *Model) moveSelection(delta int, extend bool) {
	current := m.selection()
	if len(current.selectable) == 0 {
		return
	}
	position := slices.Index(current.selectable, current.current)
	next := current.selectable[min(len(current.selectable)-1, max(0, position+delta))]
	m.selectRow(m.rows[next], extend, current)
}

func (m *Model) toggleGroup(group *proc.Group) {
	m.expanded[group.ID] = !m.expanded[group.ID]
	m.anchorKey = ""
	m.selectedKey = group.ID
}

func zombiesOf(entry *row) []proc.Analyzed {
	if entry == nil {
		return nil
	}
	if entry.kind == processRow && entry.process.IsZombie() {
		return []proc.Analyzed{*entry.process}
	}
	allZombies := func(processes []proc.Analyzed) bool {
		return !slices.ContainsFunc(processes, func(process proc.Analyzed) bool { return !process.IsZombie() })
	}
	if entry.kind == groupRow && len(entry.group.Processes) > 0 && allZombies(entry.group.Processes) {
		return entry.group.Processes
	}
	return nil
}

// Zombies have already exited and only their parent can clear them, so ask it politely and offer to stop it only if it ignores that
func (m *Model) resolveZombies(zombies []proc.Analyzed) tea.Cmd {
	parentPIDs := []int{}
	names := []string{}
	ownedBySystem := false
	for _, zombie := range zombies {
		if slices.Contains(parentPIDs, zombie.PPID) {
			continue
		}
		parentPIDs = append(parentPIDs, zombie.PPID)
		parent := m.byPid[zombie.PPID]
		if parent == nil || zombie.PPID <= 1 || zombie.PPID == m.selfPID {
			ownedBySystem = true
			continue
		}
		names = append(names, fmt.Sprintf("%s (%d)", parent.Name, parent.PID))
	}
	if ownedBySystem {
		m.message = "These zombies belong to the system, which collects them itself"
		return nil
	}

	result := zombieMsg{names: strings.Join(names, ", "), them: "its zombie", parentPIDs: parentPIDs}
	if len(zombies) > 1 {
		result.them = fmt.Sprintf("its %d zombies", len(zombies))
	}
	m.message = fmt.Sprintf("Asking %s to collect %s…", result.names, result.them)

	zombiePIDs := map[int]bool{}
	for _, zombie := range zombies {
		zombiePIDs[zombie.PID] = true
	}
	system := m.system
	return func() tea.Msg {
		for _, pid := range parentPIDs {
			kill.NudgeParent(pid)
		}
		time.Sleep(zombieNudgeWait)

		current, _ := system.ReadProcesses()
		result.collected = !slices.ContainsFunc(current, func(candidate proc.Info) bool {
			return zombiePIDs[candidate.PID] && candidate.IsZombie()
		})
		return result
	}
}

func (m *Model) zombiesResolved(result zombieMsg) tea.Cmd {
	if result.collected {
		m.message = fmt.Sprintf("%s collected %s", result.names, result.them)
		return m.refresh()
	}

	where := ""
	for _, group := range m.snapshot.Groups {
		if slices.ContainsFunc(group.Processes, func(process proc.Analyzed) bool { return process.PID == result.parentPIDs[0] }) {
			where = fmt.Sprintf(" It runs in %s, quit it there to clear %s, or", group.Title, result.them)
			break
		}
	}
	m.message = ""
	m.confirming = &killTarget{label: result.names, pids: result.parentPIDs, prompt: fmt.Sprintf("%s ignored the request.%s", result.names, where)}
	return nil
}

// Every process of the group or below the process, without whyslow itself, which it never offers to kill
func (m *Model) pidsOf(entry row) []int {
	roots := []proc.Analyzed{}
	if entry.kind == groupRow {
		roots = entry.group.Processes
	}
	if entry.kind == processRow {
		roots = []proc.Analyzed{*entry.process}
	}

	pids := []int{}
	add := func(pid int) {
		if pid != m.selfPID && !slices.Contains(pids, pid) {
			pids = append(pids, pid)
		}
	}
	for _, root := range roots {
		add(root.PID)
		for _, pid := range analyze.CollectDescendants(m.snapshot.Processes, root.PID) {
			add(pid)
		}
	}
	return pids
}

// The target of a kill, or the reason why there is nothing to kill
func (m *Model) killTargetOf(entry *row) (*killTarget, string) {
	if entry == nil || !isSelectable(*entry) {
		return nil, selfReason
	}
	if entry.kind == processRow && entry.process.PID == m.selfPID {
		return nil, selfReason
	}
	pids := m.pidsOf(*entry)
	if len(pids) == 0 {
		return nil, selfReason
	}
	if entry.kind == groupRow {
		return &killTarget{label: fmt.Sprintf("%s: %s", entry.group.Title, countProcesses(len(pids))), pids: pids}, ""
	}
	children := ""
	if len(pids) > 1 {
		children = fmt.Sprintf(" and %d children", len(pids)-1)
	}
	return &killTarget{label: fmt.Sprintf("%s (%d)%s", entry.process.Name, entry.process.PID, children), pids: pids}, ""
}

// Overlapping rows (a group and its own processes) share pids, so each process counts once
func (m *Model) batchTargetOf(batch []row) (*killTarget, string) {
	pids := []int{}
	for _, entry := range batch {
		for _, pid := range m.pidsOf(entry) {
			process := m.byPid[pid]
			// Zombies are gone already and ignore signals
			if (process == nil || !process.IsZombie()) && !slices.Contains(pids, pid) {
				pids = append(pids, pid)
			}
		}
	}
	if len(pids) == 0 {
		return nil, "Nothing to kill in the selection: only zombies or whyslow itself"
	}
	return &killTarget{label: fmt.Sprintf("%d selected rows: %s", len(batch), countProcesses(len(pids))), pids: pids}, ""
}

func (m *Model) kill(target *killTarget, signal syscall.Signal) tea.Cmd {
	result := kill.Processes(target.pids, signal)
	failures := ""
	if len(result.Failed) > 0 {
		failures = fmt.Sprintf(", %d failed: %s", len(result.Failed), result.Failed[0].Error)
	}
	m.message = fmt.Sprintf("Sent %s to %s%s", signalNames[signal], countProcesses(len(result.Killed)), failures)
	m.anchorKey = ""
	return m.refresh()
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
		out, in := m.monitor.swapLevels()
		// Quiet pipes are empty, so the frame timer only runs while something moves
		if (out != flow.Quiet || in != flow.Quiet) && !m.animating {
			m.animating = true
			next = append(next, nextFrame())
		}
		return m, tea.Batch(next...)

	case frameMsg:
		out, in := m.monitor.swapLevels()
		if out == flow.Quiet && in == flow.Quiet {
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

func (m *Model) handleSearchKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.Key()
	shift := key.Mod&tea.ModShift != 0

	switch key.Code {
	case tea.KeyEscape:
		m.search.SetValue("")
		m.stopSearching()
		return nil
	case tea.KeyEnter:
		m.stopSearching()
		return nil
	case tea.KeyUp:
		m.moveSelection(-1, shift)
		return nil
	case tea.KeyDown:
		m.moveSelection(1, shift)
		return nil
	}

	var cmd tea.Cmd
	m.search, cmd = m.search.Update(msg)
	return cmd
}

func (m *Model) stopSearching() {
	m.searching = false
	m.search.Blur()
}

func (m *Model) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.Key()
	if key.Mod&tea.ModCtrl != 0 && key.Code == 'c' {
		return tea.Quit
	}
	if m.searching {
		return m.handleSearchKey(msg)
	}
	if m.showHelp {
		m.showHelp = false
		return nil
	}

	if m.confirming != nil {
		target := m.confirming
		m.confirming = nil
		if signal, confirmed := killKeys[key.Text]; confirmed {
			return m.kill(target, signal)
		}
		return nil
	}

	current := m.selection()
	escape := key.Code == tea.KeyEscape
	if escape && current.isBatch() {
		m.anchorKey = ""
		return nil
	}
	if escape && m.search.Value() != "" {
		m.search.SetValue("")
		return nil
	}
	if escape || key.Text == "q" {
		return tea.Quit
	}

	// An uppercase letter means shift was held, also in terminals that do not report the modifier
	shift := key.Mod&tea.ModShift != 0
	switch {
	case key.Code == tea.KeyUp || key.Text == "k":
		m.moveSelection(-1, shift)
	case key.Text == "K":
		m.moveSelection(-1, true)
	case key.Code == tea.KeyDown || key.Text == "j":
		m.moveSelection(1, shift)
	case key.Text == "J":
		m.moveSelection(1, true)
	case key.Code == tea.KeyEnter:
		if current.selected != nil && isSelectable(*current.selected) {
			m.toggleGroup(current.selected.group)
		}
	case input.Matches(msg, keys.Search):
		m.searching = true
		return m.search.Focus()
	case input.Matches(msg, keys.Sort):
		m.sort = nextSort[m.sort]
	case input.Matches(msg, keys.Quiet):
		m.showQuiet = !m.showQuiet
	case input.Matches(msg, keys.Refresh):
		return m.refresh()
	case input.Matches(msg, keys.Live):
		return m.toggleLive()
	case input.Matches(msg, keys.Kill):
		return m.startKill(current)
	case input.Matches(msg, keys.Help):
		m.showHelp = true
	}
	return nil
}

func (m *Model) startKill(current selection) tea.Cmd {
	if !current.isBatch() {
		if zombies := zombiesOf(current.selected); zombies != nil {
			return m.resolveZombies(zombies)
		}
	}

	target, reason := m.killTargetOf(current.selected)
	if current.isBatch() {
		target, reason = m.batchTargetOf(current.batch)
	}
	m.message = reason
	m.confirming = target
	return nil
}

func (m *Model) overList(mouse tea.Mouse) bool {
	line := mouse.Y - m.listTop()
	return line >= 0 && line < m.listHeight()
}

// Mouse tracking takes the wheel away from the terminal, so it moves the selection instead
func (m *Model) handleWheel(mouse tea.Mouse) {
	steps := map[tea.MouseButton]int{tea.MouseWheelUp: -1, tea.MouseWheelDown: 1}
	if m.confirming != nil || m.showHelp || !m.overList(mouse) {
		return
	}
	m.moveSelection(steps[mouse.Button], false)
}

func (m *Model) handleClick(mouse tea.Mouse) {
	if mouse.Button != tea.MouseLeft || m.confirming != nil || m.showHelp || !m.overList(mouse) {
		return
	}
	current := m.selection()
	visible := visibleWindow(m.rows, current.current, m.listHeight())
	clicked, found := rowAtLine(visible, mouse.Y-m.listTop())
	if !found || !isSelectable(clicked) {
		return
	}

	if mouse.Mod&tea.ModShift != 0 {
		m.selectRow(clicked, true, current)
		return
	}
	if port, hit := portAt(m.portsOf(clicked), mouse.X); hit {
		m.openPort(port)
		return
	}
	if clicked.kind == groupRow {
		m.toggleGroup(clicked.group)
		return
	}
	m.selectRow(clicked, false, current)
}

func (m *Model) portsOf(entry row) []int {
	if entry.kind == processRow {
		return m.snapshot.Ports[entry.process.PID]
	}
	return entry.group.Ports
}

func (m *Model) openPort(port int) {
	if err := openURL(portURL(port)); err != nil {
		m.message = fmt.Sprintf("Could not open :%d, %v", port, err)
		return
	}
	m.message = fmt.Sprintf("Opened %s", portURL(port))
}
