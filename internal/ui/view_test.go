package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/brachkow/whyslow/internal/proc"
	"github.com/brachkow/whyslow/internal/snapshot"
)

func testProcess(pid int, name string) proc.Analyzed {
	return proc.Analyzed{
		Info:       proc.Info{PID: pid, PPID: 1, UID: 501, User: "me", RSSKb: 300 * 1024, ElapsedSec: 4000, Stat: "S", TTY: "??", Command: "/usr/local/bin/" + name, Name: name, Args: "/usr/local/bin/" + name + " --serve --config=/etc/a/very/long/path/to/config.toml"},
		CPUPercent: 12.5,
		Flags:      []proc.Flag{{Kind: proc.Orphan, Reason: "its parent exited"}, {Kind: proc.Stale, Reason: "orphaned, alive for 1h6m"}},
	}
}

// A model with one section of `count` groups, sized like a terminal
func testModel(t *testing.T, count, width, height int) *Model {
	t.Helper()
	taken := snapshot.Snapshot{Cwds: map[int]string{}, Ports: map[int][]int{}}
	for index := range count {
		process := testProcess(100+index, fmt.Sprintf("server-%d", index))
		taken.Processes = append(taken.Processes, process)
		taken.Ports[process.PID] = []int{3000 + index, 4000 + index, 5000 + index, 6000 + index, 7000 + index}
		taken.Groups = append(taken.Groups, proc.Group{
			ID:         fmt.Sprintf("leftover:%d", process.PID),
			Section:    proc.Leftovers,
			Title:      process.Name + " with a title longer than its column",
			Why:        "`server --serve` in project example, which is explained at length here",
			Location:   "~/Projects/example",
			Processes:  []proc.Analyzed{process},
			CPUPercent: process.CPUPercent,
			RSSKb:      process.RSSKb,
			ElapsedSec: process.ElapsedSec,
			Ports:      taken.Ports[process.PID],
			Flags:      process.Flags,
		})
	}

	model := New(nil)
	model.Update(tea.WindowSizeMsg{Width: width, Height: height})
	model.Update(snapshotMsg{snapshot: taken})
	return model
}

func press(model *Model, text string) {
	model.Update(tea.KeyPressMsg{Code: []rune(text)[0], Text: text})
}

func TestRenderFitsTheTerminal(t *testing.T) {
	for _, size := range []struct{ width, height int }{{40, 20}, {80, 24}, {120, 40}, {200, 60}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			model := testModel(t, 30, size.width, size.height)
			press(model, "j")
			model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})

			lines := strings.Split(model.render(), "\n")

			if len(lines) != size.height {
				t.Errorf("rendered %d lines for a terminal %d high", len(lines), size.height)
			}
			for index, line := range lines {
				if width := ansi.StringWidth(line); width > size.width {
					t.Errorf("line %d is %d wide in a terminal %d wide: %q", index, width, size.width, ansi.Strip(line))
				}
			}
		})
	}
}

func TestRenderShowsTheSelectedGroup(t *testing.T) {
	model := testModel(t, 3, 120, 30)

	screen := ansi.Strip(model.render())

	for _, expected := range []string{"Suspected leftovers (3)", "▸ server-0 with a title long…", "1 process · CPU 12.5% · 300M · up 1h6m · listening on :3000", "server-0 with a title longer than its column · Suspected leftovers · ~/Projects/example", "orphan its parent exited · stale orphaned, alive for 1h6m", "q quit"} {
		if !strings.Contains(screen, expected) {
			t.Errorf("screen lacks %q:\n%s", expected, screen)
		}
	}
}

func TestEnterExpandsAndCollapsesAGroup(t *testing.T) {
	model := testModel(t, 2, 120, 30)

	model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	expanded := ansi.Strip(model.render())
	model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	collapsed := ansi.Strip(model.render())

	if !strings.Contains(expanded, "▾ server-0") || !strings.Contains(expanded, "    100      server-0 --serve") {
		t.Errorf("expanded group shows no process row:\n%s", expanded)
	}
	if strings.Contains(collapsed, "▾") {
		t.Errorf("group is still expanded:\n%s", collapsed)
	}
}

