package ui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var (
	plain  = lipgloss.NewStyle()
	dim    = lipgloss.NewStyle().Faint(true)
	bold   = lipgloss.NewStyle().Bold(true)
	cyan   = lipgloss.NewStyle().Foreground(lipgloss.Cyan)
	yellow = lipgloss.NewStyle().Foreground(lipgloss.Yellow)
	red    = lipgloss.NewStyle().Foreground(lipgloss.Red)
	green  = lipgloss.NewStyle().Foreground(lipgloss.Green)
	// What terminals show for "gray"
	gray = lipgloss.BrightBlack
)

// A piece of a line with its own style
type span struct {
	text  string
	style lipgloss.Style
}

// A selected line is drawn inverted as a whole, so every span has to carry that
func renderLine(selected bool, spans ...span) string {
	var line strings.Builder
	for _, piece := range spans {
		line.WriteString(piece.style.Reverse(selected).Render(piece.text))
	}
	return line.String()
}

func padEnd(text string, width int) string {
	return text + strings.Repeat(" ", max(0, width-ansi.StringWidth(text)))
}

func padStart(text string, width int) string {
	return strings.Repeat(" ", max(0, width-ansi.StringWidth(text))) + text
}

// Cuts a line that may carry styles to the terminal width
func clip(line string, width int) string {
	return ansi.Truncate(line, max(0, width), "…")
}

func nameWithPID(name string, pid int) string {
	return fmt.Sprintf("%s (%d)", name, pid)
}

func countProcesses(count int) string {
	if count == 1 {
		return "1 process"
	}
	return fmt.Sprintf("%d processes", count)
}
