import type { MemoryCounters } from './platform/types'

// Node's os.cpus() times, in ms since boot
export type CoreTimes = { user: number, nice: number, sys: number, idle: number, irq: number }

export type CpuRates = {
  // Busy share of each core, 0 to 1
  cores: number[]
  // Shares of the whole machine, 0 to 1
  apps: number
  system: number
}

export type MemoryRates = {
  // Bytes per second; the compressor rates are null where there is no compressor (Linux)
  compressing: number | null
  decompressing: number | null
  swappingOut: number
  swappingIn: number
}

export type Level = 'quiet' | 'busy' | 'heavy'

const MIB = 1024 * 1024

// Starting points from watching a 16G M1 Pro; adjust when they misjudge real machines
export const FLOW_THRESHOLDS = {
  // Share of the whole machine
  cpu: { busy: 0.1, heavy: 0.6 },
  // Compression runs at memory speed: 200-350 MB/s on that Mac while nothing felt slow
  compressor: { busy: 32 * MIB, heavy: 512 * MIB },
  // Swap goes through the disk, so even a few MB/s back in means apps wait
  swap: { busy: 1 * MIB, heavy: 10 * MIB },
}

export const levelOf = (value: number, thresholds: { busy: number, heavy: number }): Level => {
  if (value >= thresholds.heavy) {
    return 'heavy'
  }
  if (value >= thresholds.busy) {
    return 'busy'
  }
  return 'quiet'
}

// Any thread above the core count waits; half the cores' worth of waiting threads is a long line
export const coreWaitLevel = (waiting: number, cores: number): Level =>
  levelOf(waiting, { busy: 1, heavy: Math.max(2, cores / 2) })

export const WAIT_WORDS: Record<Level, string> = {
  quiet: 'nothing waits',
  busy: 'some apps wait',
  heavy: 'apps wait a lot',
}

const coreRates = (before: CoreTimes, after: CoreTimes) => {
  const user = after.user - before.user + after.nice - before.nice
  const system = after.sys - before.sys + after.irq - before.irq
  const total = user + system + after.idle - before.idle
  return total > 0 ? { user: user / total, system: system / total } : { user: 0, system: 0 }
}

export const cpuRates = (before: CoreTimes[], after: CoreTimes[]): CpuRates => {
  const perCore = after.flatMap((times, index) => {
    const previous = before[index]
    return previous ? [coreRates(previous, times)] : []
  })
  const average = (values: number[]) => (values.length > 0 ? values.reduce((sum, value) => sum + value, 0) / values.length : 0)
  return {
    cores: perCore.map(core => core.user + core.system),
    apps: average(perCore.map(core => core.user)),
    system: average(perCore.map(core => core.system)),
  }
}

// Counters reset on reboot and never shrink otherwise, so a negative delta reads as zero
const perSecond = (before: number, after: number, elapsedMs: number) => Math.max(0, after - before) / (elapsedMs / 1000)

const optionalPerSecond = (before: number | null, after: number | null, elapsedMs: number) =>
  before === null || after === null ? null : perSecond(before, after, elapsedMs)

export const memoryRates = (before: MemoryCounters, after: MemoryCounters, elapsedMs: number): MemoryRates | null => {
  if (elapsedMs <= 0) {
    return null
  }
  return {
    compressing: optionalPerSecond(before.compressions, after.compressions, elapsedMs),
    decompressing: optionalPerSecond(before.decompressions, after.decompressions, elapsedMs),
    swappingOut: perSecond(before.swapOuts, after.swapOuts, elapsedMs),
    swappingIn: perSecond(before.swapIns, after.swapIns, elapsedMs),
  }
}

const BLOCKS = '▁▂▃▄▅▆▇█'

// One block per value, scaled against `max`; values above it draw as a full block
export const sparkline = (values: number[], max: number): string =>
  values.map((value) => {
    const share = max > 0 ? Math.min(1, Math.max(0, value / max)) : 0
    return BLOCKS[Math.round(share * (BLOCKS.length - 1))]
  }).join('')

// Cells per frame. Above one cell a frame the marks would skip and could even look like they move backwards
const ARROW_SPEED: Record<Level, number> = { quiet: 0, busy: 0.5, heavy: 1 }
const ARROW_GAP: Record<Level, number> = { quiet: 1, busy: 4, heavy: 3 }

// Marks travel along the line, faster and closer together as the flow grows; a quiet flow is a plain line
export const arrow = (length: number, direction: 'right' | 'left', level: Level, frame: number): string => {
  if (level === 'quiet') {
    return '─'.repeat(length)
  }
  const gap = ARROW_GAP[level]
  const head = direction === 'right' ? '▶' : '◀'
  const shift = Math.floor(frame * ARROW_SPEED[level]) * (direction === 'right' ? 1 : -1)
  return Array.from({ length }, (_, index) => ((((index - shift) % gap) + gap) % gap === 0 ? head : '━')).join('')
}
