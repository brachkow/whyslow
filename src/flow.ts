import type { MemoryCounters, MemoryPressure, SwapUsage } from './platform/types'

// Node's os.cpus() times, in ms since boot
export type CoreTimes = { user: number, nice: number, sys: number, idle: number, irq: number }

export type CpuRates = {
  // Busy share of each core, 0 to 1
  cores: number[]
  // Shares of the whole machine, 0 to 1
  apps: number
  system: number
}

// Bytes per second moving between RAM and swap
export type MemoryRates = {
  swappingOut: number
  swappingIn: number
}

export type Level = 'quiet' | 'busy' | 'heavy'

const MIB = 1024 ** 2
const GIB = 1024 ** 3

// Starting points from watching a 16G M1 Pro; adjust when they misjudge real machines
export const FLOW_THRESHOLDS = {
  // Swap goes through the disk, so even a few MB/s read back means apps wait
  swap: { busy: 1 * MIB, heavy: 10 * MIB },
  // Free disk space below which growing swap files (macOS) run out of room
  diskRoom: { busy: 10 * GIB, heavy: 3 * GIB },
  // Used share of a fixed-size swap (Linux); once it is full the kernel starts killing processes
  swapFull: { busy: 0.9, heavy: 0.98 },
}

const LEVEL_ORDER: Record<Level, number> = { quiet: 0, busy: 1, heavy: 2 }

export const worstLevel = (levels: Level[]): Level =>
  levels.reduce<Level>((worst, level) => (LEVEL_ORDER[level] > LEVEL_ORDER[worst] ? level : worst), 'quiet')

export const levelOf = (value: number, thresholds: { busy: number, heavy: number }): Level => {
  if (value >= thresholds.heavy) {
    return 'heavy'
  }
  if (value >= thresholds.busy) {
    return 'busy'
  }
  return 'quiet'
}

// For figures where less is worse, like free space
const levelBelow = (value: number, thresholds: { busy: number, heavy: number }): Level => {
  if (value < thresholds.heavy) {
    return 'heavy'
  }
  if (value < thresholds.busy) {
    return 'busy'
  }
  return 'quiet'
}

// Any thread above the core count waits; half the cores' worth of waiting threads is a long line
export const coreWaitLevel = (waiting: number, cores: number): Level =>
  levelOf(waiting, { busy: 1, heavy: Math.max(2, cores / 2) })

export const swapInLevel = (bytesPerSecond: number): Level => levelOf(bytesPerSecond, FLOW_THRESHOLDS.swap)

// A live run queue is spiky: one reading can be far above the cores on a calm machine.
// Taking the lowest of the recent readings only reports a line that lasted, and clears on the first calm reading
export const sustainedQueue = (recentReadings: number[]): number =>
  (recentReadings.length > 0 ? Math.min(...recentReadings) : 0)

// The verdict uses a few seconds of swap-ins, so its wording does not flip every second around a threshold
export const recentAverage = (values: number[], count: number): number => {
  const recent = values.slice(-count)
  return recent.length > 0 ? recent.reduce((sum, value) => sum + value, 0) / recent.length : 0
}

export const waitingThreads = (waiting: number): string => {
  if (waiting === 0) {
    return 'nothing waits'
  }
  if (waiting === 1) {
    return '1 thread waits'
  }
  return `${waiting} threads wait`
}

export type SwapRoom = {
  // How full the swap gauge is, 0 to 1
  share: number
  level: Level
  // Swap that grows into free disk space (macOS) instead of having a fixed size (Linux)
  growable: boolean
}

const NO_SWAP: SwapRoom = { share: 0, level: 'quiet', growable: false }

// How close swap is to its limit: free disk space where it grows on demand, its own size where that is fixed
export const swapRoom = (swap: SwapUsage | null, diskFreeBytes: number | null): SwapRoom => {
  if (swap === null || swap.totalBytes === 0) {
    return NO_SWAP
  }
  if (swap.totalBytes !== null) {
    const share = swap.usedBytes / swap.totalBytes
    return { share, level: levelOf(share, FLOW_THRESHOLDS.swapFull), growable: false }
  }
  if (diskFreeBytes === null) {
    return { ...NO_SWAP, growable: true }
  }
  const room = swap.usedBytes + diskFreeBytes
  return { share: room > 0 ? swap.usedBytes / room : 0, level: levelBelow(diskFreeBytes, FLOW_THRESHOLDS.diskRoom), growable: true }
}

type Issue = { level: Level, text: string }

const cpuIssue = (waitingForCore: number, cores: number): Issue | null => {
  const level = coreWaitLevel(waitingForCore, cores)
  return level === 'quiet' ? null : { level, text: `${waitingThreads(waitingForCore)} for a core` }
}

const PRESSURE_LEVELS: Record<MemoryPressure, Level> = { normal: 'quiet', warning: 'busy', critical: 'heavy' }

