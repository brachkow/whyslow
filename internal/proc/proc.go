// Package proc holds the process model shared by every layer.
package proc

import "strings"

type Info struct {
	PID          int     `json:"pid"`
	PPID         int     `json:"ppid"`
	PGID         int     `json:"pgid"`
	UID          int     `json:"uid"`
	User         string  `json:"user"`
	PsCPUPercent float64 `json:"psCpuPercent"`
	RSSKb        int     `json:"rssKb"`
	ElapsedSec   float64 `json:"elapsedSec"`
	CPUTimeSec   float64 `json:"cpuTimeSec"`
	Stat         string  `json:"stat"`
	TTY          string  `json:"tty"`
	Command      string  `json:"command"`
	Name         string  `json:"name"`
	Args         string  `json:"args"`
}

// A zombie has already exited and only waits for its parent to collect it
func (p Info) IsZombie() bool {
	return strings.HasPrefix(p.Stat, "Z")
}

type FlagKind string

const (
	Orphan  FlagKind = "orphan"
	Stale   FlagKind = "stale"
	Runaway FlagKind = "runaway"
)

type Flag struct {
	Kind   FlagKind `json:"kind"`
	Reason string   `json:"reason"`
}

type Analyzed struct {
	Info
	CPUPercent float64 `json:"cpuPercent"`
	Flags      []Flag  `json:"flags"`
}

// ByPID points into the slice, so the map is only good while the slice is not reordered or grown
func ByPID(processes []Analyzed) map[int]*Analyzed {
	byPid := make(map[int]*Analyzed, len(processes))
	for index := range processes {
		byPid[processes[index].PID] = &processes[index]
	}
	return byPid
}

// What a row is sorted by, the same for a process and a group
type Weight struct {
	CPUPercent float64
	RSSKb      int
	ElapsedSec float64
}

func (p Analyzed) Weight() Weight {
	return Weight{CPUPercent: p.CPUPercent, RSSKb: p.RSSKb, ElapsedSec: p.ElapsedSec}
}

type Section string

const (
	Leftovers  Section = "leftovers"
	Projects   Section = "projects"
	Apps       Section = "apps"
	Background Section = "background"
	System     Section = "system"
	Other      Section = "other"
)

type Group struct {
	ID      string  `json:"id"`
	Section Section `json:"section"`
	Title   string  `json:"title"`
	Why     string  `json:"why"`
	// Empty when the group has no single place
	Location   string     `json:"location"`
	Processes  []Analyzed `json:"processes"`
	CPUPercent float64    `json:"cpuPercent"`
	RSSKb      int        `json:"rssKb"`
	// Of the oldest process, so it tells how long the group has been up
	ElapsedSec float64 `json:"elapsedSec"`
	Ports      []int   `json:"ports"`
	Flags      []Flag  `json:"flags"`
}

func (g Group) Weight() Weight {
	return Weight{CPUPercent: g.CPUPercent, RSSKb: g.RSSKb, ElapsedSec: g.ElapsedSec}
}
