import { Box, Text } from 'ink'
import { useEffect, useState } from 'react'

import { arrow, coreWaitLevel, FLOW_THRESHOLDS, levelOf, sparkline, WAIT_WORDS } from '../flow'
import type { Level } from '../flow'
import { formatMemory } from '../format'
import type { SwapUsage } from '../platform/types'
import { HISTORY_LENGTH } from './use-monitor'
import type { Monitor as MonitorState } from './use-monitor'

export const MONITOR_ROWS = 6

const FRAME_MS = 150
// Grid shared by both sections: section label, headline figure, then the flows.
// Sized so the macOS memory row fits an 80-column terminal
const LABEL_WIDTH = 7
const VALUE_WIDTH = 19
const ARROW_LENGTH = 6
const WIDE_TERMINAL = 86
const NAME_WIDTH = 'system'.length
const LEVEL_WIDTH = Math.max(...(['quiet', 'busy', 'heavy'] satisfies Level[]).map(level => level.length))
// The disk-wait sparkline tops out at twice the "heavy" rate, so a heavy second fills half the bar
const DISK_WAIT_SCALE = FLOW_THRESHOLDS.swap.heavy * 2

// What a zero second looks like in the sparklines
const BASELINE = sparkline([0], 1)

const FLOW_COLORS: Record<Level, string> = { quiet: 'gray', busy: 'green', heavy: 'yellow' }
// Waiting is what users feel as slowness, so only these turn red
const WAIT_COLORS: Record<Level, string> = { quiet: 'green', busy: 'yellow', heavy: 'red' }

const memoryText = (bytes: number) => formatMemory(bytes / 1024)

// macOS grows swap on demand, so only Linux has a total worth showing
const swapLabel = (swap: SwapUsage | null) => {
  if (swap === null) {
    return 'Swap ?'
  }
  if (swap.totalBytes === null) {
    return `Swap ${memoryText(swap.usedBytes)}`
  }
  if (swap.totalBytes === 0) {
    return 'Swap off'
  }
  return `Swap ${memoryText(swap.usedBytes)} of ${memoryText(swap.totalBytes)}`
}

const compressorLevel = (bytesPerSecond: number | null | undefined) => levelOf(bytesPerSecond ?? 0, FLOW_THRESHOLDS.compressor)
const swapLevel = (bytesPerSecond: number | null | undefined) => levelOf(bytesPerSecond ?? 0, FLOW_THRESHOLDS.swap)

type FlowSpec = { direction: 'right' | 'left', level: Level, name?: string }

const Flow = ({ direction, level, name, frame }: FlowSpec & { frame: number }) => (
  <Text>
    {' '}
    {name !== undefined && <Text dimColor>{`${name.padStart(NAME_WIDTH)} `}</Text>}
    <Text color={FLOW_COLORS[level]} dimColor={level === 'quiet'}>
      {`${arrow(ARROW_LENGTH, direction, level, frame)} ${level.padEnd(LEVEL_WIDTH)} `}
    </Text>
  </Text>
)

// Two flows stacked between two places: one on the first line, one on the second
const Link = ({ top, bottom, frame }: { top: FlowSpec, bottom: FlowSpec, frame: number }) => (
  <Box flexDirection="column" flexShrink={0}>
    <Flow {...top} frame={frame} />
    <Flow {...bottom} frame={frame} />
  </Box>
)

// `note` uses the second line, which is otherwise empty next to the stacked flows
const Place = ({ label, width, note }: { label: string, width?: number, note?: string }) => (
  <Box flexDirection="column" flexShrink={0}>
    <Text bold>{label.padEnd(width ?? 0)}</Text>
    <Text dimColor>{note ?? ' '}</Text>
  </Box>
)

