// Package flow holds the logic of the live monitor strip, all of it pure.
package flow

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/brachkow/whyslow/internal/platform"
)

// CoreTimes are a core's time counters since boot; only their ratios matter, so any unit works
type CoreTimes struct {
	User, Nice, Sys, Idle, Irq float64
}

type CPURates struct {
	// Busy share of each core, 0 to 1
	Cores []float64
	// Shares of the whole machine, 0 to 1
	Apps   float64
	System float64
}

// MemoryRates are bytes per second moving between RAM and swap
type MemoryRates struct {
	SwappingOut float64
	SwappingIn  float64
}

// Level orders from fine to bad, so levels compare with < and >
type Level int

const (
	Quiet Level = iota
	Busy
	Heavy
)

const (
	mib = 1024 * 1024
	gib = 1024 * mib
)

type Thresholds struct {
	Busy, Heavy float64
}

// Starting points from watching a 16G M1 Pro; adjust when they misjudge real machines
var (
	// Swap goes through the disk, so even a few MB/s read back means apps wait
	SwapThresholds = Thresholds{Busy: 1 * mib, Heavy: 10 * mib}
	// Free disk space below which growing swap files (macOS) run out of room
	DiskRoomThresholds = Thresholds{Busy: 10 * gib, Heavy: 3 * gib}
	// Used share of a fixed-size swap (Linux); once it is full the kernel starts killing processes
	SwapFullThresholds = Thresholds{Busy: 0.9, Heavy: 0.98}
)

func WorstLevel(levels ...Level) Level {
	return slices.Max(append(levels, Quiet))
}

func LevelOf(value float64, thresholds Thresholds) Level {
	if value >= thresholds.Heavy {
		return Heavy
	}
	if value >= thresholds.Busy {
		return Busy
	}
	return Quiet
}

// For figures where less is worse, like free space
func levelBelow(value float64, thresholds Thresholds) Level {
	if value < thresholds.Heavy {
		return Heavy
	}
	if value < thresholds.Busy {
		return Busy
	}
	return Quiet
}

// CoreWaitLevel: any thread above the core count waits; half the cores' worth of waiting threads is a long line
func CoreWaitLevel(waiting, cores int) Level {
	return LevelOf(float64(waiting), Thresholds{Busy: 1, Heavy: math.Max(2, float64(cores)/2)})
}

func SwapInLevel(bytesPerSecond float64) Level {
	return LevelOf(bytesPerSecond, SwapThresholds)
}

// SustainedQueue returns the lowest of the recent readings.
// A live run queue is spiky: one reading can be far above the cores on a calm machine.
// The lowest reading only reports a line that lasted, and clears on the first calm reading
func SustainedQueue(recentReadings []int) int {
	if len(recentReadings) == 0 {
		return 0
	}
	return slices.Min(recentReadings)
}

// SaturatedShare is how busy the whole CPU has to be before threads count as waiting for a core
const SaturatedShare = 0.9

// WaitingForCore returns the threads that are ready but find no free core.
// A thread can only wait while every core is busy, so with idle time in the last second nothing waits.
// On macOS the queue comes from a kernel sample up to 5 seconds old, and after a burst ends it still shows
// the burst while the CPU has already calmed down
func WaitingForCore(queue, cores int, busy float64) int {
	if busy < SaturatedShare {
		return 0
	}
	return max(0, queue-cores)
}

// RecentAverage covers the last `count` values.
// The verdict uses a few seconds of swap-ins, so its wording does not flip every second around a threshold
func RecentAverage(values []float64, count int) float64 {
	recent := values[max(0, len(values)-count):]
	if len(recent) == 0 {
		return 0
	}
	sum := 0.0
	for _, value := range recent {
		sum += value
	}
	return sum / float64(len(recent))
}

func WaitingThreads(waiting int) string {
	if waiting == 0 {
		return "nothing waits"
	}
	if waiting == 1 {
		return "1 thread waits"
	}
	return fmt.Sprintf("%d threads wait", waiting)
}

