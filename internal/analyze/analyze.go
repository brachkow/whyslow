// Package analyze turns raw processes into analyzed ones: CPU share between two samples, and flags.
package analyze

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/brachkow/whyslow/internal/format"
	"github.com/brachkow/whyslow/internal/proc"
)

type sample struct {
	command    string
	elapsedSec float64
	cpuTimeSec float64
	at         time.Time
}

type Context struct {
	MyUID int
	// Started and supervised by launchd or systemd
	ManagedPIDs map[int]bool
	// pid 1, plus per-user subreapers like systemd --user
	AdopterPIDs map[int]bool
	// whyslow itself, which a container may run as a direct child of init
	SelfPID int
	Now     time.Time
}

type Thresholds struct {
	StaleOrphanAfterMin float64
	StuckAfterMin       float64
	RunawayCPUPercent   float64
	RunawayAfterMin     float64
	Ignore              []string
}

var DefaultThresholds = Thresholds{
	StaleOrphanAfterMin: 30,
	StuckAfterMin:       10,
	RunawayCPUPercent:   80,
	RunawayAfterMin:     10,
	// Crash reporters intentionally detach from their app, they are not real orphans
	Ignore: []string{"crashpad_handler", "chrome_crashpad_handler", "crashhelper"},
}

// Dropping below this share of the threshold ends a runaway streak, so short dips don't reset it
const runawayHysteresis = 0.75

func isSameProcess(previous sample, process proc.Info) bool {
	return previous.command == process.Command && previous.elapsedSec <= process.ElapsedSec
}

func IsOrphan(process proc.Info, context Context, config Thresholds) bool {
	return process.PID != context.SelfPID &&
		!context.AdopterPIDs[process.PID] &&
		context.AdopterPIDs[process.PPID] &&
		process.UID == context.MyUID &&
		// Processes started by the service manager or ones that daemonized on purpose lead their own session
		!strings.Contains(process.Stat, "s") &&
		// Helpers launched by apps lead their own group without a terminal; a job whose group leader died or that still holds a tty was left behind
		(process.PGID != process.PID || process.TTY != "??") &&
		!context.ManagedPIDs[process.PID] &&
		!slices.Contains(config.Ignore, process.Name)
}

func staleReason(process proc.Info, orphan bool, parent *proc.Info, config Thresholds) string {
	stuck := process.ElapsedSec >= config.StuckAfterMin*60
	if process.IsZombie() && stuck {
		parentName := "?"
		if parent != nil {
			parentName = parent.Name
		}
		return fmt.Sprintf("zombie, parent %s (%d) never reaped it", parentName, process.PPID)
	}
	if strings.HasPrefix(process.Stat, "T") && stuck {
		return "suspended job, alive for " + format.Duration(process.ElapsedSec)
	}
	if orphan && process.ElapsedSec >= config.StaleOrphanAfterMin*60 {
		return "orphaned, alive for " + format.Duration(process.ElapsedSec)
	}
	return ""
}

// Tracker remembers earlier samples, which CPU shares and runaway streaks are measured against
type Tracker struct {
	config       Thresholds
	samples      map[int]sample
	highCPUSince map[int]time.Time
}

func NewTracker(config Thresholds) *Tracker {
	return &Tracker{config: config, samples: map[int]sample{}, highCPUSince: map[int]time.Time{}}
}

func (t *Tracker) measureCPU(process proc.Info, now time.Time) float64 {
	previous, seen := t.samples[process.PID]
	if !seen || !isSameProcess(previous, process) || !now.After(previous.at) {
		return process.PsCPUPercent
	}
	return max(0, (process.CPUTimeSec-previous.cpuTimeSec)/now.Sub(previous.at).Seconds()*100)
}

