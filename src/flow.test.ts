import { describe, expect, it } from 'vitest'

import { assess, coreWaitLevel, cpuRates, gaugeCells, levelOf, memoryRates, queue, recentAverage, sparkline, stream, sustainedQueue, swapRoom, waitingThreads } from './flow'
import type { AssessmentInput, CoreTimes } from './flow'

const MIB = 1024 ** 2
const GIB = 1024 ** 3

const core = (times: Partial<CoreTimes>): CoreTimes => ({ user: 0, nice: 0, sys: 0, idle: 0, irq: 0, ...times })

// A calm 8-core Mac with plenty of disk
const calm = (overrides: Partial<AssessmentInput> = {}): AssessmentInput => ({
  waitingForCore: 0,
  cores: 8,
  swappingIn: 0,
  pressure: 'normal',
  swap: { usedBytes: 2 * GIB, totalBytes: null },
  diskFreeBytes: 100 * GIB,
  ...overrides,
})

describe('levelOf', () => {
  const thresholds = { busy: 10, heavy: 60 }

  it.each([
    [0, 'quiet'],
    [9.9, 'quiet'],
    [10, 'busy'],
    [59, 'busy'],
    [60, 'heavy'],
  ])('reads %d as %s', (value, level) => {
    expect(levelOf(value, thresholds)).toBe(level)
  })
})

describe('coreWaitLevel', () => {
  it('is quiet when nothing waits', () => {
    expect(coreWaitLevel(0, 8)).toBe('quiet')
  })

  it('is busy from one waiting thread', () => {
    expect(coreWaitLevel(1, 8)).toBe('busy')
  })

  it('is heavy when half the cores worth of threads wait', () => {
    expect(coreWaitLevel(4, 8)).toBe('heavy')
  })

  it('needs at least two waiting threads to be heavy on a single core', () => {
    expect(coreWaitLevel(1, 1)).toBe('busy')
  })
})

describe('waitingThreads', () => {
  it.each([
    [0, 'nothing waits'],
    [1, '1 thread waits'],
    [2, '2 threads wait'],
    [19, '19 threads wait'],
  ])('describes %d waiting threads as "%s"', (waiting, text) => {
    expect(waitingThreads(waiting)).toBe(text)
  })
})

describe('sustainedQueue', () => {
  it('ignores a single spike', () => {
    expect(sustainedQueue([5, 5, 23, 5, 5, 5])).toBe(5)
  })

  it('reports a line that lasted through every reading', () => {
    expect(sustainedQueue([27, 25, 31, 38, 29, 42])).toBe(25)
  })

  it('clears on the first calm reading', () => {
    expect(sustainedQueue([42, 42, 42, 42, 42, 4])).toBe(4)
  })

  it('reads no readings as an empty queue', () => {
    expect(sustainedQueue([])).toBe(0)
  })
})

describe('recentAverage', () => {
  const samples = [100, 0, 0, 0, 0, 10]

  it('averages only the most recent samples', () => {
    expect(recentAverage(samples, 5)).toBe(2)
  })

  it('averages what there is when history is shorter', () => {
    expect(recentAverage(samples.slice(0, 2), 5)).toBe(50)
  })

  it('is zero without samples', () => {
    expect(recentAverage([], 5)).toBe(0)
  })
})

describe('swapRoom', () => {
  it('measures growing swap against the disk space it can still take', () => {
    const room = swapRoom({ usedBytes: 10 * GIB, totalBytes: null }, 30 * GIB)

    expect(room).toEqual({ share: 0.25, level: 'quiet', growable: true })
  })

  it('warns when the disk leaves growing swap little room', () => {
    expect(swapRoom({ usedBytes: 10 * GIB, totalBytes: null }, 9 * GIB).level).toBe('busy')
  })

  it('is at its worst when the disk is nearly full', () => {
    expect(swapRoom({ usedBytes: 10 * GIB, totalBytes: null }, 2 * GIB).level).toBe('heavy')
  })

  it('stays quiet for growing swap when free disk space is unknown', () => {
    expect(swapRoom({ usedBytes: 10 * GIB, totalBytes: null }, null)).toEqual({ share: 0, level: 'quiet', growable: true })
  })

  it('measures fixed swap against its own size, whatever the disk has free', () => {
    const room = swapRoom({ usedBytes: 1 * GIB, totalBytes: 2 * GIB }, 1 * GIB)

    expect(room).toEqual({ share: 0.5, level: 'quiet', growable: false })
  })

  it('warns when fixed swap is 90% full', () => {
    expect(swapRoom({ usedBytes: 9 * GIB, totalBytes: 10 * GIB }, null).level).toBe('busy')
  })

  it('draws an empty gauge when swap is off', () => {
    expect(swapRoom({ usedBytes: 0, totalBytes: 0 }, 50 * GIB)).toEqual({ share: 0, level: 'quiet', growable: false })
  })

  it('draws an empty gauge when swap is unknown', () => {
    expect(swapRoom(null, 50 * GIB).share).toBe(0)
  })
})

