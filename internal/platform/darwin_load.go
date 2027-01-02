package platform

import (
	"math"
	"time"
)

// macOS has no direct "threads that want a core right now" figure, only the load average.
// Every 5 seconds the kernel folds a live count of runnable threads into the 1-minute average:
//
//	load = load * decay + runnable * (1 - decay)
//
// Solving that for `runnable` between two readings gives the live count back.
// The average itself needs about a minute to follow a change, in both directions
const loadUpdateSec = 5

var loadDecay = math.Exp(-loadUpdateSec / 60.0)

const (
	// More than one kernel update may fit into a longer gap between readings, and then the formula no longer holds
	maxLoadGap = 4 * time.Second
	// A load that stopped changing is steady, and a steady average equals the live count
	steadyLoad = 7500 * time.Millisecond
)

func RunnableFromLoad(previousLoad, load float64) float64 {
	return math.Max(0, (load-previousLoad*loadDecay)/(1-loadDecay))
}

// RunQueueEstimator takes the 1-minute load average about once a second and returns the runnable thread count.
// Until two readings differ there is only the average, which can still be high from a load that already ended,
// so it answers false instead of passing that on as the live count
type RunQueueEstimator struct {
	primed    bool
	load      float64
	at        time.Time
	changedAt time.Time
	estimate  int
	known     bool
}

func (e *RunQueueEstimator) Estimate(load float64, now time.Time) (int, bool) {
	if !e.primed || now.Sub(e.at) > maxLoadGap {
		*e = RunQueueEstimator{primed: true, load: load, at: now, changedAt: now}
		return 0, false
	}

	changed := load != e.load
	if changed {
		e.estimate, e.known = int(math.Round(RunnableFromLoad(e.load, load))), true
		e.changedAt = now
	}
	if !changed && now.Sub(e.changedAt) > steadyLoad {
		e.estimate, e.known = int(math.Round(load)), true
	}
	e.load, e.at = load, now
	return e.estimate, e.known
}
