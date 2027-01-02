package ui

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/brachkow/whyslow/internal/flow"
	"github.com/brachkow/whyslow/internal/format"
	"github.com/brachkow/whyslow/internal/platform"
)

const (
	monitorRows = 4

	// A diagram of boxes joined by pipes, compact and flush left. Each box is as wide as its longest text needs
	cpuBoxWidth = 24
	// The CPU box grows to fit one bar per core up to this width, so 12 cores still fit 80 columns
	cpuBoxMaxWidth = 32
	boxGap         = 1
	memoryBoxWidth = 19
	// Long enough for a moving dot to show its direction with the busy gap of 4
	pipeWidth    = 5
	swapBoxWidth = 14
	// Waiting threads drawn as dots before the count
	maxQueueDots = 8
)

// Green is fine, yellow is tight, red means something waits
var stateColors = map[flow.Level]color.Color{flow.Quiet: lipgloss.Green, flow.Busy: lipgloss.Yellow, flow.Heavy: lipgloss.Red}

// Memory going out to disk is not a wait yet, so this never turns red
var flowColors = map[flow.Level]color.Color{flow.Quiet: gray, flow.Busy: lipgloss.Green, flow.Heavy: lipgloss.Yellow}

var waitColors = map[flow.Level]color.Color{flow.Quiet: gray, flow.Busy: lipgloss.Yellow, flow.Heavy: lipgloss.Red}

// The live figures, separate from the process snapshot, which only refreshes on demand
type monitorState struct {
	// Nil until two readings exist
	cpu *flow.CPURates
	// Threads above the core count, which have to wait for one
	waitingForCore int
	memory         *platform.MemoryUsage
	flows          *flow.MemoryRates
	// Free space on the volume swap grows into
	diskFree      int64
	diskFreeKnown bool
	// Bytes read back from swap in each of the last few seconds
	recentSwapIns []float64
}

func (m monitorState) swapLevels() (out, in flow.Level) {
	if m.flows == nil {
		return flow.Quiet, flow.Quiet
	}
	return flow.LevelOf(m.flows.SwappingOut, flow.SwapThresholds), flow.SwapInLevel(m.flows.SwappingIn)
}

func (m monitorState) swapMoves() bool {
	out, in := m.swapLevels()
	return out != flow.Quiet || in != flow.Quiet
}

func memoryText(bytes int64) string {
	return format.Memory(float64(bytes) / 1024)
}

type boxContent struct {
	text  string
	style lipgloss.Style
}

type box struct {
	title string
	width int
	level flow.Level
	lines [2]boxContent
}

// One line of a four-line box: titled top border, two lines of content, bottom border.
// Drawn by hand because the border carries the title and the state color
func (b box) line(index int) string {
	border := lipgloss.NewStyle().Foreground(stateColors[b.level])
	inner := b.width - 4

	if index == 0 {
		return border.Render("╭ ") + border.Bold(true).Render(b.title) + border.Render(" "+strings.Repeat("─", max(0, b.width-len(b.title)-4))+"╮")
	}
	if index == monitorRows-1 {
		return border.Render("╰" + strings.Repeat("─", b.width-2) + "╯")
	}
	content := b.lines[index-1]
	return border.Render("│ ") + content.style.Render(padEnd(ansi.Truncate(content.text, inner, ""), inner)) + border.Render(" │")
}

// Swap that grows on demand (macOS) has no size of its own; fixed swap (Linux) does
func swapText(swap *platform.SwapUsage) string {
	if swap == nil {
		return "?"
	}
	if swap.Growable {
		return memoryText(swap.UsedBytes)
	}
	if swap.TotalBytes == 0 {
		return "off"
	}
	return fmt.Sprintf("%s of %s", memoryText(swap.UsedBytes), memoryText(swap.TotalBytes))
}

// Calm cores are green and busy ones turn red, so a single pinned core stands out
var loadRamp = lipgloss.Blend1D(8, lipgloss.Color("#3fb950"), lipgloss.Color("#d29922"), lipgloss.Color("#f85149"))