describe('assess', () => {
  it('reports a calm machine as running fine', () => {
    expect(assess(calm())).toMatchObject({ cpu: 'quiet', memory: 'quiet', verdict: { level: 'quiet', text: 'Running fine: nothing waits' } })
  })

  it('calls the machine tight when a few threads wait for a core', () => {
    expect(assess(calm({ waitingForCore: 2 })).verdict).toEqual({ level: 'busy', text: 'Tight: 2 threads wait for a core' })
  })

  it('calls the machine slow when many threads wait for a core', () => {
    expect(assess(calm({ waitingForCore: 19 }))).toMatchObject({ cpu: 'heavy', verdict: { level: 'heavy', text: 'Slow: 19 threads wait for a core' } })
  })

  it('calls the machine slow when apps read a lot back from disk', () => {
    expect(assess(calm({ swappingIn: 12 * MIB }))).toMatchObject({ memory: 'heavy', verdict: { text: 'Slow: apps wait for disk' } })
  })

  it('reports light reading from disk as tight', () => {
    expect(assess(calm({ swappingIn: 2 * MIB })).verdict.text).toBe('Tight: some apps wait for disk')
  })

  it('passes on the system warning when nothing is read from disk', () => {
    expect(assess(calm({ pressure: 'warning' }))).toMatchObject({ memory: 'busy', verdict: { text: 'Tight: memory is running low' } })
  })

  it('prefers critical pressure over light reading from disk', () => {
    expect(assess(calm({ pressure: 'critical', swappingIn: 2 * MIB })).verdict.text).toBe('Slow: memory is full')
  })

  it('names reading from disk when it is as severe as the pressure', () => {
    expect(assess(calm({ pressure: 'critical', swappingIn: 12 * MIB })).verdict.text).toBe('Slow: apps wait for disk')
  })

  it('works without a pressure verdict, as on Linux', () => {
    expect(assess(calm({ pressure: null })).verdict.level).toBe('quiet')
  })

  it('warns about a disk too full for swap to grow', () => {
    expect(assess(calm({ diskFreeBytes: 2 * GIB })).verdict.text).toBe('Slow: disk is full, swap cannot grow')
  })

  it('describes each resource for the line under its gauge', () => {
    expect(assess(calm({ pressure: 'warning', diskFreeBytes: 5 * GIB }))).toMatchObject({ memoryStatus: 'memory is running low', swapStatus: 'disk is almost full' })
  })

  it('has calm words for memory and none for swap when both are fine', () => {
    expect(assess(calm())).toMatchObject({ memoryStatus: 'nothing waits', swapStatus: '' })
  })

  it('warns about fixed swap filling up', () => {
    expect(assess(calm({ swap: { usedBytes: 9 * GIB, totalBytes: 10 * GIB } })).verdict.text).toBe('Tight: swap is almost full')
  })

  it('lists every issue, worst first, under the worst level', () => {
    const { verdict } = assess(calm({ waitingForCore: 1, swappingIn: 12 * MIB, diskFreeBytes: 5 * GIB }))

    expect(verdict).toEqual({ level: 'heavy', text: 'Slow: apps wait for disk · 1 thread waits for a core · disk is almost full' })
  })
})

