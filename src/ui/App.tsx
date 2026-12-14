import { getBoundingClientRect, useOnClick, useOnWheel } from '@ink-tools/ink-mouse'
import { Box, Text, useApp, useInput, useWindowSize } from 'ink'
import type { Key } from 'ink'
import os from 'node:os'
import { setTimeout as sleep } from 'node:timers/promises'
import { useMemo, useRef, useState } from 'react'

import { byCpu, byMemory, byRuntime, collectDescendants } from '../analyze'
import { formatCpu, formatMemory } from '../format'
import { killProcesses, nudgeParent } from '../kill'
import type { KillSignal } from '../kill'
import { arrangeSections, isZombie } from '../origin'
import { currentPlatform } from '../platform'
import { searchGroups } from '../search'
import type { SwapUsage } from '../platform/types'
import type { AnalyzedProcess, ProcessGroup } from '../types'
import { BatchDetail, GroupDetail, ProcessDetail } from './Detail'
import { isSelectable, rowAtLine, rowsInRange, visibleWindow } from './layout'
import type { Row } from './layout'
import { GroupRow, ProcessRow, QuietRow, SectionRow } from './Rows'
import { useSnapshot } from './use-snapshot'

type Sort = 'cpu' | 'memory' | 'runtime'

// `prompt` replaces the plain kill question, e.g. when stopping a zombie's parent is only the last resort
type KillTarget = { label: string, pids: number[], prompt?: string }

const SORTERS = { cpu: byCpu, memory: byMemory, runtime: byRuntime }
const NEXT_SORT: Record<Sort, Sort> = { cpu: 'memory', memory: 'runtime', runtime: 'cpu' }
const KILL_KEYS: Record<string, KillSignal> = { y: 'SIGTERM', f: 'SIGKILL' }

const WHEEL_STEPS: Record<string, number> = { 'wheel-up': -1, 'wheel-down': 1 }