// One bar per core, as high and as warm as the core is busy
// A space between bars keeps neighbouring cores apart, since a bar fills its whole cell
func coreBars(cores []float64) string {
	bars := make([]string, 0, len(cores))
	for _, share := range cores {
		step := min(len(loadRamp)-1, max(0, int(share*float64(len(loadRamp)))))
		bars = append(bars, lipgloss.NewStyle().Foreground(loadRamp[step]).Render(flow.Sparkline([]float64{share}, 1)))
	}
	return strings.Join(bars, " ")
}

func cpuBox(monitor monitorState, level flow.Level, cores int) box {
	busy, perCore := 0.0, []float64{}
	if monitor.cpu != nil {
		busy, perCore = monitor.cpu.Apps+monitor.cpu.System, monitor.cpu.Cores
	}
	percent := fmt.Sprintf("%.0f%%", busy*100)
	usage := padEnd(percent, 4) + " " + coreBars(perCore)
	if ansi.StringWidth(usage) > cpuBoxMaxWidth-4 {
		usage = fmt.Sprintf("%s of %d cores", percent, cores)
	}
	width := max(cpuBoxWidth, ansi.StringWidth(usage)+4)

	// Threads that found no free core line up inside the box, one dot each.
	// The words say the exact count, so the dots give way to them in a narrow box
	waiting := monitor.waitingForCore
	waitText := flow.WaitingThreads(waiting)
	queueRoom := max(0, width-4-len(waitText)-1)
	queueDots := flow.Queue(waiting, min(waiting, maxQueueDots, queueRoom))
	waitStyle := dim
	if level != flow.Quiet {
		waitStyle = lipgloss.NewStyle().Foreground(stateColors[level])
	}

	return box{title: "CPU", width: width, level: level, lines: [2]boxContent{
		{usage, plain},
		{strings.TrimLeft(queueDots+" "+waitText, " "), waitStyle},
	}}
}

func memoryBox(memory *platform.MemoryUsage, level flow.Level) box {
	used, compressed := "?", ""
	if memory != nil && memory.UsedBytes != nil {
		used = fmt.Sprintf("%s of %s", memoryText(*memory.UsedBytes), memoryText(memory.TotalBytes))
	}
	if memory != nil && memory.CompressedBytes != nil {
		compressed = memoryText(*memory.CompressedBytes) + " compressed"
	}
	return box{title: "Memory", width: memoryBoxWidth, level: level, lines: [2]boxContent{{used, plain}, {compressed, dim}}}
}

func swapBox(monitor monitorState, level flow.Level) box {
	var swap *platform.SwapUsage
	if monitor.memory != nil {
		swap = monitor.memory.Swap
	}
	free := ""
	if monitor.diskFreeKnown {
		free = memoryText(monitor.diskFree) + " free"
	}
	return box{title: "Swap", width: swapBoxWidth, level: level, lines: [2]boxContent{{swapText(swap), plain}, {free, dim}}}
}

func pipeStyle(colors map[flow.Level]color.Color, level flow.Level) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(colors[level]).Faint(level == flow.Quiet)
}

// The four lines of the diagram: CPU, Memory and Swap boxes, with two pipes between Memory and Swap
func renderMonitor(monitor monitorState, assessment flow.Assessment, cores, frame int) []string {
	outLevel, inLevel := monitor.swapLevels()
	cpu := cpuBox(monitor, assessment.CPU, cores)
	memory := memoryBox(monitor.memory, assessment.Memory)
	swap := swapBox(monitor, assessment.Swap.Level)

	// Memory leaves for disk through the top pipe and comes back through the bottom one
	pipes := [monitorRows]string{
		strings.Repeat(" ", pipeWidth),
		pipeStyle(flowColors, outLevel).Render(flow.Stream(pipeWidth, flow.Right, outLevel, frame)),
		pipeStyle(waitColors, inLevel).Render(flow.Stream(pipeWidth, flow.Left, inLevel, frame)),
		strings.Repeat(" ", pipeWidth),
	}

	lines := make([]string, 0, monitorRows)
	for index := range monitorRows {
		lines = append(lines, cpu.line(index)+strings.Repeat(" ", boxGap)+memory.line(index)+pipes[index]+swap.line(index))
	}
	return lines
}