type SwapRoom struct {
	// How full swap is, 0 to 1
	Share float64
	Level Level
	// Swap that grows into free disk space (macOS) instead of having a fixed size (Linux)
	Growable bool
}

// SwapRoomOf tells how close swap is to its limit: free disk space where it grows on demand, its own size where that is fixed.
// Pass diskFreeKnown false when the free space could not be read
func SwapRoomOf(swap *platform.SwapUsage, diskFreeBytes int64, diskFreeKnown bool) SwapRoom {
	if swap == nil || (!swap.Growable && swap.TotalBytes == 0) {
		return SwapRoom{}
	}
	if !swap.Growable {
		share := float64(swap.UsedBytes) / float64(swap.TotalBytes)
		return SwapRoom{Share: share, Level: LevelOf(share, SwapFullThresholds)}
	}
	if !diskFreeKnown {
		return SwapRoom{Growable: true}
	}
	room := float64(swap.UsedBytes + diskFreeBytes)
	share := 0.0
	if room > 0 {
		share = float64(swap.UsedBytes) / room
	}
	return SwapRoom{Share: share, Level: levelBelow(float64(diskFreeBytes), DiskRoomThresholds), Growable: true}
}

type Issue struct {
	Level Level
	Text  string
}

func cpuIssue(waitingForCore, cores int) *Issue {
	level := CoreWaitLevel(waitingForCore, cores)
	if level == Quiet {
		return nil
	}
	return &Issue{Level: level, Text: WaitingThreads(waitingForCore) + " for a core"}
}

var pressureLevels = map[platform.MemoryPressure]Level{
	platform.PressureUnknown:  Quiet,
	platform.PressureNormal:   Quiet,
	platform.PressureWarning:  Busy,
	platform.PressureCritical: Heavy,
}

// Reading back from disk is the concrete symptom, so at the same severity it wins over the system's general verdict
func memoryIssue(swappingIn float64, pressure platform.MemoryPressure) *Issue {
	reading := SwapInLevel(swappingIn)
	pressed := pressureLevels[pressure]
	if reading == Heavy {
		return &Issue{Level: Heavy, Text: "apps wait for disk"}
	}
	if pressed == Heavy {
		return &Issue{Level: Heavy, Text: "memory is full"}
	}
	if reading == Busy {
		return &Issue{Level: Busy, Text: "some apps wait for disk"}
	}
	if pressed == Busy {
		return &Issue{Level: Busy, Text: "memory is running low"}
	}
	return nil
}

func swapRoomIssue(room SwapRoom) *Issue {
	if room.Level == Quiet {
		return nil
	}
	texts := map[Level]string{Busy: "swap is almost full", Heavy: "swap is full"}
	if room.Growable {
		texts = map[Level]string{Busy: "disk is almost full", Heavy: "disk is full, swap cannot grow"}
	}
	return &Issue{Level: room.Level, Text: texts[room.Level]}
}

var verdictPrefixes = map[Level]string{Busy: "Tight", Heavy: "Slow"}

type Assessment struct {
	CPU    Level
	Memory Level
	// What the memory level means in words
	MemoryStatus string
	Swap         SwapRoom
	// Empty while swap has room
	SwapStatus string
	// The one-line answer to "is it slow, and why"
	Verdict Issue
}

type AssessmentInput struct {
	WaitingForCore int
	Cores          int
	SwappingIn     float64
	Pressure       platform.MemoryPressure
	Swap           *platform.SwapUsage
	DiskFreeBytes  int64
	DiskFreeKnown  bool
}

