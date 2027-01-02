package ui

import (
	"fmt"

	input "charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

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

// The kill and help dialogs cover the list, so the mouse does not reach through them
func (m *Model) dialogOpen() bool {
	return m.confirming != nil || m.showHelp
}

func (m *Model) overList(mouse tea.Mouse) bool {
	line := mouse.Y - m.listTop()
	return line >= 0 && line < m.listHeight()
}

// Mouse tracking takes the wheel away from the terminal, so it moves the selection instead
func (m *Model) handleWheel(mouse tea.Mouse) {
	steps := map[tea.MouseButton]int{tea.MouseWheelUp: -1, tea.MouseWheelDown: 1}
	if m.dialogOpen() || !m.overList(mouse) {
		return
	}
	m.moveSelection(steps[mouse.Button], false)
}

func (m *Model) handleClick(mouse tea.Mouse) {
	if mouse.Button != tea.MouseLeft || m.dialogOpen() || !m.overList(mouse) {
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