// Mouse tracking feeds SGR reports like `[<35;12;7M` through the same input as keys
const MOUSE_REPORT = /^\[<\d+;\d+;\d+[Mm]$/

const isTypedText = (input: string, key: Key) =>
  input.length > 0 && !key.ctrl && !key.meta && !key.return && !key.escape && !MOUSE_REPORT.test(input)

const CORES = os.availableParallelism()
const SELF_PID = process.pid
// Enough for a parent to handle SIGCHLD and collect its children
const ZOMBIE_NUDGE_WAIT_MS = 1000
const SELF_REASON = 'Nothing to kill: that is whyslow itself'

// macOS grows swap on demand, so only Linux has a total worth showing
const swapLabel = (swap: SwapUsage) => {
  const used = formatMemory(swap.usedBytes / 1024)
  if (swap.totalBytes === null) {
    return `Swap ${used}`
  }
  if (swap.totalBytes === 0) {
    return 'Swap off'
  }
  return `Swap ${used} of ${formatMemory(swap.totalBytes / 1024)}`
}

const DETAIL_ROWS = 7
// Status line, detail pane and key hints
const CHROME_ROWS = 2 + DETAIL_ROWS

export const App = () => {
  const { exit } = useApp()
  const { columns, rows: terminalRows } = useWindowSize()
  const { snapshot, loading, error, refresh } = useSnapshot()
  const [sort, setSort] = useState<Sort>('cpu')
  const [showQuiet, setShowQuiet] = useState(false)
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(new Set())
  const [selectedKey, setSelectedKey] = useState<string | null>(null)
  // Where a shift-selection started; the batch runs from here to the cursor
  const [anchorKey, setAnchorKey] = useState<string | null>(null)
  const [confirming, setConfirming] = useState<KillTarget | null>(null)
  const [message, setMessage] = useState<string | null>(null)
  const [query, setQuery] = useState('')
  const [searching, setSearching] = useState(false)

  const byPid = useMemo(() => new Map(snapshot.processes.map(process => [process.pid, process])), [snapshot])

  const matches = useMemo(() => searchGroups(snapshot.groups, query, snapshot.ports), [snapshot, query])

  // Groups matched through some of their processes open by default; toggling flips that
  const isExpanded = (group: ProcessGroup) => {
    const autoExpanded = matches?.get(group.id) instanceof Set
    return expanded.has(group.id) !== autoExpanded
  }

  const rows = useMemo(() => {
    const groups = matches ? snapshot.groups.filter(group => matches.has(group.id)) : snapshot.groups
    // Search looks through quiet groups too, otherwise matches would hide behind the counter
    return arrangeSections(groups, SORTERS[sort], showQuiet || matches !== null).flatMap((view): Row[] => [
      { kind: 'section', key: `section:${view.section}`, section: view.section, count: view.groups.length + view.quietCount },
      ...view.groups.flatMap((group): Row[] => {
        const matched = matches?.get(group.id)
        const processes = matched instanceof Set ? group.processes.filter(process => matched.has(process.pid)) : group.processes
        return [
          { kind: 'group', key: group.id, group },
          ...(isExpanded(group)
            ? processes.toSorted(SORTERS[sort]).map((process): Row => ({ kind: 'process', key: `${group.id}/${process.pid}`, group, process }))
            : []),
        ]
      }),
      ...(view.quietCount > 0 ? [{ kind: 'quiet' as const, key: `quiet:${view.section}`, count: view.quietCount }] : []),
    ])
  }, [snapshot, sort, showQuiet, expanded, matches])

  const selectableIndexes = rows.flatMap((row, index) => (isSelectable(row) ? [index] : []))
  const selectedIndex = rows.findIndex(row => row.key === selectedKey && isSelectable(row))
  const currentIndex = selectedIndex === -1 ? (selectableIndexes[0] ?? 0) : selectedIndex
  const selected = rows[currentIndex]
  const anchorIndex = anchorKey === null ? -1 : rows.findIndex(row => row.key === anchorKey && isSelectable(row))
  const batch = rowsInRange(rows, anchorIndex, currentIndex)
  const batchKeys = new Set(batch.map(row => row.key))
  const isBatch = batch.length > 1
  const listHeight = Math.max(3, terminalRows - CHROME_ROWS - (error ? 1 : 0))

  // With `extend` the cursor moves and the anchor stays, otherwise any batch is dropped
  const selectRow = (row: Row, extend: boolean) => {
    if (extend && anchorIndex === -1) {
      setAnchorKey(selected?.key ?? null)
    }
    if (!extend) {
      setAnchorKey(null)
    }
    setSelectedKey(row.key)
  }

  const moveSelection = (delta: number, extend = false) => {
    const position = selectableIndexes.indexOf(currentIndex)
    const next = selectableIndexes[Math.min(selectableIndexes.length - 1, Math.max(0, position + delta))]
    const row = next === undefined ? undefined : rows[next]
    if (row) {
      selectRow(row, extend)
    }
  }

  const toggleGroup = (group: ProcessGroup) => {
    const next = new Set(expanded)
    if (next.has(group.id)) {
      next.delete(group.id)
    } else {
      next.add(group.id)
    }
    setExpanded(next)
    setAnchorKey(null)
    setSelectedKey(group.id)
  }

  const zombiesOf = (row: Row | undefined): AnalyzedProcess[] | null => {
    if (row?.kind === 'process' && isZombie(row.process)) {
      return [row.process]
    }
    if (row?.kind === 'group' && row.group.processes.length > 0 && row.group.processes.every(isZombie)) {
      return row.group.processes
    }
    return null
  }

  // Zombies have already exited and only their parent can clear them, so ask it politely and offer to stop it only if it ignores that
  const resolveZombies = async (zombies: AnalyzedProcess[]) => {
    const parentPids = [...new Set(zombies.map(zombie => zombie.ppid))]
    const parents = parentPids.flatMap(pid => byPid.get(pid) ?? [])
    if (parents.length !== parentPids.length || parentPids.some(pid => pid <= 1 || pid === SELF_PID)) {
      setMessage('These zombies belong to the system, which collects them itself')
      return
    }

    const names = parents.map(parent => `${parent.name} (${parent.pid})`).join(', ')
    const them = zombies.length === 1 ? 'its zombie' : `its ${zombies.length} zombies`
    setMessage(`Asking ${names} to collect ${them}…`)
    for (const pid of parentPids) {
      nudgeParent(pid)
    }
    await sleep(ZOMBIE_NUDGE_WAIT_MS)

    const zombiePids = new Set(zombies.map(zombie => zombie.pid))
    const current = await currentPlatform().readProcesses()
    const remaining = current.filter(candidate => zombiePids.has(candidate.pid) && isZombie(candidate))
    if (remaining.length === 0) {
      setMessage(`${names} collected ${them}`)
      void refresh()
      return
    }

    const home = snapshot.groups.find(group => group.processes.some(process => process.pid === parents[0]?.pid))
    const where = home ? ` It runs in ${home.title}, quit it there to clear ${them}, or` : ''
    setMessage(null)
    setConfirming({ label: names, pids: parentPids, prompt: `${names} ignored the request.${where}` })
  }

  // whyslow never offers to kill itself, even when it sits inside the selected group
  // A string explains why there is nothing to kill
  const killTargetOf = (row: Row | undefined): KillTarget | string => {
    if (row?.kind === 'group') {
      const pids = new Set(row.group.processes.flatMap(process => [process.pid, ...collectDescendants(snapshot.processes, process.pid)]))
      pids.delete(SELF_PID)
      return pids.size > 0 ? { label: `${row.group.title}: ${pids.size} processes`, pids: [...pids] } : SELF_REASON
    }
    if (row?.kind === 'process' && row.process.pid !== SELF_PID) {
      const pids = [row.process.pid, ...collectDescendants(snapshot.processes, row.process.pid)]
      return { label: `${row.process.name} (${row.process.pid})${pids.length > 1 ? ` and ${pids.length - 1} children` : ''}`, pids }
    }
    return SELF_REASON
  }

  // Overlapping rows (a group and its own processes) share pids, so the set counts each process once
  const batchTargetOf = (batchRows: Row[]): KillTarget | string => {
    const pids = new Set(batchRows.flatMap((row) => {
      const target = killTargetOf(row)
      return typeof target === 'string' ? [] : target.pids
    }))
    // Zombies are gone already and ignore signals
    for (const pid of pids) {
      const process = byPid.get(pid)
      if (process && isZombie(process)) {
        pids.delete(pid)
      }
    }
    if (pids.size === 0) {
      return 'Nothing to kill in the selection: only zombies or whyslow itself'
    }
    return { label: `${batchRows.length} selected rows: ${pids.size} processes`, pids: [...pids] }
  }

  const kill = (target: KillTarget, signal: KillSignal) => {
    const result = killProcesses(target.pids, signal)
    const failures = result.failed.length > 0 ? `, ${result.failed.length} failed: ${result.failed[0]?.error}` : ''
    setMessage(`Sent ${signal} to ${result.killed.length} processes${failures}`)
    setAnchorKey(null)
    void refresh()
  }

  useInput((input, key) => {
    if (searching) {
      if (key.escape) {
        setQuery('')
        setSearching(false)
      }
      if (key.return) {
        setSearching(false)
      }
      if (key.backspace || key.delete) {
        setQuery(query.slice(0, -1))
      }
      if (key.upArrow) {
        moveSelection(-1, key.shift)
      }
      if (key.downArrow) {
        moveSelection(1, key.shift)
      }
      if (isTypedText(input, key)) {
        setQuery(query + input)
      }
      return
    }

    if (confirming) {
      const signal = KILL_KEYS[input]
      if (signal) {
        kill(confirming, signal)
      }
      setConfirming(null)
      return
    }

    if (key.escape && isBatch) {
      setAnchorKey(null)
      return
    }
    if (key.escape && query) {
      setQuery('')
      return
    }
    if (input === 'q' || key.escape) {
      exit()
    }
    if (input === '/') {
      setSearching(true)
    }
    if (key.upArrow || input === 'k' || input === 'K') {
      moveSelection(-1, key.shift)
    }
    if (key.downArrow || input === 'j' || input === 'J') {
      moveSelection(1, key.shift)
    }
    if (key.return && (selected?.kind === 'group' || selected?.kind === 'process')) {
      toggleGroup(selected.group)
    }
    if (input === 's') {
      setSort(NEXT_SORT[sort])
    }
    if (input === 'a') {
      setShowQuiet(!showQuiet)
    }
    if (input === 'r') {
      void refresh()
    }
    if (input === 'x' && isBatch) {
      const target = batchTargetOf(batch)
      setMessage(typeof target === 'string' ? target : null)
      setConfirming(typeof target === 'string' ? null : target)
      return
    }
    if (input === 'x') {
      const zombies = zombiesOf(selected)
      if (zombies) {
        void resolveZombies(zombies)
        return
      }
      const target = killTargetOf(selected)
      setMessage(typeof target === 'string' ? target : null)
      setConfirming(typeof target === 'string' ? null : target)
    }
  })

  const footerMode = (confirming?.prompt && 'stopParent') || (confirming && 'confirm') || (searching && 'search') || 'hints'

  // Per-process CPU is per core like in Activity Monitor, the machine total is shared across all cores
  const machineCpu = snapshot.processes.reduce((sum, process) => sum + process.cpuPercent, 0) / CORES
  const totalRssKb = snapshot.processes.reduce((sum, process) => sum + process.rssKb, 0)
  const visibleRows = visibleWindow(rows, currentIndex, listHeight)

  const listRef = useRef(null)
  // Mouse tracking takes the wheel away from the terminal, so it moves the selection instead
  useOnWheel(listRef, (event) => {
    if (!confirming) {
      moveSelection(WHEEL_STEPS[event.button] ?? 0)
    }
  })
  useOnClick(listRef, (event) => {
    const bounds = getBoundingClientRect(listRef.current)
    if (event.button !== 'left' || confirming || !bounds) {
      return
    }
    const row = rowAtLine(visibleRows, event.y - bounds.top)
    if (row && isSelectable(row) && event.shift) {
      selectRow(row, true)
      return
    }
    if (row?.kind === 'group') {
      toggleGroup(row.group)
    }
    if (row?.kind === 'process') {
      selectRow(row, false)
    }
  })

  const renderRow = (row: Row) => ({
    section: () => row.kind === 'section' && <SectionRow key={row.key} section={row.section} count={row.count} />,
    quiet: () => row.kind === 'quiet' && <QuietRow key={row.key} count={row.count} />,
    group: () => row.kind === 'group' && <GroupRow key={row.key} group={row.group} expanded={isExpanded(row.group)} selected={row === selected || batchKeys.has(row.key)} width={columns} />,
    process: () => row.kind === 'process' && <ProcessRow key={row.key} process={row.process} ports={snapshot.ports.get(row.process.pid) ?? []} selected={row === selected || batchKeys.has(row.key)} width={columns} />,
  }[row.kind]())

  return (
    <Box flexDirection="column" width={columns}>
      <Box gap={2}>
        <Text bold color="cyan">whyslow</Text>
        <Text>{`${snapshot.processes.length} processes`}</Text>
        <Text>{`CPU ${formatCpu(machineCpu)} of ${CORES} cores`}</Text>
        {snapshot.memory.usedBytes !== null && (
          <Text>{`Memory ${formatMemory(snapshot.memory.usedBytes / 1024)} of ${formatMemory(snapshot.memory.totalBytes / 1024)}`}</Text>
        )}
        {snapshot.memory.swap && <Text>{swapLabel(snapshot.memory.swap)}</Text>}
        <Text dimColor>{`RSS ${formatMemory(totalRssKb)}`}</Text>
        <Text dimColor>{`sort: ${sort}`}</Text>
        {loading && <Text color="yellow">refreshing…</Text>}
      </Box>
      {error && <Text color="red">{error}</Text>}

      <Box ref={listRef} flexDirection="column" height={listHeight} overflow="hidden">
        {visibleRows.map(renderRow)}
      </Box>

      <Box flexDirection="column" height={DETAIL_ROWS} flexShrink={0} overflow="hidden" borderStyle="round" borderDimColor paddingX={1}>
        {isBatch && <BatchDetail rows={batch} />}
        {!isBatch && selected?.kind === 'group' && <GroupDetail group={selected.group} byPid={byPid} width={columns - 4} />}
        {!isBatch && selected?.kind === 'process' && <ProcessDetail process={selected.process} byPid={byPid} cwd={snapshot.cwds.get(selected.process.pid)} ports={snapshot.ports.get(selected.process.pid) ?? []} width={columns - 4} />}
      </Box>

      {{
        confirm: () => confirming && !confirming.prompt && (
          <Text>
            <Text bold color="red">{`Kill ${confirming.label}? `}</Text>
            <Text bold>y</Text>
            {' SIGTERM · '}
            <Text bold>f</Text>
            {' SIGKILL · any other key cancels'}
          </Text>
        ),
        stopParent: () => confirming?.prompt && (
          <Text wrap="truncate">
            <Text color="yellow">{`${confirming.prompt} `}</Text>
            <Text bold>y</Text>
            {' stop it now · '}
            <Text bold>f</Text>
            {' force quit · any other key keeps it running'}
          </Text>
        ),
        search: () => (
          <Text wrap="truncate">
            <Text bold color="cyan">/</Text>
            {query}
            <Text inverse> </Text>
            <Text dimColor>{`  ${matches?.size ?? 0} groups · enter apply · esc clear`}</Text>
          </Text>
        ),
        hints: () => (
          <Text wrap="truncate">
            {query && <Text color="cyan">{`/${query} `}</Text>}
            {query && <Text dimColor>{`${matches?.size ?? 0} groups, esc clears · `}</Text>}
            {isBatch && <Text color="cyan">{`${batch.length} selected, x kills all, esc clears · `}</Text>}
            <Text dimColor>{`${message ? `${message} · ` : ''}↑↓ move · shift+↑↓ select · enter/click expand · / search · x kill · a quiet · s sort · r refresh · q quit`}</Text>
          </Text>
        ),
      }[footerMode]()}
    </Box>
  )
}
