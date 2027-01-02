// Package snapshot reads the machine once and returns everything the views show.
package snapshot

import (
	"os"
	"sync"
	"time"

	"github.com/brachkow/whyslow/internal/analyze"
	"github.com/brachkow/whyslow/internal/origin"
	"github.com/brachkow/whyslow/internal/platform"
	"github.com/brachkow/whyslow/internal/proc"
	"github.com/brachkow/whyslow/internal/projects"
)

// CPU is measured as cputime delta between two samples taken this far apart
const sampleGap = time.Second

type Snapshot struct {
	Processes []proc.Analyzed
	Groups    []proc.Group
	Cwds      map[int]string
	Ports     map[int][]int
}

func managedPIDs(services map[int]platform.ServiceInfo) map[int]bool {
	managed := map[int]bool{}
	for pid, service := range services {
		if service.Kind != platform.App {
			managed[pid] = true
		}
	}
	return managed
}

// One sample for the tracker; service definitions are skipped because they are slow
func sample(system platform.Platform, tracker *analyze.Tracker) ([]proc.Analyzed, error) {
	processes, err := system.ReadProcesses()
	if err != nil {
		return nil, err
	}
	services := system.ReadServices(processes, false)
	return tracker.Update(processes, analyze.Context{
		MyUID:       os.Getuid(),
		ManagedPIDs: managedPIDs(services),
		AdopterPIDs: system.AdopterPIDs(processes),
		SelfPID:     os.Getpid(),
		Now:         time.Now(),
	}), nil
}

func infosOf(processes []proc.Analyzed) []proc.Info {
	infos := make([]proc.Info, 0, len(processes))
	for _, process := range processes {
		infos = append(infos, process.Info)
	}
	return infos
}

func group(system platform.Platform, processes []proc.Analyzed) Snapshot {
	infos := infosOf(processes)
	var cwds map[int]string
	var ports map[int][]int
	var services map[int]platform.ServiceInfo
	var wait sync.WaitGroup
	wait.Go(func() { cwds = system.ReadCwds(infos) })
	wait.Go(func() { ports = system.ReadListeningPorts(infos) })
	wait.Go(func() { services = system.ReadServices(infos, true) })
	wait.Wait()
	return build(system, processes, cwds, ports, services)
}

func build(system platform.Platform, processes []proc.Analyzed, cwds map[int]string, ports map[int][]int, services map[int]platform.ServiceInfo) Snapshot {
	infos := infosOf(processes)
	home, _ := os.UserHomeDir()
	groups := origin.BuildGroups(origin.Input{
		Processes:    processes,
		MyUID:        os.Getuid(),
		Home:         home,
		Services:     services,
		AdopterPIDs:  system.AdopterPIDs(infos),
		Cwds:         cwds,
		ProjectRoots: projects.ReadRoots(cwds, home),
		Ports:        ports,
		Rules:        system.Rules(),
	})
	return Snapshot{Processes: processes, Groups: groups, Cwds: cwds, Ports: ports}
}

// Take samples the processes twice, a second apart, and groups the second sample
func Take(system platform.Platform) (Snapshot, error) {
	tracker := analyze.NewTracker(analyze.DefaultThresholds)
	started := time.Now()
	if _, err := sample(system, tracker); err != nil {
		return Snapshot{}, err
	}
	time.Sleep(sampleGap - time.Since(started))

	processes, err := sample(system, tracker)
	if err != nil {
		return Snapshot{}, err
	}
	return group(system, processes), nil
}