// Reading back from disk is the concrete symptom, so at the same severity it wins over the system's general verdict
const memoryIssue = (swappingIn: number, pressure: MemoryPressure | null): Issue | null => {
  const reading = swapInLevel(swappingIn)
  const pressed = PRESSURE_LEVELS[pressure ?? 'normal']
  if (reading === 'heavy') {
    return { level: 'heavy', text: 'apps wait for disk' }
  }
  if (pressed === 'heavy') {
    return { level: 'heavy', text: 'memory is full' }
  }
  if (reading === 'busy') {
    return { level: 'busy', text: 'some apps wait for disk' }
  }
  if (pressed === 'busy') {
    return { level: 'busy', text: 'memory is running low' }
  }
  return null
}

const SWAP_ROOM_TEXTS: Record<'growable' | 'fixed', Record<Exclude<Level, 'quiet'>, string>> = {
  growable: { busy: 'disk is almost full', heavy: 'disk is full, swap cannot grow' },
  fixed: { busy: 'swap is almost full', heavy: 'swap is full' },
}

const swapRoomIssue = (room: SwapRoom): Issue | null =>
  room.level === 'quiet' ? null : { level: room.level, text: SWAP_ROOM_TEXTS[room.growable ? 'growable' : 'fixed'][room.level] }

const VERDICT_PREFIXES: Record<Exclude<Level, 'quiet'>, string> = { busy: 'Tight', heavy: 'Slow' }

export type Assessment = {
  cpu: Level
  memory: Level
  // What the memory level means in words, for the line under the memory gauge
  memoryStatus: string
  swap: SwapRoom
  // Empty while swap has room
  swapStatus: string
  // The one-line answer to "is it slow, and why"
  verdict: Issue
}

export type AssessmentInput = {
  waitingForCore: number
  cores: number
  swappingIn: number
  pressure: MemoryPressure | null
  swap: SwapUsage | null
  diskFreeBytes: number | null
}

export const assess = ({ waitingForCore, cores, swappingIn, pressure, swap, diskFreeBytes }: AssessmentInput): Assessment => {
  const room = swapRoom(swap, diskFreeBytes)
  const cpu = cpuIssue(waitingForCore, cores)
  const memory = memoryIssue(swappingIn, pressure)
  const issues = [cpu, memory, swapRoomIssue(room)]
    .filter(issue => issue !== null)
    .toSorted((a, b) => LEVEL_ORDER[b.level] - LEVEL_ORDER[a.level])
  const level = worstLevel(issues.map(issue => issue.level))

  return {
    cpu: cpu?.level ?? 'quiet',
    memory: memory?.level ?? 'quiet',
    memoryStatus: memory?.text ?? 'nothing waits',
    swapStatus: swapRoomIssue(room)?.text ?? '',
    swap: room,
    verdict: level === 'quiet'
      ? { level, text: 'Running fine: nothing waits' }
      : { level, text: `${VERDICT_PREFIXES[level]}: ${issues.map(issue => issue.text).join(' · ')}` },
  }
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

export const memoryRates = (before: MemoryCounters, after: MemoryCounters, elapsedMs: number): MemoryRates | null => {
  if (elapsedMs <= 0) {
    return null
  }
  return {
    swappingOut: perSecond(before.swapOuts, after.swapOuts, elapsedMs),
    swappingIn: perSecond(before.swapIns, after.swapIns, elapsedMs),
  }
}

// Cells each segment of a gauge takes. Rounding the running total keeps the bar's full length right
export const gaugeCells = (shares: number[], width: number): number[] => {
  let total = 0
  let drawn = 0
  return shares.map((share) => {
    total += Math.max(0, share)
    const end = Math.round(Math.min(1, total) * width)
    const cells = end - drawn
    drawn = end
    return cells
  })
}

const BLOCKS = '▁▂▃▄▅▆▇█'

const block = (value: number, max: number) => {
  const share = max > 0 ? Math.min(1, Math.max(0, value / max)) : 0
  return BLOCKS[Math.round(share * (BLOCKS.length - 1))] ?? ''
}

// One block per value, scaled against `max`; values above it draw as a full block
export const sparkline = (values: number[], max: number): string =>
  values.map(value => block(value, max)).join('')

// Cells per frame. Above one cell a frame the dots would skip and could even look like they move backwards
const STREAM_SPEED: Record<Level, number> = { quiet: 0, busy: 0.5, heavy: 1 }
// A gap of 2 moving 1 cell a frame would only flicker, with no visible direction
const STREAM_GAP: Record<Level, number> = { quiet: 1, busy: 4, heavy: 3 }

// A pipe with dots travelling toward its arrowhead, faster and denser as the flow grows; a quiet pipe is empty
export const stream = (length: number, direction: 'right' | 'left', level: Level, frame: number): string => {
  const pipeLength = Math.max(0, length - 1)
  const gap = STREAM_GAP[level]
  const shift = Math.floor(frame * STREAM_SPEED[level]) * (direction === 'right' ? 1 : -1)
  const pipe = Array.from({ length: pipeLength }, (_, index) =>
    (level !== 'quiet' && (((index - shift) % gap) + gap) % gap === 0 ? '•' : '─')).join('')
  return direction === 'right' ? `${pipe}▶` : `◀${pipe}`
}

// Waiting threads as a line of dots at the door, one each, up to the room there is
export const queue = (waiting: number, length: number): string =>
  '●'.repeat(Math.min(Math.max(0, waiting), length)).padStart(length)
