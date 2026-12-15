import { Box, Text } from 'ink'
import { useEffect, useState } from 'react'

import { FLOW_THRESHOLDS, levelOf, queue, sparkline, stream, swapInLevel, waitingThreads } from '../flow'
import type { Assessment, Level } from '../flow'
import { formatMemory } from '../format'
import type { SwapUsage } from '../platform/types'
import type { Monitor as MonitorState } from './use-monitor'

export const MONITOR_ROWS = 4

const FRAME_MS = 150
// A diagram of boxes joined by pipes. The widths add up to an 80-column terminal
const INLET_WIDTH = 10
const CPU_WIDTH = 19
const BOX_GAP = 1
const MEMORY_WIDTH = 19
const PIPE_WIDTH = 17
const SWAP_WIDTH = 14
const INLET_LABEL_WIDTH = 5
// Share of the whole machine at which work flowing into the CPU counts as busy or heavy
const CPU_FLOW = { busy: 0.1, heavy: 0.6 }

// Green is fine, yellow is tight, red means something waits
const STATE_COLORS: Record<Level, string> = { quiet: 'green', busy: 'yellow', heavy: 'red' }
// A busy CPU or memory going out to disk is not a wait yet, so these never turn red
const FLOW_COLORS: Record<Level, string> = { quiet: 'gray', busy: 'green', heavy: 'yellow' }
const WAIT_COLORS: Record<Level, string> = { quiet: 'gray', busy: 'yellow', heavy: 'red' }

const memoryText = (bytes: number) => formatMemory(bytes / 1024)

export const Verdict = ({ verdict }: { verdict: Assessment['verdict'] }) => (
  <Text wrap="truncate">
    <Text color={STATE_COLORS[verdict.level]}>● </Text>
    <Text color={verdict.level === 'quiet' ? undefined : STATE_COLORS[verdict.level]} bold={verdict.level !== 'quiet'}>{verdict.text}</Text>
  </Text>
)

type Content = { text: string, color?: string, dim?: boolean }
type Row = 0 | 1 | 2 | 3

// One line of a four-line box: titled top border, two lines of content, bottom border.
// Drawn by hand because the border carries the title and the state color
const BoxLine = ({ row, title, width, level, lines }: { row: Row, title: string, width: number, level: Level, lines: [Content, Content] }) => {
  const color = STATE_COLORS[level]
  const inner = width - 4
  const content = (line: Content) => (
    <Text>
      <Text color={color}>│ </Text>
      <Text color={line.color} dimColor={line.dim}>{line.text.slice(0, inner).padEnd(inner)}</Text>
      <Text color={color}> │</Text>
    </Text>
  )

  return {
    0: () => (
      <Text color={color}>
        {'╭ '}
        <Text bold>{title}</Text>
        {` ${'─'.repeat(Math.max(0, width - title.length - 4))}╮`}
      </Text>
    ),
    1: () => content(lines[0]),
    2: () => content(lines[1]),
    3: () => <Text color={color}>{`╰${'─'.repeat(width - 2)}╯`}</Text>,
  }[row]()
}

// Swap that grows on demand (macOS) has no size of its own; fixed swap (Linux) does
const swapText = (swap: SwapUsage | null) => {
  if (swap === null) {
    return '?'
  }
  if (swap.totalBytes === null) {
    return memoryText(swap.usedBytes)
  }
  if (swap.totalBytes === 0) {
    return 'off'
  }
  return `${memoryText(swap.usedBytes)} of ${memoryText(swap.totalBytes)}`
}

const ROWS: Row[] = [0, 1, 2, 3]

type MonitorProps = { monitor: MonitorState, assessment: Assessment, cores: number }

