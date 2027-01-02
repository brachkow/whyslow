package ui

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2/tree"

	"github.com/brachkow/whyslow/internal/analyze"
	"github.com/brachkow/whyslow/internal/origin"
	"github.com/brachkow/whyslow/internal/proc"
)

// Narrow branches, because the command column is only a few cells wide. The tree adds a space after each
func branch(children tree.Children, index int) string {
	if index == children.Length()-1 {
		return "└"
	}
	return "├"
}

func trunk(children tree.Children, index int) string {
	if index == children.Length()-1 {
		return " "
	}
	return "│"
}

// processTree orders a group's processes so that children follow the process that started them,
// and returns for each one its command behind the branch that leads to it
func processTree(processes []proc.Analyzed, sorter analyze.Sorter) ([]proc.Analyzed, []string) {
	sorted := slices.Clone(processes)
	slices.SortStableFunc(sorted, func(a, b proc.Analyzed) int { return sorter(a.Weight(), b.Weight()) })
	inGroup := map[int]bool{}
	for _, process := range sorted {
		inGroup[process.PID] = true
	}

	ordered := make([]proc.Analyzed, 0, len(sorted))
	visited := map[int]bool{}
	var node func(process proc.Analyzed) any
	node = func(process proc.Analyzed) any {
		visited[process.PID] = true
		ordered = append(ordered, process)
		children := []any{}
		for _, candidate := range sorted {
			if candidate.PPID == process.PID && !visited[candidate.PID] {
				children = append(children, node(candidate))
			}
		}
		label := origin.ShortCommand(process.Info)
		if len(children) == 0 {
			return label
		}
		return tree.Root(label).Child(children...)
	}

	roots := []any{}
	for _, process := range sorted {
		if !visited[process.PID] && (!inGroup[process.PPID] || process.PPID == process.PID) {
			roots = append(roots, node(process))
		}
	}
	// Parent links that form a loop have no root; start at whatever is left
	for _, process := range sorted {
		if !visited[process.PID] {
			roots = append(roots, node(process))
		}
	}

	// Each process that nothing in the group started is drawn as a tree of its own, flush with the column
	labels := make([]string, 0, len(ordered))
	for _, root := range roots {
		rendered := root
		if subtree, hasChildren := root.(*tree.Tree); hasChildren {
			rendered = subtree.Enumerator(branch).Indenter(trunk).String()
		}
		labels = append(labels, strings.Split(rendered.(string), "\n")...)
	}
	if len(labels) != len(ordered) {
		// One line per process is what the rows rely on, so fall back to plain commands
		labels = labels[:0]
		for _, process := range ordered {
			labels = append(labels, origin.ShortCommand(process.Info))
		}
	}
	return ordered, labels
}
