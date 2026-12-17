package ui

import (
	"slices"
	"testing"

	"github.com/brachkow/whyslow/internal/analyze"
	"github.com/brachkow/whyslow/internal/proc"
)

func treeProcess(pid, ppid int, name string, cpu float64) proc.Analyzed {
	return proc.Analyzed{Info: proc.Info{PID: pid, PPID: ppid, Name: name, Command: "/bin/" + name, Args: "/bin/" + name}, CPUPercent: cpu}
}

func pidsOf(processes []proc.Analyzed) []int {
	pids := []int{}
	for _, process := range processes {
		pids = append(pids, process.PID)
	}
	return pids
}

func TestProcessTree(t *testing.T) {
	t.Run("puts children under the process that started them, the busiest first", func(t *testing.T) {
		processes := []proc.Analyzed{
			treeProcess(30, 10, "node", 5),
			treeProcess(10, 1, "fish", 0),
			treeProcess(40, 30, "esbuild", 1),
			treeProcess(20, 10, "vim", 9),
			treeProcess(50, 1, "sleep", 0),
		}

		ordered, labels := processTree(processes, analyze.ByCPU)

		if expected := []int{10, 20, 30, 40, 50}; !slices.Equal(pidsOf(ordered), expected) {
			t.Errorf("order %v, expected %v", pidsOf(ordered), expected)
		}
		if expected := []string{"fish", "├ vim", "└ node", "  └ esbuild", "sleep"}; !slices.Equal(labels, expected) {
			t.Errorf("labels %q, expected %q", labels, expected)
		}
	})

	t.Run("keeps every process when parent links form a loop", func(t *testing.T) {
		processes := []proc.Analyzed{treeProcess(1, 2, "a", 0), treeProcess(2, 1, "b", 0)}

		ordered, labels := processTree(processes, analyze.ByCPU)

		if len(ordered) != 2 || len(labels) != 2 {
			t.Errorf("got %d processes and %d labels for 2 processes", len(ordered), len(labels))
		}
	})

	t.Run("is empty for no processes", func(t *testing.T) {
		ordered, labels := processTree(nil, analyze.ByCPU)

		if len(ordered) != 0 || len(labels) != 0 {
			t.Errorf("got %d processes and %d labels", len(ordered), len(labels))
		}
	})
}
