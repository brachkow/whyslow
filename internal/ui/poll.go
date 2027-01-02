package ui

import (
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/shirou/gopsutil/v4/cpu"

	"github.com/brachkow/whyslow/internal/flow"
	"github.com/brachkow/whyslow/internal/platform"
)

const (
	pollEvery = time.Second
	frameTime = 150 * time.Millisecond
	// Seconds of swap-ins kept for the verdict, so its wording does not flip every second
	recentSec = 5
	// A run queue has to stay high this many seconds before threads count as waiting.
	// On macOS a fresh figure arrives every 5 seconds, so this spans two of them
	sustainSec = 6
)

// One reading of everything the monitor shows
type sample struct {
	at            time.Time
	cores         []flow.CoreTimes
	memory        platform.MemoryUsage
	runQueue      int
	runQueueKnown bool
	diskFree      int64
	diskFreeKnown bool
}

func readCoreTimes() []flow.CoreTimes {
	times, _ := cpu.Times(true)
	cores := make([]flow.CoreTimes, 0, len(times))
	for _, core := range times {
		cores = append(cores, flow.CoreTimes{User: core.User, Nice: core.Nice, Sys: core.System, Idle: core.Idle, Irq: core.Irq})
	}
	return cores
}

func readSample(system platform.Platform) sample {
	reading := sample{}
	var wait sync.WaitGroup
	wait.Go(func() { reading.memory = system.ReadMemoryUsage() })
	wait.Go(func() { reading.runQueue, reading.runQueueKnown = system.ReadRunQueue() })
	wait.Go(func() { reading.diskFree, reading.diskFreeKnown = platform.DiskFree(system.SwapVolume()) })
	wait.Wait()
	reading.at, reading.cores = time.Now(), readCoreTimes()
	return reading
}

// The first reading has nothing to compare with; it also primes platforms that derive the run queue from the change between two readings
type primeMsg sample

type sampleMsg sample

type frameMsg struct{}

func prime(system platform.Platform) tea.Cmd {
	return func() tea.Msg { return primeMsg(readSample(system)) }
}

func poll(system platform.Platform) tea.Cmd {
	return func() tea.Msg {
		time.Sleep(pollEvery)
		return sampleMsg(readSample(system))
	}
}

func nextFrame() tea.Cmd {
	return tea.Tick(frameTime, func(time.Time) tea.Msg { return frameMsg{} })
}

// Turns the newest reading into what the monitor shows, compared with the reading before it
func (m *Model) applySample(current sample) {
	previous := m.previous
	m.previous = current

	var flows *flow.MemoryRates
	if previous.memory.Counters != nil && current.memory.Counters != nil {
		if rates, ok := flow.RatesOfMemory(*previous.memory.Counters, *current.memory.Counters, current.at.Sub(previous.at).Seconds()); ok {
			flows = &rates
		}
	}
	rates := flow.RatesOfCPU(previous.cores, current.cores)

	// Without a reading there is nothing to judge, and old readings no longer describe the present
	m.recentQueues = append(m.recentQueues, current.runQueue)
	m.recentQueues = m.recentQueues[max(0, len(m.recentQueues)-sustainSec):]
	if !current.runQueueKnown {
		m.recentQueues = nil
	}
	swappingIn := 0.0
	if flows != nil {
		swappingIn = flows.SwappingIn
	}
	recentSwapIns := append(m.monitor.recentSwapIns, swappingIn)

	m.monitor = monitorState{
		cpu:            &rates,
		waitingForCore: flow.WaitingForCore(flow.SustainedQueue(m.recentQueues), m.cores, rates.Apps+rates.System),
		memory:         &current.memory,
		flows:          flows,
		diskFree:       current.diskFree,
		diskFreeKnown:  current.diskFreeKnown,
		recentSwapIns:  recentSwapIns[max(0, len(recentSwapIns)-recentSec):],
	}
}

func (m *Model) assessment() flow.Assessment {
	input := flow.AssessmentInput{
		WaitingForCore: m.monitor.waitingForCore,
		Cores:          m.cores,
		SwappingIn:     flow.RecentAverage(m.monitor.recentSwapIns, recentSec),
		DiskFreeBytes:  m.monitor.diskFree,
		DiskFreeKnown:  m.monitor.diskFreeKnown,
	}
	if m.monitor.memory != nil {
		input.Pressure = m.monitor.memory.Pressure
		input.Swap = m.monitor.memory.Swap
	}
	return flow.Assess(input)
}
