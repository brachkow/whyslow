import type { ProcessInfo } from '../types'

// What the OS service manager (launchd, systemd) knows about a process
export type ServiceInfo = {
  label: string
  // app: a desktop app launch (systemd app-*.scope, launchd application.*)
  kind: 'agent' | 'daemon' | 'app'
  // Shipped with the OS rather than installed by the user
  system: boolean
  why: string
  location: string | null
  // Display name of a desktop app, from its .desktop file
  appName?: string
}

export type AppInfo = {
  key: string
  name: string
  why: string | null
  location: string | null
}

export type SystemGroup = {
  key: string
  title: string
  why: string
}

// Pure classification rules, so origins can be computed and tested without the OS
export type PlatformRules = {
  adopterName: string
  appOf: (process: ProcessInfo, service: ServiceInfo | undefined) => AppInfo | null
  systemGroupOf: (process: ProcessInfo, service: ServiceInfo | undefined) => SystemGroup | null
}

export type SwapUsage = {
  usedBytes: number
  // null where swap files grow on demand (macOS), so there is no limit to compare against
  totalBytes: number | null
}

// Totals since boot in bytes, so two reads a second apart give a rate
export type MemoryCounters = {
  swapIns: number
  swapOuts: number
}

// The system's own verdict on how hard it works to fit everything into memory
export type MemoryPressure = 'normal' | 'warning' | 'critical'

export type MemoryUsage = {
  usedBytes: number | null
  totalBytes: number
  // RAM taken by compressed memory, part of `usedBytes`; null without a compressor (Linux)
  compressedBytes: number | null
  // null when the platform could not report it
  swap: SwapUsage | null
  counters: MemoryCounters | null
  // null where the system gives no such verdict (Linux)
  pressure: MemoryPressure | null
}

export type Platform = {
  rules: PlatformRules
  readProcesses: () => Promise<ProcessInfo[]>
  // `detailed` also resolves definitions (plists, unit files), which is slower
  readServices: (processes: ProcessInfo[], options: { detailed: boolean }) => Promise<Map<number, ServiceInfo>>
  // Processes that adopt orphans: pid 1, and per-user service managers on Linux
  adopterPids: (processes: ProcessInfo[]) => Set<number>
  readCwds: (processes: ProcessInfo[]) => Promise<Map<number, string>>
  readListeningPorts: (processes: ProcessInfo[]) => Promise<Map<number, number[]>>
  readMemoryUsage: () => Promise<MemoryUsage>
  // Threads that want a core right now, including those running; null while that is not known yet
  readRunQueue: () => Promise<number | null>
  // Mount point of the volume swap lives on, or shares free space with
  swapVolume: string
}
