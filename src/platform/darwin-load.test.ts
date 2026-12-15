import { describe, expect, it } from 'vitest'

import { createRunQueueEstimator, runnableFromLoad } from './darwin-load'

describe('runnableFromLoad', () => {
  // Readings taken on an M1 Pro right after 16 busy processes started
  it('recovers the live thread count from two load readings', () => {
    expect(runnableFromLoad(8.44, 9.92)).toBeCloseTo(27, 0)
  })

  // The same machine right after they stopped, while the average was still above 16
  it('follows a drop while the average is still high', () => {
    expect(runnableFromLoad(17.98, 16.86)).toBeCloseTo(4, 0)
  })

  it('never goes below zero', () => {
    expect(runnableFromLoad(10, 1)).toBe(0)
  })
})

describe('createRunQueueEstimator', () => {
  it('has no answer from the first reading, which may still reflect a load that ended', () => {
    const estimate = createRunQueueEstimator()

    expect(estimate(23.49, 0)).toBeNull()
  })

  it('still has no answer while the average has not changed yet', () => {
    const estimate = createRunQueueEstimator()
    estimate(8.44, 0)

    expect(estimate(8.44, 1000)).toBeNull()
  })

  it('switches to the live count once the average changes', () => {
    const estimate = createRunQueueEstimator()
    estimate(8.44, 0)

    expect(estimate(9.92, 1000)).toBe(27)
  })

  it('keeps the live count between kernel updates', () => {
    const estimate = createRunQueueEstimator()
    estimate(8.44, 0)
    estimate(9.92, 1000)

    expect(estimate(9.92, 2000)).toBe(27)
  })

  it('reads an average that stopped changing as the live count', () => {
    const estimate = createRunQueueEstimator()
    estimate(2, 0)
    estimate(3, 1000)
    const readings = [3000, 5000, 7000, 9000].map(now => estimate(3, now))

    expect(readings.at(-1)).toBe(3)
  })

  it('starts over after a gap that could hide several kernel updates', () => {
    const estimate = createRunQueueEstimator()
    estimate(8.44, 0)

    expect(estimate(12, 30_000)).toBeNull()
  })
})
