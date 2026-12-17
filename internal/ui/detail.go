package ui

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/brachkow/whyslow/internal/analyze"
	"github.com/brachkow/whyslow/internal/format"
	"github.com/brachkow/whyslow/internal/origin"
	"github.com/brachkow/whyslow/internal/proc"
)

const listening = " · listening on "

// The path from the first ancestor down to the process
func chainOf(process proc.Analyzed, byPid map[int]*proc.Analyzed) string {
	ancestors := origin.AncestorsOf(process, byPid)
	slices.Reverse(ancestors)
	names := []string{}
	for _, member := range append(ancestors, &process) {
		if member.PID > 0 {
			names = append(names, member.Name)
		}
	}
	return strings.Join(names, " → ")
}

// One line for all flags keeps the pane at a fixed height
func flagLine(flags []proc.Flag) string {
	spans := []span{}
	for index, flag := range flags {
		if index > 0 {
			spans = append(spans, span{" · ", plain})
		}
		spans = append(spans,
			span{string(flag.Kind), lipgloss.NewStyle().Bold(true).Foreground(flagColors[flag.Kind])},
			span{" " + flag.Reason, plain},
		)
	}
	return renderLine(false, spans...)
}

// A dimmed text, followed by the ports that fit into the rest of the width
func withPorts(text string, ports []int, width int) string {
	spans := []span{{text, dim}}
	if len(ports) > 0 {
		spans = append(spans, span{listening, dim})
		spans = append(spans, portSpans(ports, width-len(text)-len(listening))...)
	}
	return renderLine(false, spans...)
}

func groupDetail(group *proc.Group, byPid map[int]*proc.Analyzed, width int) []string {
	location := ""
	if group.Location != "" {
		location = " · " + format.Truncate(group.Location, width)
	}
	summary := fmt.Sprintf("%s · CPU %s · %s · up %s", countProcesses(len(group.Processes)), format.CPU(group.CPUPercent), format.Memory(float64(group.RSSKb)), format.Duration(group.ElapsedSec))
	chain := ""
	if len(group.Processes) > 0 {
		heaviest := slices.MaxFunc(group.Processes, func(a, b proc.Analyzed) int { return -analyze.ByCPU(a.Weight(), b.Weight()) })
		chain = chainOf(heaviest, byPid)
	}

	return []string{
		bold.Render(group.Title) + dim.Render(fmt.Sprintf(" · %s%s", origin.SectionTitle(group.Section), location)),
		group.Why,
		withPorts(summary, group.Ports, width),
		dim.Render(chain),
		flagLine(group.Flags),
	}
}

func processDetail(process *proc.Analyzed, byPid map[int]*proc.Analyzed, cwd string, ports []int, home string, width int) []string {
	parentName := "?"
	if parent := byPid[process.PPID]; parent != nil {
		parentName = parent.Name
	}
	location := "working directory unknown"
	if cwd != "" {
		location = "in " + origin.Tildify(cwd, home)
	}

	return []string{
		bold.Render(process.Args),
		dim.Render(fmt.Sprintf("pid %d · parent %s (%d) · %s · running %s · state %s", process.PID, parentName, process.PPID, process.User, format.Duration(process.ElapsedSec), process.Stat)),
		withPorts(location, ports, width),
		dim.Render(chainOf(*process, byPid)),
		flagLine(process.Flags),
	}
}

// A group row and its own process rows can both be in the batch, so processes count once by pid
func batchDetail(rows []row) []string {
	counted := map[int]bool{}
	members, cpu, rssKb := 0, 0.0, 0
	count := func(process proc.Analyzed) {
		if counted[process.PID] {
			return
		}
		counted[process.PID] = true
		members++
		cpu += process.CPUPercent
		rssKb += process.RSSKb
	}

	names := []string{}
	for _, entry := range rows {
		if entry.kind == processRow {
			count(*entry.process)
			names = append(names, fmt.Sprintf("%s (%d)", entry.process.Name, entry.process.PID))
			continue
		}
		for _, process := range entry.group.Processes {
			count(process)
		}
		names = append(names, entry.group.Title)
	}

	return []string{
		bold.Render(fmt.Sprintf("%d rows selected", len(rows))),
		dim.Render(fmt.Sprintf("%s · CPU %s · %s", countProcesses(members), format.CPU(cpu), format.Memory(float64(rssKb)))),
		strings.Join(names, ", "),
	}
}
