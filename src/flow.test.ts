import { describe, expect, it } from 'vitest'

import { arrow, coreWaitLevel, cpuRates, levelOf, memoryRates, sparkline } from './flow'
import type { CoreTimes } from './flow'
import type { MemoryCounters } from './platform/types'

const core = (times: Partial<CoreTimes>): CoreTimes => ({ user: 0, nice: 0, sys: 0, idle: 0, irq: 0, ...times })

const counters = (values: Partial<MemoryCounters>): MemoryCounters => ({
  compressedBytes: 0,
  compressions: 0,
  decompressions: 0,
  swapIns: 0,
  swapOuts: 0,
  ...values,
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
    const before = counters({ compressions: 1000, swapIns: 0 })
    const after = counters({ compressions: 3000, swapIns: 500 })

    expect(memoryRates(before, after, 2000)).toEqual({ compressing: 1000, decompressing: 0, swappingOut: 0, swappingIn: 250 })
  })

  it('keeps the compressor rates empty without a compressor', () => {
    const linux = counters({ compressedBytes: null, compressions: null, decompressions: null })

    expect(memoryRates(linux, linux, 1000)).toMatchObject({ compressing: null, decompressing: null })
  })

  it('reads a counter that went down, after a reboot, as zero', () => {
    expect(memoryRates(counters({ swapOuts: 900 }), counters({ swapOuts: 100 }), 1000)?.swappingOut).toBe(0)
  })

  it('returns nothing without elapsed time', () => {
    expect(memoryRates(counters({}), counters({}), 0)).toBeNull()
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

describe('arrow', () => {
  it('is a plain line when the flow is quiet', () => {
    expect(arrow(5, 'right', 'quiet', 3)).toBe('─────')
  })

  it('puts a mark every four cells when busy', () => {
    expect(arrow(8, 'right', 'busy', 0)).toBe('▶━━━▶━━━')
  })

  it('moves busy marks one cell every second frame', () => {
    expect([1, 2].map(frame => arrow(8, 'right', 'busy', frame))).toEqual(['▶━━━▶━━━', '━▶━━━▶━━'])
  })

  it('moves marks to the left for a backward flow', () => {
    expect(arrow(8, 'left', 'busy', 2)).toBe('━━━◀━━━◀')
  })

  it('packs heavy marks closer and moves them one cell every frame', () => {
    expect([0, 1].map(frame => arrow(6, 'right', 'heavy', frame))).toEqual(['▶━━▶━━', '━▶━━▶━'])
  })
})
