package platform

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Parsers for /proc files and systemd unit names, kept pure so they are testable on any OS

type ProcStat struct {
	Comm    string
	State   string
	PPID    int
	Pgrp    int
	Session int
	TTYNr   int
	Tpgid   int
	// In clock ticks
	Utime     float64
	Stime     float64
	Starttime float64
}

// Fields after the command name, which is wrapped in parentheses and may itself contain spaces or parentheses
const (
	statState     = 0
	statPPID      = 1
	statPgrp      = 2
	statSession   = 3
	statTTYNr     = 4
	statTpgid     = 5
	statUtime     = 11
	statStime     = 12
	statStarttime = 19
)

func ParseProcStat(content string) *ProcStat {
	open := strings.Index(content, "(")
	closing := strings.LastIndex(content, ")")
	if open == -1 || closing < open || closing+2 > len(content) {
		return nil
	}

	fields := strings.Split(strings.TrimSpace(content[closing+2:]), " ")
	if len(fields) <= statStarttime {
		return nil
	}
	integer := func(index int) int {
		value, _ := strconv.Atoi(fields[index])
		return value
	}
	number := func(index int) float64 {
		value, _ := strconv.ParseFloat(fields[index], 64)
		return value
	}

	return &ProcStat{
		Comm:      content[open+1 : closing],
		State:     fields[statState],
		PPID:      integer(statPPID),
		Pgrp:      integer(statPgrp),
		Session:   integer(statSession),
		TTYNr:     integer(statTTYNr),
		Tpgid:     integer(statTpgid),
		Utime:     number(statUtime),
		Stime:     number(statStime),
		Starttime: number(statStarttime),
	}
}

var statusLine = regexp.MustCompile(`^(\w+):\s+(.*)$`)

func parseKeyValues(content string) map[string]string {
	values := map[string]string{}
	for line := range strings.SplitSeq(content, "\n") {
		if match := statusLine.FindStringSubmatch(line); match != nil {
			values[match[1]] = match[2]
		}
	}
	return values
}

type ProcStatus struct {
	UID   int
	RSSKb int
}

func ParseProcStatus(content string) *ProcStatus {
	values := parseKeyValues(content)
	uidFields := strings.Fields(values["Uid"])
	if len(uidFields) == 0 {
		return nil
	}
	uid, err := strconv.Atoi(uidFields[0])
	if err != nil {
		return nil
	}
	// Kernel threads have no VmRSS line
	rssKb, _ := leadingInt(values["VmRSS"])
	return &ProcStatus{UID: uid, RSSKb: int(rssKb)}
}

// ParseCmdline joins the arguments, which are NUL-separated with a trailing NUL
func ParseCmdline(content string) string {
	parts := slices.DeleteFunc(strings.Split(content, "\x00"), func(part string) bool { return part == "" })
	return strings.Join(parts, " ")
}

func ParsePasswd(content string) map[int]string {
	users := map[int]string{}
	for line := range strings.SplitSeq(content, "\n") {
		columns := strings.Split(line, ":")
		if len(columns) < 3 || columns[0] == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if uid, err := strconv.Atoi(columns[2]); err == nil {
			users[uid] = columns[0]
		}
	}
	return users
}

type Meminfo struct {
	UsedBytes  int64
	TotalBytes int64
}

// ParseMeminfo follows the same idea as `free`: memory that can't be handed to new work without swapping
func ParseMeminfo(content string) *Meminfo {
	values := parseKeyValues(content)
	totalKb, hasTotal := leadingInt(values["MemTotal"])
	availableKb, hasAvailable := leadingInt(values["MemAvailable"])
	if !hasTotal || !hasAvailable {
		return nil
	}
	return &Meminfo{UsedBytes: (totalKb - availableKb) * 1024, TotalBytes: totalKb * 1024}
}

// ParseMeminfoSwap reads swap usage. Linux swap is a fixed-size partition or file, so the total is a real limit; 0 means swap is off
func ParseMeminfoSwap(content string) *SwapUsage {
	values := parseKeyValues(content)
	totalKb, hasTotal := leadingInt(values["SwapTotal"])
	freeKb, hasFree := leadingInt(values["SwapFree"])
	if !hasTotal || !hasFree {
		return nil
	}
	return &SwapUsage{UsedBytes: (totalKb - freeKb) * 1024, TotalBytes: totalKb * 1024}
}

const tcpListen = "0A"

// ParseListeningSockets reads /proc/net/tcp and tcp6 rows: local address as HEX_IP:HEX_PORT, state in hex, socket inode.
// It returns the port by socket inode
func ParseListeningSockets(content string) map[int]int {
	sockets := map[int]int{}
	lines := strings.Split(content, "\n")
	if len(lines) == 0 {
		return sockets
	}

	for _, line := range lines[1:] {
		columns := strings.Fields(line)
		if len(columns) < 10 || columns[3] != tcpListen {
			continue
		}
		inode, _ := strconv.Atoi(columns[9])
		port, _ := strconv.ParseInt(columns[1][strings.LastIndex(columns[1], ":")+1:], 16, 32)
		if inode > 0 && port > 0 {
			sockets[inode] = int(port)
		}
	}
	return sockets
}

var socketLink = regexp.MustCompile(`^socket:\[(\d+)]$`)

func SocketInode(link string) (int, bool) {
	match := socketLink.FindStringSubmatch(link)
	if match == nil {
		return 0, false
	}
	inode, err := strconv.Atoi(match[1])
	return inode, err == nil
}

