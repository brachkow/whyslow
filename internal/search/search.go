// Package search filters groups by a typed query.
package search

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/brachkow/whyslow/internal/proc"
)

// Match tells which processes of a group matched. A group that matched as a whole shows all of them
type Match struct {
	All  bool
	PIDs map[int]bool
}

// Matches by group id; nil means there is no search
type Matches map[string]Match

func includesAll(text string, terms []string) bool {
	haystack := strings.ToLower(text)
	for _, term := range terms {
		if !strings.Contains(haystack, term) {
			return false
		}
	}
	return true
}

func portsText(ports []int) string {
	texts := make([]string, 0, len(ports))
	for _, port := range ports {
		texts = append(texts, fmt.Sprintf(":%d", port))
	}
	return strings.Join(texts, " ")
}

func groupText(group proc.Group) string {
	return strings.Join([]string{group.Title, group.Why, group.Location, portsText(group.Ports)}, " ")
}

func processText(process proc.Analyzed, ports []int) string {
	return strings.Join([]string{process.Name, process.Args, strconv.Itoa(process.PID), portsText(ports)}, " ")
}

// Groups matches every whitespace-separated term, case-insensitively
func Groups(groups []proc.Group, query string, portsByPid map[int][]int) Matches {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return nil
	}

	matches := Matches{}
	for _, group := range groups {
		if includesAll(groupText(group), terms) {
			matches[group.ID] = Match{All: true}
			continue
		}
		pids := map[int]bool{}
		for _, process := range group.Processes {
			if includesAll(processText(process, portsByPid[process.PID]), terms) {
				pids[process.PID] = true
			}
		}
		if len(pids) > 0 {
			matches[group.ID] = Match{PIDs: pids}
		}
	}
	return matches
}
