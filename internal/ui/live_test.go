package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestShiftRTurnsLiveModeOnAndOff(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{
		{Code: 'R', Text: "R"},
		{Code: 'r', Text: "R", Mod: tea.ModShift},
	} {
		t.Run(key.String(), func(t *testing.T) {
			model := testModel(t, 2, 120, 30)

			model.Update(key)
			on := ansi.Strip(model.render())
			model.Update(key)
			off := ansi.Strip(model.render())

			if !strings.Contains(on, "● live") || strings.Contains(off, "● live") {
				t.Errorf("live mode did not toggle:\non: %s\noff: %s", lastLine(on), lastLine(off))
			}
		})
	}
}

func TestMonitorTickStartsALiveSnapshot(t *testing.T) {
	model := testModel(t, 2, 120, 30)
	model.Update(tea.KeyPressMsg{Code: 'R', Text: "R"})
	model.Update(liveMsg{source: model.live})

	model.Update(sampleMsg{})

	if !model.liveBusy {
		t.Error("the monitor tick did not start a live snapshot")
	}
}

func TestMonitorTickWaitsForTheLiveSnapshotOnItsWay(t *testing.T) {
	model := testModel(t, 2, 120, 30)
	model.Update(tea.KeyPressMsg{Code: 'R', Text: "R"})

	model.Update(sampleMsg{})

	if model.liveStep() != nil {
		t.Error("a second live snapshot started while one was on its way")
	}
}

func TestLiveSnapshotReplacesTheList(t *testing.T) {
	model := testModel(t, 2, 120, 30)
	model.Update(tea.KeyPressMsg{Code: 'R', Text: "R"})
	fresh := testModel(t, 5, 120, 30).snapshot

	model.Update(liveMsg{source: model.live, snapshot: fresh, ready: true})

	if len(model.snapshot.Groups) != 5 {
		t.Errorf("got %d groups, want 5", len(model.snapshot.Groups))
	}
}

func TestLiveSnapshotFromBeforeTheLastToggleIsDropped(t *testing.T) {
	model := testModel(t, 2, 120, 30)
	model.Update(tea.KeyPressMsg{Code: 'R', Text: "R"})
	old := model.live
	model.Update(tea.KeyPressMsg{Code: 'R', Text: "R"})
	model.Update(tea.KeyPressMsg{Code: 'R', Text: "R"})
	fresh := testModel(t, 5, 120, 30).snapshot

	model.Update(liveMsg{source: old, snapshot: fresh, ready: true})

	if len(model.snapshot.Groups) != 2 {
		t.Errorf("a stale live snapshot replaced the list, got %d groups", len(model.snapshot.Groups))
	}
}

func TestStatusBarOutsideLiveModeOffersBothKeys(t *testing.T) {
	model := testModel(t, 2, 160, 30)

	footer := lastLine(ansi.Strip(model.render()))

	if !strings.Contains(footer, "r refresh • R live") {
		t.Errorf("footer %q", footer)
	}
}

func lastLine(screen string) string {
	lines := strings.Split(screen, "\n")
	return lines[len(lines)-1]
}
