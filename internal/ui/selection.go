package ui

import (
	"slices"

	"github.com/brachkow/whyslow/internal/proc"
)

// Where the cursor and the shift-selection are in the current rows
type selection struct {
	selectable []int
	// Index of the cursor's row, or -1 for an empty list
	current int
	// Nil for an empty list. A list without selectable rows leaves it on a row that is not selectable
	selected *row
	anchor   int
	batch    []row
}

func (s selection) isBatch() bool {
	return len(s.batch) > 1
}

func (s selection) covers(key string) bool {
	return slices.ContainsFunc(s.batch, func(entry row) bool { return entry.key == key })
}

func (m *Model) indexOf(key string) int {
	return slices.IndexFunc(m.rows, func(entry row) bool { return entry.key == key && isSelectable(entry) })
}

func (m *Model) selection() selection {
	result := selection{current: -1, anchor: -1}
	for index, entry := range m.rows {
		if isSelectable(entry) {
			result.selectable = append(result.selectable, index)
		}
	}
	if len(m.rows) == 0 {
		return result
	}

	result.current = m.indexOf(m.selectedKey)
	if result.current == -1 && len(result.selectable) > 0 {
		result.current = result.selectable[0]
	}
	result.current = max(0, result.current)
	result.selected = &m.rows[result.current]
	if m.anchorKey != "" {
		result.anchor = m.indexOf(m.anchorKey)
	}
	result.batch = rowsInRange(m.rows, result.anchor, result.current)
	return result
}

// With `extend` the cursor moves and the anchor stays, otherwise any batch is dropped
func (m *Model) selectRow(target row, extend bool, current selection) {
	if extend && current.anchor == -1 && current.selected != nil {
		m.anchorKey = current.selected.key
	}
	if !extend {
		m.anchorKey = ""
	}
	m.selectedKey = target.key
}

func (m *Model) moveSelection(delta int, extend bool) {
	current := m.selection()
	if len(current.selectable) == 0 {
		return
	}
	position := slices.Index(current.selectable, current.current)
	next := current.selectable[min(len(current.selectable)-1, max(0, position+delta))]
	m.selectRow(m.rows[next], extend, current)
}

func (m *Model) toggleGroup(group *proc.Group) {
	m.expanded[group.ID] = !m.expanded[group.ID]
	m.anchorKey = ""
	m.selectedKey = group.ID
}