func Assess(input AssessmentInput) Assessment {
	room := SwapRoomOf(input.Swap, input.DiskFreeBytes, input.DiskFreeKnown)
	assessment := Assessment{MemoryStatus: "nothing waits", Swap: room, Verdict: Issue{Text: "Running fine: nothing waits"}}
	issues := []Issue{}

	if cpu := cpuIssue(input.WaitingForCore, input.Cores); cpu != nil {
		assessment.CPU = cpu.Level
		issues = append(issues, *cpu)
	}
	if memory := memoryIssue(input.SwappingIn, input.Pressure); memory != nil {
		assessment.Memory = memory.Level
		assessment.MemoryStatus = memory.Text
		issues = append(issues, *memory)
	}
	if swap := swapRoomIssue(room); swap != nil {
		assessment.SwapStatus = swap.Text
		issues = append(issues, *swap)
	}
	if len(issues) == 0 {
		return assessment
	}

	// The worst issue leads the verdict
	slices.SortStableFunc(issues, func(a, b Issue) int { return int(b.Level - a.Level) })
	texts := make([]string, 0, len(issues))
	for _, issue := range issues {
		texts = append(texts, issue.Text)
	}
	level := issues[0].Level
	assessment.Verdict = Issue{Level: level, Text: verdictPrefixes[level] + ": " + strings.Join(texts, " · ")}
	return assessment
}

func coreRates(before, after CoreTimes) (user, system float64) {
	user = after.User - before.User + after.Nice - before.Nice
	system = after.Sys - before.Sys + after.Irq - before.Irq
	total := user + system + after.Idle - before.Idle
	if total <= 0 {
		return 0, 0
	}
	return user / total, system / total
}

func RatesOfCPU(before, after []CoreTimes) CPURates {
	rates := CPURates{Cores: []float64{}}
	count := min(len(before), len(after))
	for index := range count {
		user, system := coreRates(before[index], after[index])
		rates.Cores = append(rates.Cores, user+system)
		rates.Apps += user / float64(count)
		rates.System += system / float64(count)
	}
	return rates
}

// Counters reset on reboot and never shrink otherwise, so a negative delta reads as zero
func perSecond(before, after int64, elapsedSec float64) float64 {
	return float64(max(0, after-before)) / elapsedSec
}

// RatesOfMemory returns false when no time passed between the two readings
func RatesOfMemory(before, after platform.MemoryCounters, elapsedSec float64) (MemoryRates, bool) {
	if elapsedSec <= 0 {
		return MemoryRates{}, false
	}
	return MemoryRates{
		SwappingOut: perSecond(before.SwapOuts, after.SwapOuts, elapsedSec),
		SwappingIn:  perSecond(before.SwapIns, after.SwapIns, elapsedSec),
	}, true
}

var blocks = []rune("▁▂▃▄▅▆▇█")

// Sparkline draws one block per value, scaled against `full`; values above it draw as a full block
func Sparkline(values []float64, full float64) string {
	line := make([]rune, 0, len(values))
	for _, value := range values {
		share := 0.0
		if full > 0 {
			share = math.Min(1, math.Max(0, value/full))
		}
		line = append(line, blocks[int(math.Round(share*float64(len(blocks)-1)))])
	}
	return string(line)
}

// Cells per frame. Above one cell a frame the dots would skip and could even look like they move backwards
var streamSpeed = map[Level]float64{Quiet: 0, Busy: 0.5, Heavy: 1}

// A gap of 2 moving 1 cell a frame would only flicker, with no visible direction
var streamGap = map[Level]int{Quiet: 1, Busy: 4, Heavy: 3}

type Direction int

const (
	Right Direction = iota
	Left
)

// Stream draws a pipe with dots travelling toward its arrowhead, faster and denser as the flow grows; a quiet pipe is empty
func Stream(length int, direction Direction, level Level, frame int) string {
	gap := streamGap[level]
	shift := int(math.Floor(float64(frame) * streamSpeed[level]))
	if direction == Left {
		shift = -shift
	}

	pipe := make([]rune, 0, length)
	for index := range max(0, length-1) {
		cell := '─'
		if level != Quiet && ((index-shift)%gap+gap)%gap == 0 {
			cell = '•'
		}
		pipe = append(pipe, cell)
	}
	if direction == Right {
		return string(pipe) + "▶"
	}
	return "◀" + string(pipe)
}

// Queue draws waiting threads as a line of dots at the door, one each, up to the room there is
func Queue(waiting, length int) string {
	dots := min(max(0, waiting), max(0, length))
	return strings.Repeat(" ", max(0, length)-dots) + strings.Repeat("●", dots)
}