func (t *Tracker) trackRunaway(process proc.Info, cpuPercent float64, now time.Time, isNew bool) {
	threshold := t.config.RunawayCPUPercent

	if isNew {
		// Without history, lifetime average CPU tells whether it has been burning since start
		lifetimeCPU := 0.0
		if process.ElapsedSec > 0 {
			lifetimeCPU = process.CPUTimeSec / process.ElapsedSec * 100
		}
		if lifetimeCPU >= threshold {
			t.highCPUSince[process.PID] = now.Add(-time.Duration(process.ElapsedSec * float64(time.Second)))
		} else if cpuPercent >= threshold {
			t.highCPUSince[process.PID] = now
		}
		return
	}

	_, burning := t.highCPUSince[process.PID]
	if !burning && cpuPercent >= threshold {
		t.highCPUSince[process.PID] = now
	}
	if burning && cpuPercent < threshold*runawayHysteresis {
		delete(t.highCPUSince, process.PID)
	}
}

func (t *Tracker) runawayReason(process proc.Info, now time.Time) string {
	since, burning := t.highCPUSince[process.PID]
	if !burning {
		return ""
	}
	duration := now.Sub(since).Seconds()
	if duration < t.config.RunawayAfterMin*60 {
		return ""
	}
	return fmt.Sprintf("≥%g%% CPU for %s", t.config.RunawayCPUPercent, format.Duration(duration))
}

func (t *Tracker) Update(processes []proc.Info, context Context) []proc.Analyzed {
	byPid := make(map[int]*proc.Info, len(processes))
	for index := range processes {
		byPid[processes[index].PID] = &processes[index]
	}
	for pid := range t.samples {
		if _, alive := byPid[pid]; !alive {
			delete(t.samples, pid)
			delete(t.highCPUSince, pid)
		}
	}

	analyzed := make([]proc.Analyzed, 0, len(processes))
	for _, process := range processes {
		previous, seen := t.samples[process.PID]
		isNew := !seen || !isSameProcess(previous, process)
		if isNew {
			delete(t.highCPUSince, process.PID)
		}

		cpuPercent := t.measureCPU(process, context.Now)
		t.trackRunaway(process, cpuPercent, context.Now, isNew)
		t.samples[process.PID] = sample{command: process.Command, elapsedSec: process.ElapsedSec, cpuTimeSec: process.CPUTimeSec, at: context.Now}

		orphan := IsOrphan(process, context, t.config)
		flags := []proc.Flag{}
		if orphan {
			flags = append(flags, proc.Flag{Kind: proc.Orphan, Reason: "its parent exited"})
		}
		if reason := staleReason(process, orphan, byPid[process.PPID], t.config); reason != "" {
			flags = append(flags, proc.Flag{Kind: proc.Stale, Reason: reason})
		}
		if reason := t.runawayReason(process, context.Now); reason != "" {
			flags = append(flags, proc.Flag{Kind: proc.Runaway, Reason: reason})
		}

		analyzed = append(analyzed, proc.Analyzed{Info: process, CPUPercent: cpuPercent, Flags: flags})
	}
	return analyzed
}

// CollectDescendants returns the pids of everything started below the root, without the root itself
func CollectDescendants(processes []proc.Analyzed, rootPID int) []int {
	childrenByParent := map[int][]int{}
	for _, process := range processes {
		childrenByParent[process.PPID] = append(childrenByParent[process.PPID], process.PID)
	}

	seen := map[int]bool{}
	result := []int{}
	queue := []int{rootPID}
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		for _, child := range childrenByParent[pid] {
			if child == rootPID || seen[child] {
				continue
			}
			seen[child] = true
			result = append(result, child)
			queue = append(queue, child)
		}
	}
	return result
}

// Sorter orders the heaviest first
type Sorter func(a, b proc.Weight) int

func descending[T int | float64](a, b T) int {
	if a > b {
		return -1
	}
	if a < b {
		return 1
	}
	return 0
}

// Busiest returns the process using the most CPU, the first of them on a tie. It panics on an empty list
func Busiest(processes []proc.Analyzed) proc.Analyzed {
	return slices.MaxFunc(processes, func(a, b proc.Analyzed) int { return -ByCPU(a.Weight(), b.Weight()) })
}

func ByCPU(a, b proc.Weight) int     { return descending(a.CPUPercent, b.CPUPercent) }
func ByMemory(a, b proc.Weight) int  { return descending(a.RSSKb, b.RSSKb) }
func ByRuntime(a, b proc.Weight) int { return descending(a.ElapsedSec, b.ElapsedSec) }