// Fixed width from the first second, so nothing after it moves; seconds not sampled yet are a dim baseline
const History = ({ values, scale }: { values: number[], scale: number }) => (
  <Text>
    <Text color="gray" dimColor>{BASELINE.repeat(Math.max(0, HISTORY_LENGTH - values.length))}</Text>
    {`${sparkline(values, scale)} `}
  </Text>
)

const WaitLine = ({ label, history, scale, level }: { label: string, history: number[], scale: number, level: Level }) => (
  <Text wrap="truncate">
    {' '.repeat(LABEL_WIDTH)}
    <Text dimColor>{label.padEnd(VALUE_WIDTH)}</Text>
    <Text color={WAIT_COLORS[level]}>
      <History values={history} scale={scale} />
      {WAIT_WORDS[level]}
    </Text>
  </Text>
)

const SectionLabel = ({ title }: { title: string }) => (
  <Box flexShrink={0}>
    <Text bold>{title.padEnd(LABEL_WIDTH)}</Text>
  </Box>
)

type MonitorProps = { monitor: MonitorState, cores: number, width: number }

export const Monitor = ({ monitor, cores, width }: MonitorProps) => {
  const [frame, setFrame] = useState(0)

  useEffect(() => {
    const timer = setInterval(() => setFrame(value => value + 1), FRAME_MS)
    return () => clearInterval(timer)
  }, [])

  const { cpu, memory, flows } = monitor
  const busy = cpu ? Math.round((cpu.apps + cpu.system) * 100) : 0
  const used = memory?.usedBytes ?? null
  const ram = used === null ? 'RAM ?' : `RAM ${memoryText(used)} of ${memoryText(memory?.totalBytes ?? 0)}`
  // Linux has no compressor, so its RAM sends memory straight to swap
  const compressed = memory?.counters?.compressedBytes ?? null
  const hasCompressor = compressed !== null
  // The full wording only fits next to the macOS memory row on terminals wider than the 80-column minimum
  const diskFreeWording = width >= WIDE_TERMINAL ? 'disk free' : 'free'
  const diskFree = monitor.diskFreeBytes === null ? undefined : `${memoryText(monitor.diskFreeBytes)} ${diskFreeWording}`

  return (
    <Box flexDirection="column" flexShrink={0}>
      <Box height={2} overflow="hidden">
        <SectionLabel title="CPU" />
        <Place label={`${busy}% of ${cores} cores`} width={VALUE_WIDTH} />
        <Link
          top={{ direction: 'right', level: levelOf(cpu?.apps ?? 0, FLOW_THRESHOLDS.cpu), name: 'apps' }}
          bottom={{ direction: 'right', level: levelOf(cpu?.system ?? 0, FLOW_THRESHOLDS.cpu), name: 'system' }}
          frame={frame}
        />
        <Place label={sparkline(cpu?.cores ?? [], 1)} />
      </Box>
      <WaitLine label="waiting for a core" history={monitor.coreWaitHistory} scale={cores} level={coreWaitLevel(monitor.waitingForCore, cores)} />
      <Box height={2} overflow="hidden">
        <SectionLabel title="Memory" />
        <Place label={ram} width={VALUE_WIDTH} />
        {hasCompressor && (
          <Link
            top={{ direction: 'right', level: compressorLevel(flows?.compressing) }}
            bottom={{ direction: 'left', level: compressorLevel(flows?.decompressing) }}
            frame={frame}
          />
        )}
        {hasCompressor && <Place label={`Compressed ${memoryText(compressed)}`} />}
        <Link
          top={{ direction: 'right', level: swapLevel(flows?.swappingOut) }}
          bottom={{ direction: 'left', level: swapLevel(flows?.swappingIn) }}
          frame={frame}
        />
        <Place label={swapLabel(memory?.swap ?? null)} note={diskFree} />
      </Box>
      <WaitLine label="waiting for disk" history={monitor.diskWaitHistory} scale={DISK_WAIT_SCALE} level={swapLevel(flows?.swappingIn)} />
    </Box>
  )
}