func TestSearchFiltersGroupsWhileTyping(t *testing.T) {
	model := testModel(t, 12, 120, 40)

	press(model, "/")
	for _, letter := range "server-11" {
		press(model, string(letter))
	}
	screen := ansi.Strip(model.render())

	if !strings.Contains(screen, "Suspected leftovers (1)") || !strings.Contains(screen, "server-11") || strings.Contains(screen, "server-10") {
		t.Errorf("search did not narrow the list to one group:\n%s", screen)
	}
	if !strings.Contains(screen, "1 groups · enter apply · esc clear") {
		t.Errorf("footer lacks the search hints:\n%s", screen)
	}
}

func TestKillAsksBeforeSendingASignal(t *testing.T) {
	model := testModel(t, 2, 120, 30)

	press(model, "x")
	asking := ansi.Strip(model.render())
	// Any key other than y and f cancels, so no signal goes out in this test
	press(model, "n")
	cancelled := ansi.Strip(model.render())

	if !strings.Contains(asking, "Kill server-0 with a title longer") || !strings.Contains(asking, "process?") || !strings.Contains(asking, "100     server-0") || !strings.Contains(asking, "y SIGTERM, asks them to quit · f SIGKILL, forces them") {
		t.Errorf("no kill question:\n%s", asking)
	}
	if strings.Contains(cancelled, "SIGKILL") || model.confirming != nil {
		t.Errorf("kill question stayed after another key:\n%s", cancelled)
	}
}

func TestShiftSelectionBuildsABatch(t *testing.T) {
	model := testModel(t, 4, 120, 30)

	press(model, "J")
	press(model, "J")
	screen := ansi.Strip(model.render())

	if !strings.Contains(screen, "3 rows selected") || !strings.Contains(screen, "3 selected, x kills all, esc clears") {
		t.Errorf("batch of three rows is not shown:\n%s", screen)
	}
}

func TestClickTogglesTheGroupUnderThePointer(t *testing.T) {
	model := testModel(t, 3, 120, 30)
	// Header, four monitor lines, a blank line and the section title come before the first group
	secondGroupLine := headerRows + monitorRows + 2 + 1

	model.Update(tea.MouseClickMsg{X: 5, Y: secondGroupLine, Button: tea.MouseLeft})
	screen := ansi.Strip(model.render())

	if !strings.Contains(screen, "▾ server-1") || strings.Contains(screen, "▾ server-0") {
		t.Errorf("click did not expand the second group only:\n%s", screen)
	}
}

func TestHelpOpensOnQuestionMarkAndClosesOnAnyKey(t *testing.T) {
	model := testModel(t, 2, 120, 30)

	press(model, "?")
	open := ansi.Strip(model.render())
	press(model, "j")
	closed := ansi.Strip(model.render())

	if !strings.Contains(open, "Keys") || !strings.Contains(open, "select several") || !strings.Contains(open, "q quit") || !strings.Contains(open, "any key closes this") {
		t.Errorf("help is not shown:\n%s", open)
	}
	if strings.Contains(closed, "any key closes this") {
		t.Errorf("help stayed open:\n%s", closed)
	}
}

func TestDialogsKeepTheScreenSize(t *testing.T) {
	for _, width := range []int{30, 80, 200} {
		model := testModel(t, 5, width, 24)
		press(model, "x")

		lines := strings.Split(model.render(), "\n")

		if len(lines) != 24 {
			t.Errorf("width %d: %d lines with a dialog open", width, len(lines))
		}
		for index, line := range lines {
			if ansi.StringWidth(line) > width {
				t.Errorf("width %d: line %d is %d wide", width, index, ansi.StringWidth(line))
			}
		}
	}
}

func TestUpdatedText(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		updatedAt time.Time
		want      string
	}{
		{"not taken yet", time.Time{}, "loading"},
		{"under a second", now.Add(-400 * time.Millisecond), "updated just now"},
		{"seconds", now.Add(-42 * time.Second), "updated 42s ago"},
		{"minutes", now.Add(-3*time.Minute - 5*time.Second), "updated 3m ago"},
		{"hours", now.Add(-2*time.Hour - 7*time.Minute), "updated 2h7m ago"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := updatedText(c.updatedAt, now); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}