describe('cpuRates', () => {
  it('splits each core into apps and system', () => {
    const before = [core({})]
    const after = [core({ user: 300, nice: 100, sys: 150, irq: 50, idle: 400 })]

    expect(cpuRates(before, after)).toEqual({ cores: [expect.closeTo(0.6)], apps: expect.closeTo(0.4), system: expect.closeTo(0.2) })
  })

  it('averages the machine shares over all cores', () => {
    const before = [core({}), core({})]
    const after = [core({ user: 100 }), core({ idle: 100 })]

    expect(cpuRates(before, after)).toMatchObject({ cores: [1, 0], apps: 0.5, system: 0 })
  })

  it('reads a core with no elapsed time as idle', () => {
    expect(cpuRates([core({ user: 5 })], [core({ user: 5 })])).toEqual({ cores: [0], apps: 0, system: 0 })
  })

  it('skips cores that appeared between samples', () => {
    expect(cpuRates([], [core({ user: 100 })])).toEqual({ cores: [], apps: 0, system: 0 })
  })
})

describe('memoryRates', () => {
  it('turns counter deltas into bytes per second', () => {
    const before = { swapIns: 0, swapOuts: 1000 }
    const after = { swapIns: 500, swapOuts: 3000 }

    expect(memoryRates(before, after, 2000)).toEqual({ swappingOut: 1000, swappingIn: 250 })
  })

  it('reads a counter that went down, after a reboot, as zero', () => {
    expect(memoryRates({ swapIns: 0, swapOuts: 900 }, { swapIns: 0, swapOuts: 100 }, 1000)?.swappingOut).toBe(0)
  })

  it('returns nothing without elapsed time', () => {
    expect(memoryRates({ swapIns: 0, swapOuts: 0 }, { swapIns: 0, swapOuts: 0 }, 0)).toBeNull()
  })
})

describe('gaugeCells', () => {
  it('gives each segment its share of the width', () => {
    expect(gaugeCells([0.5, 0.25], 20)).toEqual([10, 5])
  })

  it('keeps the total right when both segments round up', () => {
    // 0.375 and 0.375 of 4 cells are 1.5 each: rounding both would draw 4 cells for 3 cells of data
    expect(gaugeCells([0.375, 0.375], 4)).toEqual([2, 1])
  })

  it('never draws past the end of the gauge', () => {
    expect(gaugeCells([0.9, 0.5], 10)).toEqual([9, 1])
  })

  it('draws nothing for an empty gauge', () => {
    expect(gaugeCells([0, 0], 10)).toEqual([0, 0])
  })
})

describe('sparkline', () => {
  it('draws the lowest block for zero and the highest for max', () => {
    expect(sparkline([0, 50, 100], 100)).toBe('▁▅█')
  })

  it('caps values above max', () => {
    expect(sparkline([500], 100)).toBe('█')
  })

  it('draws a flat line when max is zero', () => {
    expect(sparkline([3, 4], 0)).toBe('▁▁')
  })
})

describe('stream', () => {
  it('is an empty pipe with an arrowhead when the flow is quiet', () => {
    expect(stream(6, 'right', 'quiet', 3)).toBe('─────▶')
  })

  it('puts a dot every four cells when busy', () => {
    expect(stream(9, 'right', 'busy', 0)).toBe('•───•───▶')
  })

  it('moves busy dots one cell every second frame', () => {
    expect([1, 2].map(frame => stream(9, 'right', 'busy', frame))).toEqual(['•───•───▶', '─•───•──▶'])
  })

  it('points and moves the other way for a backward flow', () => {
    expect(stream(9, 'left', 'busy', 2)).toBe('◀───•───•')
  })

  it('packs heavy dots closer and moves them one cell every frame', () => {
    expect([0, 1].map(frame => stream(7, 'right', 'heavy', frame))).toEqual(['•──•──▶', '─•──•─▶'])
  })
})

describe('queue', () => {
  it('draws one dot per waiting thread, lined up at the door', () => {
    expect(queue(3, 5)).toBe('  ●●●')
  })

  it('fills the room when more threads wait than fit', () => {
    expect(queue(22, 5)).toBe('●●●●●')
  })

  it('is empty when nothing waits', () => {
    expect(queue(0, 5)).toBe('     ')
  })
})
