import fs from 'node:fs/promises'
import os from 'node:os'
import { setTimeout as sleep } from 'node:timers/promises'
import { useEffect, useState } from 'react'

import { cpuRates, memoryRates } from '../flow'
import type { CoreTimes, CpuRates, MemoryRates } from '../flow'
import { currentPlatform } from '../platform'
import type { MemoryUsage } from '../platform/types'

const POLL_MS = 1000
// Seconds of history in the "waiting" sparklines
export const HISTORY_LENGTH = 30

export type Monitor = {
  cpu: CpuRates | null
  // Threads above the core count, which have to wait for one
  waitingForCore: number
  memory: MemoryUsage | null
  flows: MemoryRates | null
  // Free space on the volume swap grows into; null when it can't be read
  diskFreeBytes: number | null
  coreWaitHistory: number[]
  diskWaitHistory: number[]
}

const EMPTY: Monitor = { cpu: null, waitingForCore: 0, memory: null, flows: null, diskFreeBytes: null, coreWaitHistory: [], diskWaitHistory: [] }

const readCoreTimes = (): CoreTimes[] => os.cpus().map(cpu => cpu.times)

// Space available to regular users, the same figure `df` shows
const readDiskFree = (volume: string) => fs.statfs(volume).then(stats => stats.bavail * stats.bsize, () => null)

const remember = (history: number[], value: number) => [...history, value].slice(-HISTORY_LENGTH)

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
      if (!control.stopped) {
        setMonitor(state => ({ ...state, memory: previous.memory, diskFreeBytes: firstDiskFree }))
      }

      while (!control.stopped) {
        await sleep(POLL_MS)
        const [memory, runQueue, diskFreeBytes] = await Promise.all([
          platform.readMemoryUsage().catch(() => null),
          platform.readRunQueue().catch(() => 0),
          readDiskFree(platform.swapVolume),
        ])
        const current = { at: Date.now(), cores: readCoreTimes(), memory }
        const flows = previous.memory?.counters && memory?.counters
          ? memoryRates(previous.memory.counters, memory.counters, current.at - previous.at)
          : null
        const cpu = cpuRates(previous.cores, current.cores)
        const waitingForCore = Math.max(0, runQueue - cores)
        previous = current

        if (!control.stopped) {
          setMonitor(state => ({
            cpu,
            waitingForCore,
            memory,
            flows,
            diskFreeBytes,
            coreWaitHistory: remember(state.coreWaitHistory, waitingForCore),
            diskWaitHistory: remember(state.diskWaitHistory, flows?.swappingIn ?? 0),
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
