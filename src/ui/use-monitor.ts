import fs from 'node:fs/promises'
import os from 'node:os'
import { setTimeout as sleep } from 'node:timers/promises'
import { useEffect, useState } from 'react'

import { cpuRates, memoryRates, sustainedQueue } from '../flow'
import type { CoreTimes, CpuRates, MemoryRates } from '../flow'
import { currentPlatform } from '../platform'
import type { MemoryUsage } from '../platform/types'

const POLL_MS = 1000
// Seconds of swap-ins kept for the verdict, so its wording does not flip every second
export const RECENT_SEC = 5
// A run queue has to stay high this many seconds before threads count as waiting.
// On macOS a fresh figure arrives every 5 seconds, so this spans two of them
const SUSTAIN_SEC = 6

export type Monitor = {
  cpu: CpuRates | null
  // Threads above the core count, which have to wait for one
  waitingForCore: number
  memory: MemoryUsage | null
  flows: MemoryRates | null
  // Free space on the volume swap grows into; null when it can't be read
  diskFreeBytes: number | null
  // Bytes read back from swap in each of the last few seconds
  recentSwapIns: number[]
}

const EMPTY: Monitor = { cpu: null, waitingForCore: 0, memory: null, flows: null, diskFreeBytes: null, recentSwapIns: [] }

const readCoreTimes = (): CoreTimes[] => os.cpus().map(cpu => cpu.times)

// Space available to regular users, the same figure `df` shows
const readDiskFree = (volume: string) => fs.statfs(volume).then(stats => stats.bavail * stats.bsize, () => null)

// Live CPU and memory figures, separate from the process snapshot, which only refreshes on demand
export const useMonitor = () => {
  const [monitor, setMonitor] = useState<Monitor>(EMPTY)

  useEffect(() => {
    // An object, so the loop sees the cleanup's change
    const control = { stopped: false }

    const run = async () => {
      const platform = currentPlatform()
      const cores = os.availableParallelism()
      let previous = { at: Date.now(), cores: readCoreTimes(), memory: await platform.readMemoryUsage().catch(() => null) }
      const firstDiskFree = await readDiskFree(platform.swapVolume)
      // The first reading only primes platforms that derive the run queue from the change between two readings
      await platform.readRunQueue().catch(() => null)
      let recentQueues: number[] = []
      if (!control.stopped) {
        setMonitor(state => ({ ...state, memory: previous.memory, diskFreeBytes: firstDiskFree }))
      }

      while (!control.stopped) {
        await sleep(POLL_MS)
        const [memory, runQueue, diskFreeBytes] = await Promise.all([
          platform.readMemoryUsage().catch(() => null),
          platform.readRunQueue().catch(() => null),
          readDiskFree(platform.swapVolume),
        ])
        const current = { at: Date.now(), cores: readCoreTimes(), memory }
        const flows = previous.memory?.counters && memory?.counters
          ? memoryRates(previous.memory.counters, memory.counters, current.at - previous.at)
          : null
        const cpu = cpuRates(previous.cores, current.cores)
        // Without a reading there is nothing to judge, and old readings no longer describe the present
        recentQueues = runQueue === null ? [] : [...recentQueues, runQueue].slice(-SUSTAIN_SEC)
        const waitingForCore = Math.max(0, sustainedQueue(recentQueues) - cores)
        const swappingIn = flows?.swappingIn ?? 0
        previous = current

        if (!control.stopped) {
          setMonitor(state => ({
            cpu,
            waitingForCore,
            memory,
            flows,
            diskFreeBytes,
            recentSwapIns: [...state.recentSwapIns, swappingIn].slice(-RECENT_SEC),
          }))
        }
      }
    }

    void run()
    return () => {
      control.stopped = true
    }
  }, [])

  return monitor
}
