package ui

import (
	"fmt"
	"strings"
	"time"

	input "charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/brachkow/whyslow/internal/format"
	"github.com/charmbracelet/x/ansi"
)

var (
	cyan   = lipgloss.NewStyle().Foreground(lipgloss.Cyan)
	yellow = lipgloss.NewStyle().Foreground(lipgloss.Yellow)
	red    = lipgloss.NewStyle().Foreground(lipgloss.Red)
	green  = lipgloss.NewStyle().Foreground(lipgloss.Green)
)

func (m *Model) View() tea.View {
	view := tea.NewView(m.render())
	view.AltScreen = true
	view.WindowTitle = "whyslow"
	// Clicks and the wheel reach the program instead of the terminal
	view.MouseMode = tea.MouseModeCellMotion
	return view
}

func (m *Model) render() string {
	// The terminal size arrives as the first message
	if m.width == 0 || m.height == 0 {
		return ""
	}
	current := m.selection()
	assessment := m.assessment()

	lines := []string{m.renderHeader()}
	lines = append(lines, renderMonitor(m.monitor, assessment, m.cores, m.frame)...)
	if m.err != "" {
		lines = append(lines, red.Render(m.err))
	}
	lines = append(lines, m.renderList(current)...)
	for index, line := range lines {
		lines[index] = clip(line, m.width)
	}

	lines = append(lines, m.renderDetail(current), clip(m.renderFooter(current), m.width))
	screen := strings.Join(lines, "\n")
	if m.confirming != nil {
		return overlay(screen, m.killDialog(), m.width, m.height)
	}
	if m.showHelp {
		return overlay(screen, m.helpDialog(), m.width, m.height)
	}
	return screen
}

// The name on the left, the sort order on the right
func (m *Model) renderHeader() string {
	left := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Cyan).Render("whyslow") + "  "
	right := "  " + dim.Render("sort: "+string(m.sort))
	room := max(0, m.width-ansi.StringWidth(left)-ansi.StringWidth(right))
	return left + strings.Repeat(" ", room) + right
}

// Always exactly as many lines as the list is high, so the panes below stay in place
func (m *Model) renderList(current selection) []string {
	height := m.listHeight()
	lines := make([]string, 0, height)

	for _, entry := range visibleWindow(m.rows, current.current, height) {
		selected := isSelectable(entry) && ((current.selected != nil && entry.key == current.selected.key) || current.covers(entry.key))
		switch entry.kind {
		case sectionRow:
			lines = append(lines, "", renderSection(entry.section, entry.count))
		case quietRow:
			lines = append(lines, renderQuiet(entry.count))
		case groupRow:
			lines = append(lines, renderGroup(entry.group, m.isExpanded(entry.group), selected, m.width))
		case processRow:
			lines = append(lines, renderProcess(entry.process, entry.label, m.snapshot.Ports[entry.process.PID], selected, m.width))
		}
	}

	for len(lines) < height {
		lines = append(lines, "")
	}
	return lines[:height]
}

func (m *Model) detailLines(current selection, width int) []string {
	if current.isBatch() {
		return batchDetail(current.batch)
	}
	if current.selected == nil {
		return nil
	}
	selected := current.selected
	switch selected.kind {
	case groupRow:
		return groupDetail(selected.group, m.byPid, width)
	case processRow:
		pid := selected.process.PID
		return processDetail(selected.process, m.byPid, m.snapshot.Cwds[pid], m.snapshot.Ports[pid], m.home, width)
	}
	return nil
}

func (m *Model) renderDetail(current selection) string {
	// A border and one cell of padding on each side
	inner := max(0, m.width-4)
	lines := m.detailLines(current, inner)
	for index, line := range lines {
		lines[index] = clip(line, inner)
	}

	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(gray).
		Padding(0, 1).
		Width(m.width).
		Height(detailRows).
		MaxHeight(detailRows).
		Render(strings.Join(lines, "\n"))
}

func (m *Model) renderFooter(current selection) string {
	if m.searching {
		return m.search.View() + dim.Render(fmt.Sprintf("  %d groups · enter apply · esc clear", len(m.matches)))
	}

	footer := m.refreshStatus() + dim.Render(" · ")
	if query := m.search.Value(); query != "" {
		footer += cyan.Render("/"+query+" ") + dim.Render(fmt.Sprintf("%d groups, esc clears · ", len(m.matches)))
	}
	if current.isBatch() {
		footer += cyan.Render(fmt.Sprintf("%d selected, x kills all, esc clears · ", len(current.batch)))
	}
	if m.message != "" {
		footer += m.message + dim.Render(" · ")
	}
	// The help shortens itself to the room that is left
	m.help.SetWidth(max(0, m.width-ansi.StringWidth(footer)))
	return footer + m.help.ShortHelpView(keys.ShortHelp())
}

// Outside live mode the list only refreshes on `r`, so its age leads the status bar, next to the keys that refresh it
func (m *Model) refreshStatus() string {
	hint := func(binding input.Binding, desc string) string {
		return m.help.Styles.ShortKey.Render(binding.Help().Key) + " " + m.help.Styles.ShortDesc.Render(desc)
	}
	separator := m.help.Styles.ShortSeparator.Render(m.help.ShortSeparator)
	if m.live != nil {
		return green.Render("● live") + dim.Render(" · ") + hint(keys.Live, "stop live")
	}
	age := dim.Render(updatedText(m.updatedAt, time.Now()))
	if m.loading {
		age = m.spinner.View() + yellow.Render(" refreshing")
	}
	return age + dim.Render(" · ") + hint(keys.Refresh, "refresh") + separator + hint(keys.Live, "live")
}

func updatedText(updatedAt, now time.Time) string {
	if updatedAt.IsZero() {
		return "loading"
	}
	age := now.Sub(updatedAt).Seconds()
	if age < 1 {
		return "updated just now"
	}
	return "updated " + format.Duration(age) + " ago"
}
