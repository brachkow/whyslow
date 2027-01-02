package ui

import "github.com/brachkow/whyslow/internal/proc"

type rowKind int

const (
	sectionRow rowKind = iota
	quietRow
	groupRow
	processRow
)

// One entry of the list. Group is set for group and process rows, Process only for process rows
type row struct {
	kind    rowKind
	key     string
	section proc.Section
	count   int
	group   *proc.Group
	process *proc.Analyzed
	// The command of a process row behind its branch of the process tree
	label string
}

// Section titles have a blank line above them
func rowHeight(entry row) int {
	if entry.kind == sectionRow {
		return 2
	}
	return 1
}

func isSelectable(entry row) bool {
	return entry.kind == groupRow || entry.kind == processRow
}

// Window of rows around the selection that fits into the available height
func visibleWindow(rows []row, selectedIndex, height int) []row {
	if selectedIndex < 0 || selectedIndex >= len(rows) {
		return nil
	}
	start, end := selectedIndex, selectedIndex+1
	used := rowHeight(rows[selectedIndex])

	// The selection sits in the middle while there are rows on both sides
	for start > 0 && 2*(used+rowHeight(rows[start-1])) <= height {
		start--
		used += rowHeight(rows[start])
	}
	for end < len(rows) && used+rowHeight(rows[end]) <= height {
		used += rowHeight(rows[end])
		end++
	}
	for start > 0 && used+rowHeight(rows[start-1]) <= height {
		start--
		used += rowHeight(rows[start])
	}

	return rows[start:end]
}

// Maps a 0-based line inside the rendered list back to the row drawn there
func rowAtLine(rows []row, line int) (row, bool) {
	top := 0
	for _, entry := range rows {
		height := rowHeight(entry)
		if line >= top && line < top+height {
			return entry, true
		}
		top += height
	}
	return row{}, false
}

// Selectable rows between the shift-selection anchor and the cursor, in list order
func rowsInRange(rows []row, anchorIndex, cursorIndex int) []row {
	if anchorIndex == -1 || cursorIndex == -1 || len(rows) == 0 {
		return nil
	}
	start, end := min(anchorIndex, cursorIndex), max(anchorIndex, cursorIndex)
	selected := []row{}
	for _, entry := range rows[start:min(end+1, len(rows))] {
		if isSelectable(entry) {
			selected = append(selected, entry)
		}
	}
	return selected
}
