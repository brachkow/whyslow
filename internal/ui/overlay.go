package ui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/brachkow/whyslow/internal/analyze"
)

const (
	dialogWidth = 64
	// Processes named in the kill dialog before the rest is summed up
	maxNamedProcesses = 6
)

func dialog(border lipgloss.Style, screenWidth int, lines ...string) string {
	return border.
		Border(lipgloss.RoundedBorder()).
		Padding(1, 2).
		Width(min(dialogWidth, max(0, screenWidth-2))).
		Render(strings.Join(lines, "\n"))
}

// Draws a dialog in the middle of the screen, over whatever is there
func overlay(screen, box string, width, height int) string {
	x := max(0, (width-lipgloss.Width(box))/2)
	y := max(0, (height-lipgloss.Height(box))/2)
	return lipgloss.NewCompositor(
		lipgloss.NewLayer(screen),
		lipgloss.NewLayer(box).X(x).Y(y).Z(1),
	).Render()
}

func (m *Model) killDialog() string {
	target := m.confirming
	border := lipgloss.NewStyle().BorderForeground(lipgloss.Red)
	if target.prompt != "" {
		return dialog(border.BorderForeground(lipgloss.Yellow), m.width,
			yellow.Bold(true).Render("It did not collect its zombies"),
			"",
			target.prompt,
			"",
			bold.Render("y")+" stop it now · "+bold.Render("f")+" force quit",
			dim.Render("any other key keeps it running"),
		)
	}

	lines := []string{red.Bold(true).Render(fmt.Sprintf("Kill %s?", target.label)), ""}
	for index, pid := range target.pids {
		if index == maxNamedProcesses {
			lines = append(lines, dim.Render(fmt.Sprintf("and %d more", len(target.pids)-maxNamedProcesses)))
			break
		}
		name := "?"
		if process := m.byPid[pid]; process != nil {
			name = process.Name
		}
		lines = append(lines, dim.Render(padEnd(fmt.Sprint(pid), processPIDWidth))+" "+name)
	}
	lines = append(lines, "",
		bold.Render("y")+" SIGTERM, asks them to quit · "+bold.Render("f")+" SIGKILL, forces them",
		dim.Render("any other key cancels"),
	)
	return dialog(border, m.width, lines...)
}

func (m *Model) helpDialog() string {
	// The room inside the dialog's border and padding
	m.help.SetWidth(min(dialogWidth, max(0, m.width-2)) - 6)
	return dialog(lipgloss.NewStyle().BorderForeground(lipgloss.Cyan), m.width,
		bold.Render("Keys"),
		"",
		m.help.FullHelpView(keys.FullHelp()),
		"",
		dim.Render("orphan: its parent exited · stale: left behind for long"),
		dim.Render(fmt.Sprintf("runaway: at least %g%% CPU for %g minutes", analyze.DefaultThresholds.RunawayCPUPercent, analyze.DefaultThresholds.RunawayAfterMin)),
		"",
		dim.Render("any key closes this"),
	)
}
