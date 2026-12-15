// macOS has no direct "threads that want a core right now" figure, only the load average.
// Every 5 seconds the kernel folds a live count of runnable threads into the 1-minute average:
//   load = load * DECAY + runnable * (1 - DECAY)
// Solving that for `runnable` between two readings gives the live count back.
// The average itself needs about a minute to follow a change, in both directions
const UPDATE_SEC = 5
const DECAY = Math.exp(-UPDATE_SEC / 60)
// More than one kernel update may fit into a longer gap between readings, and then the formula no longer holds
const MAX_GAP_MS = 4000
// A load that stopped changing is steady, and a steady average equals the live count
const STEADY_MS = 7500

export const runnableFromLoad = (previousLoad: number, load: number) =>
  Math.max(0, (load - previousLoad * DECAY) / (1 - DECAY))

// Feed it the 1-minute load average about once a second; it returns the runnable thread count.
// Until two readings differ there is only the average, which can still be high from a load that already ended,
// so it answers null instead of passing that on as the live count
export const createRunQueueEstimator = () => {
  let previous: { load: number, at: number, changedAt: number } | null = null
  let estimate: number | null = null

  return (load: number, now: number): number | null => {
    if (previous === null || now - previous.at > MAX_GAP_MS) {
      previous = { load, at: now, changedAt: now }
      estimate = null
      return estimate
    }

    const changed = load !== previous.load
    if (changed) {
      estimate = Math.round(runnableFromLoad(previous.load, load))
    }
    if (!changed && now - previous.changedAt > STEADY_MS) {
      estimate = Math.round(load)
    }
    previous = { load, at: now, changedAt: changed ? now : previous.changedAt }
    return estimate
  }
}
