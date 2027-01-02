package ui

import (
	"fmt"
	"slices"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/brachkow/whyslow/internal/analyze"
	"github.com/brachkow/whyslow/internal/kill"
	"github.com/brachkow/whyslow/internal/proc"
)

var (
	killKeys    = map[string]syscall.Signal{"y": syscall.SIGTERM, "f": syscall.SIGKILL}
	signalNames = map[syscall.Signal]string{syscall.SIGTERM: "SIGTERM", syscall.SIGKILL: "SIGKILL"}
)

const (
	// Enough for a parent to handle SIGCHLD and collect its children
	zombieNudgeWait = time.Second
	selfReason      = "Nothing to kill: that is whyslow itself"
)

// What a kill would hit. A prompt replaces the plain kill question, e.g. when stopping a zombie's parent is only the last resort
type killTarget struct {
	label  string
	pids   []int
	prompt string
}

// What came of asking parents to collect their zombies
type zombieMsg struct {
	names      string
	them       string
	parentPIDs []int
	collected  bool
}

func (m *Model) startKill(current selection) tea.Cmd {
	if !current.isBatch() {
		if zombies := zombiesOf(current.selected); zombies != nil {
			return m.resolveZombies(zombies)
		}
	}

	target, reason := m.killTargetOf(current.selected)
	if current.isBatch() {
		target, reason = m.batchTargetOf(current.batch)
	}
	m.message = reason
	m.confirming = target
	return nil
}

func zombiesOf(entry *row) []proc.Analyzed {
	if entry == nil {
		return nil
	}
	if entry.kind == processRow && entry.process.IsZombie() {
		return []proc.Analyzed{*entry.process}
	}
	allZombies := func(processes []proc.Analyzed) bool {
		return !slices.ContainsFunc(processes, func(process proc.Analyzed) bool { return !process.IsZombie() })
	}
	if entry.kind == groupRow && len(entry.group.Processes) > 0 && allZombies(entry.group.Processes) {
		return entry.group.Processes
	}
	return nil
}

// Zombies have already exited and only their parent can clear them, so ask it politely and offer to stop it only if it ignores that
func (m *Model) resolveZombies(zombies []proc.Analyzed) tea.Cmd {
	parentPIDs := []int{}
	names := []string{}
	ownedBySystem := false
	for _, zombie := range zombies {
		if slices.Contains(parentPIDs, zombie.PPID) {
			continue
		}
		parentPIDs = append(parentPIDs, zombie.PPID)
		parent := m.byPid[zombie.PPID]
		if parent == nil || zombie.PPID <= 1 || zombie.PPID == m.selfPID {
			ownedBySystem = true
			continue
		}
		names = append(names, nameWithPID(parent.Name, parent.PID))
	}
	if ownedBySystem {
		m.message = "These zombies belong to the system, which collects them itself"
		return nil
	}

	result := zombieMsg{names: strings.Join(names, ", "), them: "its zombie", parentPIDs: parentPIDs}
	if len(zombies) > 1 {
		result.them = fmt.Sprintf("its %d zombies", len(zombies))
	}
	m.message = fmt.Sprintf("Asking %s to collect %s…", result.names, result.them)

	zombiePIDs := map[int]bool{}
	for _, zombie := range zombies {
		zombiePIDs[zombie.PID] = true
	}
	system := m.system
	return func() tea.Msg {
		for _, pid := range parentPIDs {
			kill.NudgeParent(pid)
		}
		time.Sleep(zombieNudgeWait)

		current, _ := system.ReadProcesses()
		result.collected = !slices.ContainsFunc(current, func(candidate proc.Info) bool {
			return zombiePIDs[candidate.PID] && candidate.IsZombie()
		})
		return result
	}
}

func (m *Model) zombiesResolved(result zombieMsg) tea.Cmd {
	if result.collected {
		m.message = fmt.Sprintf("%s collected %s", result.names, result.them)
		return m.refresh()
	}

	where := ""
	for _, group := range m.snapshot.Groups {
		if slices.ContainsFunc(group.Processes, func(process proc.Analyzed) bool { return process.PID == result.parentPIDs[0] }) {
			where = fmt.Sprintf(" It runs in %s, quit it there to clear %s, or", group.Title, result.them)
			break
		}
	}
	m.message = ""
	m.confirming = &killTarget{label: result.names, pids: result.parentPIDs, prompt: fmt.Sprintf("%s ignored the request.%s", result.names, where)}
	return nil
}

// Every process of the group or below the process, without whyslow itself, which it never offers to kill
func (m *Model) pidsOf(entry row) []int {
	roots := []proc.Analyzed{}
	if entry.kind == groupRow {
		roots = entry.group.Processes
	}
	if entry.kind == processRow {
		roots = []proc.Analyzed{*entry.process}
	}

	pids := []int{}
	add := func(pid int) {
		if pid != m.selfPID && !slices.Contains(pids, pid) {
			pids = append(pids, pid)
		}
	}
	for _, root := range roots {
		add(root.PID)
		for _, pid := range analyze.CollectDescendants(m.snapshot.Processes, root.PID) {
			add(pid)
		}
	}
	return pids
}

// The target of a kill, or the reason why there is nothing to kill
func (m *Model) killTargetOf(entry *row) (*killTarget, string) {
	if entry == nil || !isSelectable(*entry) {
		return nil, selfReason
	}
	if entry.kind == processRow && entry.process.PID == m.selfPID {
		return nil, selfReason
	}
	pids := m.pidsOf(*entry)
	if len(pids) == 0 {
		return nil, selfReason
	}
	if entry.kind == groupRow {
		return &killTarget{label: fmt.Sprintf("%s: %s", entry.group.Title, countProcesses(len(pids))), pids: pids}, ""
	}
	children := ""
	if len(pids) > 1 {
		children = fmt.Sprintf(" and %d children", len(pids)-1)
	}
	return &killTarget{label: nameWithPID(entry.process.Name, entry.process.PID) + children, pids: pids}, ""
}

// Overlapping rows (a group and its own processes) share pids, so each process counts once
func (m *Model) batchTargetOf(batch []row) (*killTarget, string) {
	pids := []int{}
	for _, entry := range batch {
		for _, pid := range m.pidsOf(entry) {
			process := m.byPid[pid]
			// Zombies are gone already and ignore signals
			if (process == nil || !process.IsZombie()) && !slices.Contains(pids, pid) {
				pids = append(pids, pid)
			}
		}
	}
	if len(pids) == 0 {
		return nil, "Nothing to kill in the selection: only zombies or whyslow itself"
	}
	return &killTarget{label: fmt.Sprintf("%d selected rows: %s", len(batch), countProcesses(len(pids))), pids: pids}, ""
}

func (m *Model) kill(target *killTarget, signal syscall.Signal) tea.Cmd {
	result := kill.Processes(target.pids, signal)
	failures := ""
	if len(result.Failed) > 0 {
		failures = fmt.Sprintf(", %d failed: %s", len(result.Failed), result.Failed[0].Error)
	}
	m.message = fmt.Sprintf("Sent %s to %s%s", signalNames[signal], countProcesses(len(result.Killed)), failures)
	m.anchorKey = ""
	return m.refresh()
}
