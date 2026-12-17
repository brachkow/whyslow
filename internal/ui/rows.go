package ui

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/brachkow/whyslow/internal/format"
	"github.com/brachkow/whyslow/internal/origin"
	"github.com/brachkow/whyslow/internal/proc"
)

var flagColors = map[proc.FlagKind]color.Color{
	proc.Orphan:  lipgloss.Yellow,
	proc.Stale:   lipgloss.Red,
	proc.Runaway: lipgloss.Magenta,
}

var sectionColors = map[proc.Section]color.Color{
	proc.Leftovers:  lipgloss.Red,
	proc.Projects:   lipgloss.Green,
	proc.Apps:       lipgloss.Cyan,
	proc.Background: lipgloss.Blue,
	proc.System:     gray,
	proc.Other:      gray,
}

const (
	markerWidth = 2
	titleWidth  = 28
	countWidth  = 5
	cpuWidth    = 8
	memWidth    = 8
	ageWidth    = 8
	portsWidth  = 20
	fixedWidth  = markerWidth + titleWidth + countWidth + cpuWidth + memWidth + ageWidth + 2 + portsWidth + 2

	processIndent   = 4
	processPIDWidth = 7
)

// Ports open http://localhost:<port> on click in terminals that support hyperlinks
func portSpans(ports []int, width int) []span {
	shown, hidden := format.FitPorts(ports, width)
	label := format.PortsLabel(shown, hidden)
	link := lipgloss.NewStyle().Foreground(lipgloss.Cyan)

	spans := []span{}
	for index, port := range shown {
		if index > 0 {
			spans = append(spans, span{" ", plain})
		}
		spans = append(spans, span{fmt.Sprintf(":%d", port), link.Hyperlink(fmt.Sprintf("http://localhost:%d", port))})
	}
	if hidden > 0 {
		separator := ""
		if len(shown) > 0 {
			separator = " "
		}
		spans = append(spans, span{fmt.Sprintf("%s+%d", separator, hidden), dim})
	}
	return append(spans, span{strings.Repeat(" ", max(0, width-len(label))), plain})
}

func renderSection(section proc.Section, count int) string {
	title := fmt.Sprintf("%s (%d)", origin.SectionTitle(section), count)
	return lipgloss.NewStyle().Bold(true).Foreground(sectionColors[section]).Render(title)
}

func renderQuiet(count int) string {
	return dim.Render(fmt.Sprintf("%s+ %d quiet, press a to show", strings.Repeat(" ", markerWidth), count))
}

// Selected rows are inverted, where dimmed text would be hard to read
func dimUnless(selected bool) lipgloss.Style {
	if selected {
		return plain
	}
	return dim
}

func stats(weight proc.Weight) string {
	return padStart(format.CPU(weight.CPUPercent), cpuWidth) +
		padStart(format.Memory(float64(weight.RSSKb)), memWidth) +
		padStart(format.Duration(weight.ElapsedSec), ageWidth)
}

func renderGroup(group *proc.Group, expanded, selected bool, width int) string {
	badgesWidth := 0
	badges := []span{}
	for _, flag := range group.Flags {
		badges = append(badges, span{string(flag.Kind) + " ", lipgloss.NewStyle().Bold(true).Foreground(flagColors[flag.Kind])})
		badgesWidth += len(flag.Kind) + 1
	}
	marker := "▸ "
	if expanded {
		marker = "▾ "
	}
	count := padEnd(padStart(strconv.Itoa(len(group.Processes)), countWidth-1), countWidth)

	spans := []span{{marker + padEnd(format.Truncate(group.Title, titleWidth-1), titleWidth) + count + stats(group.Weight()) + "  ", plain}}
	spans = append(spans, portSpans(group.Ports, portsWidth)...)
	spans = append(spans, span{"  ", plain})
	spans = append(spans, badges...)
	spans = append(spans, span{format.Truncate(group.Why, max(0, width-fixedWidth-badgesWidth)), dimUnless(selected)})
	return renderLine(selected, spans...)
}

func renderProcess(process *proc.Analyzed, label string, ports []int, selected bool, width int) string {
	commandWidth := markerWidth + titleWidth + countWidth - processIndent - processPIDWidth - 2
	flags := make([]string, 0, len(process.Flags))
	for _, flag := range process.Flags {
		flags = append(flags, string(flag.Kind))
	}

	spans := []span{
		{strings.Repeat(" ", processIndent), plain},
		{padEnd(strconv.Itoa(process.PID), processPIDWidth), dimUnless(selected)},
		{"  " + padEnd(format.Truncate(label, commandWidth-1), commandWidth) + stats(process.Weight()) + "  ", plain},
	}
	spans = append(spans, portSpans(ports, portsWidth)...)
	spans = append(spans, span{"  ", plain})
	spans = append(spans, span{format.Truncate(strings.Join(flags, " "), max(0, width-fixedWidth)), lipgloss.NewStyle().Foreground(lipgloss.Yellow)})
	return renderLine(selected, spans...)
}