export const Monitor = ({ monitor, assessment, cores }: MonitorProps) => {
  const { cpu, memory, flows } = monitor
  const busy = (cpu?.apps ?? 0) + (cpu?.system ?? 0)
  const workLevel = levelOf(busy, CPU_FLOW)
  const outLevel = levelOf(flows?.swappingOut ?? 0, FLOW_THRESHOLDS.swap)
  const inLevel = swapInLevel(flows?.swappingIn ?? 0)
  // Quiet pipes are empty, so the frame timer only runs while something moves
  const moving = [workLevel, outLevel, inLevel].some(level => level !== 'quiet')
  const [frame, setFrame] = useState(0)

  useEffect(() => {
    if (!moving) {
      return
    }
    const timer = setInterval(() => setFrame(value => value + 1), FRAME_MS)
    return () => clearInterval(timer)
  }, [moving])

  const percent = `${Math.round(busy * 100)}%`
  const withBars = `${percent.padEnd(4)} ${sparkline(cpu?.cores ?? [], 1)}`
  const cpuLines: [Content, Content] = [
    { text: withBars.length <= CPU_WIDTH - 4 ? withBars : `${percent} of ${cores} cores` },
    { text: waitingThreads(monitor.waitingForCore), color: assessment.cpu === 'quiet' ? undefined : STATE_COLORS[assessment.cpu], dim: assessment.cpu === 'quiet' },
  ]
  const used = memory?.usedBytes ?? null
  const compressed = memory?.compressedBytes ?? null
  const memoryLines: [Content, Content] = [
    { text: used === null ? '?' : `${memoryText(used)} of ${memoryText(memory?.totalBytes ?? 0)}` },
    { text: compressed === null ? '' : `${memoryText(compressed)} compressed`, dim: true },
  ]
  const swapLines: [Content, Content] = [
    { text: swapText(memory?.swap ?? null) },
    { text: monitor.diskFreeBytes === null ? '' : `${memoryText(monitor.diskFreeBytes)} free`, dim: true },
  ]

  const waiting = monitor.waitingForCore
  const inletStream = INLET_WIDTH - INLET_LABEL_WIDTH
  // Work streams into the CPU on the first line; threads that found no free core line up on the second
  const inlet = (row: Row) => ({
    0: () => ' '.repeat(INLET_WIDTH),
    1: () => (
      <Text>
        <Text dimColor>{'work'.padEnd(INLET_LABEL_WIDTH)}</Text>
        <Text color={FLOW_COLORS[workLevel]} dimColor={workLevel === 'quiet'}>{stream(inletStream, 'right', workLevel, frame)}</Text>
      </Text>
    ),
    2: () => (waiting > 0
      ? (
          <Text>
            <Text dimColor>{'wait'.padEnd(INLET_LABEL_WIDTH)}</Text>
            <Text color={WAIT_COLORS[assessment.cpu]}>{`${queue(waiting, inletStream - 1)}▶`}</Text>
          </Text>
        )
      : ' '.repeat(INLET_WIDTH)),
    3: () => ' '.repeat(INLET_WIDTH),
  }[row]())

  const pipeLabel = (label: string, level: Level, colors: Record<Level, string>) => (
    <Text color={colors[level]} dimColor={level === 'quiet'}>{` ${label} ${level}`.padEnd(PIPE_WIDTH)}</Text>
  )
  // Memory leaves for disk through the top pipe and comes back through the bottom one
  const pipes = (row: Row) => ({
    0: () => pipeLabel('to disk', outLevel, FLOW_COLORS),
    1: () => <Text color={FLOW_COLORS[outLevel]} dimColor={outLevel === 'quiet'}>{stream(PIPE_WIDTH, 'right', outLevel, frame)}</Text>,
    2: () => <Text color={WAIT_COLORS[inLevel]} dimColor={inLevel === 'quiet'}>{stream(PIPE_WIDTH, 'left', inLevel, frame)}</Text>,
    3: () => pipeLabel('from disk', inLevel, WAIT_COLORS),
  }[row]())

  return (
    <Box flexDirection="column" flexShrink={0}>
      {ROWS.map(row => (
        <Text key={row} wrap="truncate">
          {inlet(row)}
          <BoxLine row={row} title="CPU" width={CPU_WIDTH} level={assessment.cpu} lines={cpuLines} />
          {' '.repeat(BOX_GAP)}
          <BoxLine row={row} title="Memory" width={MEMORY_WIDTH} level={assessment.memory} lines={memoryLines} />
          {pipes(row)}
          <BoxLine row={row} title="Swap" width={SWAP_WIDTH} level={assessment.swap.level} lines={swapLines} />
        </Text>
      ))}
    </Box>
  )
}
