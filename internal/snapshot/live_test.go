package snapshot

import (
	"testing"
	"time"

	"github.com/brachkow/whyslow/internal/platform"
	"github.com/brachkow/whyslow/internal/proc"
)

// A platform that counts which processes it was asked about for working directories
type fakeSystem struct {
	platform.Platform
	processes []proc.Info
	asked     [][]int
}

func (f *fakeSystem) ReadProcesses() ([]proc.Info, error) { return f.processes, nil }
func (f *fakeSystem) ReadServices([]proc.Info, bool) map[int]platform.ServiceInfo {
	return map[int]platform.ServiceInfo{}
}
func (f *fakeSystem) AdopterPIDs([]proc.Info) map[int]bool         { return map[int]bool{1: true} }
func (f *fakeSystem) ReadListeningPorts([]proc.Info) map[int][]int { return map[int][]int{} }
func (f *fakeSystem) Rules() platform.Rules                        { return platform.DarwinRules }
func (f *fakeSystem) ReadCwds(processes []proc.Info) map[int]string {
	pids := []int{}
	cwds := map[int]string{}
	for _, process := range processes {
		pids = append(pids, process.PID)
		cwds[process.PID] = "/tmp"
	}
	f.asked = append(f.asked, pids)
	return cwds
}

func process(pid int) proc.Info {
	return proc.Info{PID: pid, PPID: 1, Name: "sleep", Command: "sleep", ElapsedSec: 10}
}

func TestLiveFirstCallOnlyPrimes(t *testing.T) {
	system := &fakeSystem{processes: []proc.Info{process(10)}}
	live := NewLive()

	_, ready, err := live.Next(system, time.Unix(0, 0))

	if ready || err != nil {
		t.Errorf("ready %v, err %v", ready, err)
	}
}

func TestLiveAsksOnlyForNewProcessesBetweenFullReads(t *testing.T) {
	system := &fakeSystem{processes: []proc.Info{process(10), process(11)}}
	live := NewLive()
	start := time.Unix(0, 0)
	_, _, _ = live.Next(system, start)
	system.processes = append(system.processes, process(12))

	_, _, _ = live.Next(system, start.Add(time.Second))

	last := system.asked[len(system.asked)-1]
	if len(last) != 1 || last[0] != 12 {
		t.Errorf("asked for %v, want only the new process 12", last)
	}
}

func TestLiveDoesNotAskTwiceForTheSameProcess(t *testing.T) {
	system := &fakeSystem{processes: []proc.Info{process(10)}}
	live := NewLive()
	start := time.Unix(0, 0)
	_, _, _ = live.Next(system, start)
	system.processes = append(system.processes, process(12))
	_, _, _ = live.Next(system, start.Add(time.Second))
	calls := len(system.asked)

	_, _, _ = live.Next(system, start.Add(2*time.Second))

	if len(system.asked) != calls {
		t.Errorf("asked again: %v", system.asked[calls:])
	}
}

func TestLiveRereadsAllWorkingDirectoriesEveryFewSeconds(t *testing.T) {
	system := &fakeSystem{processes: []proc.Info{process(10), process(11)}}
	live := NewLive()
	start := time.Unix(0, 0)
	_, _, _ = live.Next(system, start)

	_, _, _ = live.Next(system, start.Add(cwdsFullEvery))

	last := system.asked[len(system.asked)-1]
	if len(last) != 2 {
		t.Errorf("asked for %v, want both processes", last)
	}
}

func TestLiveReadsPortsOnlyWithTheFullRead(t *testing.T) {
	system := &countingPorts{fakeSystem: fakeSystem{processes: []proc.Info{process(10)}}}
	live := NewLive()
	start := time.Unix(0, 0)

	for second := range 6 {
		_, _, _ = live.Next(system, start.Add(time.Duration(second)*time.Second))
	}

	if system.portReads != 2 {
		t.Errorf("read ports %d times in 6 seconds, want 2", system.portReads)
	}
}

type countingPorts struct {
	fakeSystem
	portReads int
}

func (c *countingPorts) ReadListeningPorts([]proc.Info) map[int][]int {
	c.portReads++
	return map[int][]int{}
}
