package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/brachkow/whyslow/internal/flow"
	"github.com/charmbracelet/x/ansi"
)

func cpuBoxFor(cores int) box {
	shares := make([]float64, cores)
	for index := range shares {
		shares[index] = 0.5
	}
	monitor := monitorState{cpu: &flow.CPURates{Cores: shares, Apps: 0.3, System: 0.1}}
	return cpuBox(monitor, flow.Quiet, cores)
}

func TestCoreBarsAreSeparatedBySpaces(t *testing.T) {
	bars := ansi.Strip(coreBars([]float64{0, 0.5, 1}))

	if len([]rune(bars)) != 5 || []rune(bars)[1] != ' ' || []rune(bars)[3] != ' ' {
		t.Fatalf("got %q", bars)
	}
}

func TestCPUBoxWidth(t *testing.T) {
	cases := []struct {
		cores int
		width int
		bars  bool
	}{
		{4, cpuBoxWidth, true},
		{8, cpuBoxWidth, true},
		{12, cpuBoxMaxWidth, true},
		{16, cpuBoxWidth, false},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%d cores", c.cores), func(t *testing.T) {
			cpu := cpuBoxFor(c.cores)
			usage := ansi.Strip(cpu.lines[0].text)

			if cpu.width != c.width {
				t.Errorf("width %d, want %d", cpu.width, c.width)
			}
			if fallback := strings.Contains(usage, "cores"); fallback == c.bars {
				t.Errorf("usage %q, bars expected: %v", usage, c.bars)
			}
		})
	}
}