type CgroupUnit struct {
	Unit string
	// Inside a user's service manager (user@UID.service) rather than the system one
	UserManager bool
}

func isUnitSegment(segment string) bool {
	return strings.HasSuffix(segment, ".service") || strings.HasSuffix(segment, ".scope")
}

// ParseCgroupUnit finds the systemd unit of a process.
// cgroup v2 has a single `0::/path` line; on v1 the systemd hierarchy is `N:name=systemd:/path`
func ParseCgroupUnit(content string) *CgroupUnit {
	lines := strings.Split(content, "\n")
	index := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, "0::") })
	if index == -1 {
		index = slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, ":name=systemd:") })
	}
	if index == -1 {
		return nil
	}

	parts := strings.SplitN(lines[index], ":", 3)
	if len(parts) < 3 {
		return nil
	}
	segments := slices.DeleteFunc(strings.Split(parts[2], "/"), func(segment string) bool { return segment == "" })
	unitIndex := -1
	for position, segment := range segments {
		if isUnitSegment(segment) {
			unitIndex = position
		}
	}
	if unitIndex == -1 {
		return nil
	}

	managerIndex := slices.IndexFunc(segments, func(segment string) bool {
		return strings.HasPrefix(segment, "user@") && strings.HasSuffix(segment, ".service")
	})
	unit := segments[unitIndex]
	return &CgroupUnit{Unit: unit, UserManager: managerIndex != -1 && unit != segments[managerIndex]}
}

var unitEscape = regexp.MustCompile(`(?i)\\x([\da-f]{2})`)

func unescapeUnit(value string) string {
	return unitEscape.ReplaceAllStringFunc(value, func(escaped string) string {
		code, _ := strconv.ParseInt(escaped[2:], 16, 32)
		return string(rune(code))
	})
}

var (
	scopeRandom     = regexp.MustCompile(`-[^-]+\.scope$`)
	serviceInstance = regexp.MustCompile(`(?:@[^.]*)?\.service$`)
)

// ParseAppUnit returns the ApplicationID of a desktop app's unit, or "" for any other unit.
// systemd XDG naming: app[-<launcher>]-<ApplicationID>[@<RANDOM>].service or app[-<launcher>]-<ApplicationID>-<RANDOM>.scope,
// with `-` inside the ID escaped as \x2d, so an unescaped `-` left over separates the launcher
func ParseAppUnit(unit string) string {
	body, isApp := strings.CutPrefix(unit, "app-")
	if !isApp {
		return ""
	}

	suffix := serviceInstance
	if strings.HasSuffix(unit, ".scope") {
		suffix = scopeRandom
	}
	parts := strings.Split(suffix.ReplaceAllString(body, ""), "-")
	if len(parts) == 1 {
		return unescapeUnit(parts[0])
	}
	// D-Bus activated apps carry the bus name after the launcher: app-dbus-:1.2-org.example.App
	idIndex := slices.IndexFunc(parts[1:], func(part string) bool { return !strings.HasPrefix(part, ":") })
	id := parts[0]
	if idIndex != -1 {
		id = parts[idIndex+1]
	}
	return unescapeUnit(strings.Join(parts[slices.Index(parts, id):], "-"))
}

// ParseDesktopName returns the untranslated Name= of the [Desktop Entry] group, which comes first in .desktop files
func ParseDesktopName(content string) string {
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "[") && !strings.HasPrefix(line, "[Desktop Entry]") {
			return ""
		}
		if name, found := strings.CutPrefix(line, "Name="); found && name != "" {
			return strings.TrimSpace(name)
		}
	}
	return ""
}

var templateInstance = regexp.MustCompile(`@[^.]*\.`)

// UnitFileName maps template instances like getty@tty1.service to getty@.service, where they are defined
func UnitFileName(unit string) string {
	location := templateInstance.FindStringIndex(unit)
	if location == nil {
		return unit
	}
	return unit[:location[0]] + "@." + unit[location[1]:]
}

// ParseVmstatSwap reads /proc/vmstat, which counts swapped pages; the page size comes from the caller because it varies on arm64
func ParseVmstatSwap(content string, pageSize int64) *MemoryCounters {
	values := map[string]string{}
	for line := range strings.SplitSeq(content, "\n") {
		if key, value, found := strings.Cut(line, " "); found {
			values[key] = value
		}
	}
	swapIns, insErr := strconv.ParseInt(values["pswpin"], 10, 64)
	swapOuts, outsErr := strconv.ParseInt(values["pswpout"], 10, 64)
	if insErr != nil || outsErr != nil {
		return nil
	}
	return &MemoryCounters{SwapIns: swapIns * pageSize, SwapOuts: swapOuts * pageSize}
}

var procsRunning = regexp.MustCompile(`(?m)^procs_running (\d+)$`)

// ParseProcsRunning returns the threads running or ready to run at this moment, from /proc/stat
func ParseProcsRunning(content string) (int, bool) {
	match := procsRunning.FindStringSubmatch(content)
	if match == nil {
		return 0, false
	}
	running, err := strconv.Atoi(match[1])
	return running, err == nil
}

var kernelPageSize = regexp.MustCompile(`(?m)^KernelPageSize:\s+(\d+) kB$`)

// ParseKernelPageSize reads the first mapping in /proc/self/smaps; all of a process's regular mappings use the kernel's base page size
func ParseKernelPageSize(smaps string) (int64, bool) {
	match := kernelPageSize.FindStringSubmatch(smaps)
	if match == nil {
		return 0, false
	}
	kb, err := strconv.ParseInt(match[1], 10, 64)
	return kb * 1024, err == nil
}
