package analyze_test

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/brachkow/whyslow/internal/analyze"
	"github.com/brachkow/whyslow/internal/proc"
)

const (
	myUID  = 501
	minute = 60
)

var now = time.UnixMilli(1_800_000_000_000)

var nextPID = 1000

// makeProcess returns a plain background process of the current user.
// The pid, group, command and arguments follow from the overrides when those leave them unset
func makeProcess(overrides ...func(*proc.Info)) proc.Info {
	process := proc.Info{PPID: 500, UID: myUID, User: "me", RSSKb: 2048, ElapsedSec: 60, Stat: "S", TTY: "??"}
	for _, override := range overrides {
		override(&process)
	}
	if process.PID == 0 {
		nextPID++
		process.PID = nextPID
	}
	if process.PGID == 0 {
		process.PGID = process.PID
	}
	if process.Name == "" {
		process.Name = fmt.Sprintf("tool%d", process.PID)
	}
	if process.Command == "" {
		process.Command = "/usr/local/bin/" + process.Name
	}
	if process.Args == "" {
		process.Args = process.Name + " run"
	}
	return process
}

// A job adopted by pid 1 whose group leader is gone
func makeOrphan(overrides ...func(*proc.Info)) proc.Info {
	base := func(process *proc.Info) {
		process.PID, process.PPID, process.PGID, process.Stat = 5000, 1, 4990, "S"
	}
	return makeProcess(append([]func(*proc.Info){base}, overrides...)...)
}

func makeContext(at time.Time) analyze.Context {
	return analyze.Context{MyUID: myUID, ManagedPIDs: map[int]bool{}, AdopterPIDs: map[int]bool{1: true}, SelfPID: 0, Now: at}
}

func kindsOf(process proc.Analyzed) []proc.FlagKind {
	kinds := []proc.FlagKind{}
	for _, flag := range process.Flags {
		kinds = append(kinds, flag.Kind)
	}
	return kinds
}

func analyzeOnce(process proc.Info, context analyze.Context) proc.Analyzed {
	return analyze.NewTracker(analyze.DefaultThresholds).Update([]proc.Info{process}, context)[0]
}

func TestOrphanDetection(t *testing.T) {
	withSubreaper := map[int]bool{1: true, 900: true}

	cases := []struct {
		name     string
		process  proc.Info
		managed  map[int]bool
		adopters map[int]bool
		want     bool
	}{
		{
			name:    "flags a job whose group leader died",
			process: makeOrphan(),
			want:    true,
		},
		{
			name:    "flags a group leader that still holds a terminal",
			process: makeOrphan(func(p *proc.Info) { p.PGID, p.TTY = 5000, "ttys003" }),
			want:    true,
		},
		{
			name:    "ignores a detached group leader, like app helpers",
			process: makeOrphan(func(p *proc.Info) { p.PGID, p.TTY = 5000, "??" }),
			want:    false,
		},
		{
			name:    "ignores session leaders that daemonized on purpose",
			process: makeOrphan(func(p *proc.Info) { p.Stat = "Ss" }),
			want:    false,
		},
		{
			name:    "ignores processes managed by the service manager",
			process: makeOrphan(),
			managed: map[int]bool{5000: true},
			want:    false,
		},
		{
			name:     "flags processes adopted by a per-user subreaper like systemd --user",
			process:  makeOrphan(func(p *proc.Info) { p.PPID = 900 }),
			adopters: withSubreaper,
			want:     true,
		},
		{
			name:     "never flags an adopter itself",
			process:  makeOrphan(func(p *proc.Info) { p.PID, p.PPID = 900, 1 }),
			adopters: withSubreaper,
			want:     false,
		},
		{
			name:    "ignores processes of other users",
			process: makeOrphan(func(p *proc.Info) { p.UID = 0 }),
			want:    false,
		},
		{
			name:    "ignores processes with a living parent",
			process: makeOrphan(func(p *proc.Info) { p.PPID = 777 }),
			want:    false,
		},
		{
			name:    "ignores configured names",
			process: makeOrphan(func(p *proc.Info) { p.Name = "crashpad_handler" }),
			want:    false,
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			context := makeContext(now)
			if test.managed != nil {
				context.ManagedPIDs = test.managed
			}
			if test.adopters != nil {
				context.AdopterPIDs = test.adopters
			}

			kinds := kindsOf(analyzeOnce(test.process, context))

			if got := slices.Contains(kinds, proc.Orphan); got != test.want {
				t.Errorf("flags = %v, orphan flagged = %v, want %v", kinds, got, test.want)
			}
		})
	}

	t.Run("never flags whyslow itself", func(t *testing.T) {
		self := makeOrphan(func(p *proc.Info) { p.PID = 4242 })
		context := makeContext(now)
		context.SelfPID = 4242

		result := analyzeOnce(self, context)

		if len(result.Flags) != 0 {
			t.Errorf("flags = %v, want none", result.Flags)
		}
	})
}

