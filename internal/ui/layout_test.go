package ui

import (
	"slices"
	"strconv"
	"testing"

	"github.com/brachkow/whyslow/internal/proc"
)

var layoutTestGroup = proc.Group{
	ID:        "app:Firefox",
	Section:   proc.Apps,
	Title:     "Firefox",
	Why:       "app",
	Processes: []proc.Analyzed{},
	Ports:     []int{},
	Flags:     []proc.Flag{},
}

func makeSectionRow(key string) row {
	return row{kind: sectionRow, key: key, section: proc.Apps, count: 1}
}

func makeGroupRow(key string) row {
	return row{kind: groupRow, key: key, group: &layoutTestGroup}
}

func makeProcessRow(key string) row {
	process := proc.Analyzed{
		Info: proc.Info{
			PID:        1000,
			PPID:       500,
			PGID:       1000,
			UID:        501,
			User:       "me",
			RSSKb:      2048,
			ElapsedSec: 60,
			Stat:       "S",
			TTY:        "??",
			Command:    "/usr/local/bin/tool",
			Name:       "tool",
			Args:       "tool run",
		},
		Flags: []proc.Flag{},
	}
	return row{kind: processRow, key: key, group: &layoutTestGroup, process: &process}
}

func keysOf(rows []row) []string {
	keys := []string{}
	for _, entry := range rows {
		keys = append(keys, entry.key)
	}
	return keys
}

// Lines: 0 blank, 1 "Apps", 2 group, 3 process, 4 blank, 5 "macOS", 6 group
func makeMixedRows() []row {
	return []row{makeSectionRow("apps"), makeGroupRow("firefox"), makeProcessRow("firefox/1"), makeSectionRow("macos"), makeGroupRow("backupd")}
}

func TestRowAtLine(t *testing.T) {
	found := []struct {
		name string
		line int
		want string
	}{
		{"finds the row drawn on line 2", 2, "firefox"},
		{"finds the row drawn on line 3", 3, "firefox/1"},
		{"finds the row drawn on line 6", 6, "backupd"},
		{"maps the blank line of a section title to the section", 4, "macos"},
		{"maps the text line of a section title to the section", 5, "macos"},
	}

	for _, test := range found {
		t.Run(test.name, func(t *testing.T) {
			rows := makeMixedRows()

			got, ok := rowAtLine(rows, test.line)

			if !ok || got.key != test.want {
				t.Errorf("rowAtLine(rows, %d) = (%q, %v), want (%q, true)", test.line, got.key, ok, test.want)
			}
		})
	}

	missing := []struct {
		name string
		line int
	}{
		{"returns nothing below the last row", 7},
		{"returns nothing above the list", -1},
	}

	for _, test := range missing {
		t.Run(test.name, func(t *testing.T) {
			rows := makeMixedRows()

			got, ok := rowAtLine(rows, test.line)

			if ok {
				t.Errorf("rowAtLine(rows, %d) = (%q, true), want no row", test.line, got.key)
			}
		})
	}
}

func TestVisibleWindow(t *testing.T) {
	twenty := []row{}
	for index := range 20 {
		twenty = append(twenty, makeGroupRow(strconv.Itoa(index)))
	}
	withSection := []row{makeSectionRow("a"), makeGroupRow("1"), makeGroupRow("2")}

	cases := []struct {
		name     string
		rows     []row
		selected int
		height   int
		want     []string
	}{
		{"fills the height starting from the top", twenty, 0, 5, []string{"0", "1", "2", "3", "4"}},
		{"keeps the selection near the middle", twenty, 10, 5, []string{"9", "10", "11", "12", "13"}},
		{"fills the height at the bottom", twenty, 19, 5, []string{"15", "16", "17", "18", "19"}},
		{"counts section titles as two lines, leaving the title out when it does not fit", withSection, 1, 3, []string{"1", "2"}},
		{"counts section titles as two lines, showing the title when it fits", withSection, 1, 4, []string{"a", "1", "2"}},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := keysOf(visibleWindow(test.rows, test.selected, test.height))

			if !slices.Equal(got, test.want) {
				t.Errorf("visibleWindow(rows, %d, %d) = %v, want %v", test.selected, test.height, got, test.want)
			}
		})
	}
}

func TestRowsInRange(t *testing.T) {
	cases := []struct {
		name   string
		anchor int
		cursor int
		want   []string
	}{
		{"takes the selectable rows between anchor and cursor, skipping section titles", 1, 4, []string{"firefox", "firefox/1", "backupd"}},
		{"works when the cursor is above the anchor", 4, 2, []string{"firefox/1", "backupd"}},
		{"holds one row when anchor and cursor match", 2, 2, []string{"firefox/1"}},
		{"is empty when the anchor row is gone", -1, 2, []string{}},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			rows := makeMixedRows()

			got := keysOf(rowsInRange(rows, test.anchor, test.cursor))

			if !slices.Equal(got, test.want) {
				t.Errorf("rowsInRange(rows, %d, %d) = %v, want %v", test.anchor, test.cursor, got, test.want)
			}
		})
	}
}
