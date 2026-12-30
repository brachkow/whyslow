package snapshot

import (
	"maps"
	"sync"
	"time"

	"github.com/brachkow/whyslow/internal/analyze"
	"github.com/brachkow/whyslow/internal/platform"
	"github.com/brachkow/whyslow/internal/proc"
)

// Working directories and listening ports change rarely, so live mode reads them all only this often.
// In between it reads working directories only for processes that appeared since the last call,
// and a new server's port shows up within this time
const cwdsFullEvery = 5 * time.Second

// Live takes snapshots for live mode. It keeps the CPU tracker between calls, so each call needs one process
// sample, and CPU covers the time since the previous call. The caller makes a call per tick of the monitor,
// which puts the list on the same second as the CPU box
type Live struct {
	tracker *analyze.Tracker
	primed  bool
	cwds    map[int]string
	ports   map[int][]int
	cwdsAt  time.Time
	// Processes already asked for, also those without an answer, such as other users' processes
	asked map[int]bool
}

func NewLive() *Live {
	return &Live{tracker: analyze.NewTracker(analyze.DefaultThresholds), cwds: map[int]string{}, asked: map[int]bool{}}
}

// Next answers false on the first call: CPU needs a second sample to compare with
func (l *Live) Next(system platform.Platform, now time.Time) (Snapshot, bool, error) {
	processes, err := sample(system, l.tracker)
	if err != nil {
		return Snapshot{}, false, err
	}
	infos := infosOf(processes)
	l.update(system, infos, now)
	if !l.primed {
		l.primed = true
		return Snapshot{}, false, nil
	}
	services := system.ReadServices(infos, true)
	return build(system, processes, maps.Clone(l.cwds), maps.Clone(l.ports), services), true, nil
}

func (l *Live) update(system platform.Platform, infos []proc.Info, now time.Time) {
	alive := make(map[int]bool, len(infos))
	for _, info := range infos {
		alive[info.PID] = true
	}
	if now.Sub(l.cwdsAt) >= cwdsFullEvery {
		var wait sync.WaitGroup
		wait.Go(func() { l.ports = system.ReadListeningPorts(infos) })
		l.cwds = system.ReadCwds(infos)
		wait.Wait()
		l.cwdsAt = now
		l.asked = alive
		return
	}
	maps.DeleteFunc(l.ports, func(pid int, _ []int) bool { return !alive[pid] })

	var appeared []proc.Info
	for _, info := range infos {
		if !l.asked[info.PID] {
			appeared = append(appeared, info)
			l.asked[info.PID] = true
		}
	}
	maps.DeleteFunc(l.cwds, func(pid int, _ string) bool { return !alive[pid] })
	maps.DeleteFunc(l.asked, func(pid int, _ bool) bool { return !alive[pid] })
	if len(appeared) > 0 {
		maps.Copy(l.cwds, system.ReadCwds(appeared))
	}
}