func TestStaleDetection(t *testing.T) {
	cases := []struct {
		name    string
		process proc.Info
		want    bool
	}{
		{
			name:    "does not mark a fresh orphan stale",
			process: makeOrphan(func(p *proc.Info) { p.ElapsedSec = 29 * minute }),
			want:    false,
		},
		{
			name:    "marks an orphan stale after the threshold",
			process: makeOrphan(func(p *proc.Info) { p.ElapsedSec = 30 * minute }),
			want:    true,
		},
		{
			name:    "marks a long-suspended job stale",
			process: makeProcess(func(p *proc.Info) { p.Stat, p.ElapsedSec = "T", 10*minute }),
			want:    true,
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			kinds := kindsOf(analyzeOnce(test.process, makeContext(now)))

			if got := slices.Contains(kinds, proc.Stale); got != test.want {
				t.Errorf("flags = %v, stale flagged = %v, want %v", kinds, got, test.want)
			}
		})
	}

	t.Run("marks a long-lived zombie stale and names its parent", func(t *testing.T) {
		parent := makeProcess(func(p *proc.Info) { p.PID, p.Name = 42, "node" })
		zombie := makeProcess(func(p *proc.Info) { p.PPID, p.Stat, p.ElapsedSec = 42, "Z+", 11*minute })

		analyzed := analyze.NewTracker(analyze.DefaultThresholds).Update([]proc.Info{parent, zombie}, makeContext(now))

		want := []proc.Flag{{Kind: proc.Stale, Reason: "zombie, parent node (42) never reaped it"}}
		if !slices.Equal(analyzed[1].Flags, want) {
			t.Errorf("flags = %v, want %v", analyzed[1].Flags, want)
		}
	})

	t.Run("does not mark a zombie that is about to be reaped", func(t *testing.T) {
		zombie := makeProcess(func(p *proc.Info) { p.Stat, p.ElapsedSec = "Z", 5 })

		kinds := kindsOf(analyzeOnce(zombie, makeContext(now)))

		if len(kinds) != 0 {
			t.Errorf("flags = %v, want none", kinds)
		}
	})
}

func TestRunawayDetection(t *testing.T) {
	cases := []struct {
		name    string
		process proc.Info
		want    bool
	}{
		{
			name:    "flags a process that burned CPU for its whole long life",
			process: makeProcess(func(p *proc.Info) { p.ElapsedSec, p.CPUTimeSec = 20*minute, 19*minute }),
			want:    true,
		},
		{
			name:    "does not flag a short burst",
			process: makeProcess(func(p *proc.Info) { p.ElapsedSec, p.CPUTimeSec = 5*minute, 5*minute }),
			want:    false,
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			kinds := kindsOf(analyzeOnce(test.process, makeContext(now)))

			if got := slices.Contains(kinds, proc.Runaway); got != test.want {
				t.Errorf("flags = %v, runaway flagged = %v, want %v", kinds, got, test.want)
			}
		})
	}

	t.Run("flags sustained load observed across samples", func(t *testing.T) {
		tracker := analyze.NewTracker(analyze.DefaultThresholds)
		base := makeProcess(func(p *proc.Info) { p.ElapsedSec, p.CPUTimeSec = 60*minute, 0 })
		afterMinute, afterEleven := base, base
		afterMinute.ElapsedSec, afterMinute.CPUTimeSec = base.ElapsedSec+60, 60
		afterEleven.ElapsedSec, afterEleven.CPUTimeSec = base.ElapsedSec+11*minute, 11*minute

		tracker.Update([]proc.Info{base}, makeContext(now))
		tracker.Update([]proc.Info{afterMinute}, makeContext(now.Add(time.Minute)))
		result := tracker.Update([]proc.Info{afterEleven}, makeContext(now.Add(11*time.Minute)))

		if kinds := kindsOf(result[0]); !slices.Contains(kinds, proc.Runaway) {
			t.Errorf("flags = %v, want runaway among them", kinds)
		}
	})

	t.Run("measures CPU from cputime delta between samples", func(t *testing.T) {
		tracker := analyze.NewTracker(analyze.DefaultThresholds)
		base := makeProcess(func(p *proc.Info) { p.CPUTimeSec, p.PsCPUPercent = 10, 3 })
		later := base
		later.ElapsedSec, later.CPUTimeSec = base.ElapsedSec+2, 11

		tracker.Update([]proc.Info{base}, makeContext(now))
		result := tracker.Update([]proc.Info{later}, makeContext(now.Add(2*time.Second)))

		if got := result[0].CPUPercent; math.Abs(got-50) > 0.005 {
			t.Errorf("CPUPercent = %v, want about 50", got)
		}
	})

	t.Run("resets history when a pid is reused by another program", func(t *testing.T) {
		tracker := analyze.NewTracker(analyze.DefaultThresholds)
		base := makeProcess(func(p *proc.Info) { p.CPUTimeSec, p.PsCPUPercent = 1000, 7 })
		reused := base
		reused.Command, reused.ElapsedSec, reused.CPUTimeSec = "/bin/other", 1, 0

		tracker.Update([]proc.Info{base}, makeContext(now))
		result := tracker.Update([]proc.Info{reused}, makeContext(now.Add(2*time.Second)))

		if got := result[0].CPUPercent; got != 7 {
			t.Errorf("CPUPercent = %v, want 7", got)
		}
	})
}

func TestCollectDescendants(t *testing.T) {
	analyzed := func(pid, ppid int) proc.Analyzed {
		info := makeProcess(func(p *proc.Info) {
			p.PID = pid
			if ppid != 0 {
				p.PPID = ppid
			}
		})
		return proc.Analyzed{Info: info, Flags: []proc.Flag{}}
	}

	cases := []struct {
		name      string
		processes []proc.Analyzed
		root      int
		want      []int
	}{
		{
			name:      "walks the whole subtree",
			processes: []proc.Analyzed{analyzed(10, 1), analyzed(11, 10), analyzed(12, 11), analyzed(20, 1)},
			root:      10,
			want:      []int{11, 12},
		},
		{
			name:      "returns nothing for a leaf",
			processes: []proc.Analyzed{analyzed(10, 0)},
			root:      10,
			want:      []int{},
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := analyze.CollectDescendants(test.processes, test.root)

			if !slices.Equal(got, test.want) {
				t.Errorf("CollectDescendants(processes, %d) = %v, want %v", test.root, got, test.want)
			}
		})
	}
}
