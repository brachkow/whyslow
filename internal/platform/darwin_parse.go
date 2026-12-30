package platform

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/brachkow/whyslow/internal/proc"
)

// ParseDuration handles ps `etime` ([[dd-]hh:]mm:ss) and `time` (mmm:ss.cc or [dd-]hh:mm:ss.cc)
func ParseDuration(value string) float64 {
	days, clock := "0", value
	if before, after, found := strings.Cut(value, "-"); found {
		days, clock = before, after
	}
	parts := strings.Split(clock, ":")
	slices.Reverse(parts)
	// Seconds, minutes, hours
	units := [3]float64{}
	for index := 0; index < len(parts) && index < len(units); index++ {
		units[index], _ = strconv.ParseFloat(parts[index], 64)
	}
	dayCount, _ := strconv.ParseFloat(days, 64)

	return dayCount*86_400 + units[2]*3600 + units[1]*60 + units[0]
}

// `tdev` instead of `tty`: ps resolves `tty` names by scanning /dev on every run, which costs it about 150 ms of CPU.
// Live mode runs ps every second, and whyslow only needs to know whether a process has a terminal
var StatFields = []string{"pid", "ppid", "pgid", "uid", "user", "%cpu", "rss", "etime", "time", "stat", "tdev"}

// Pseudo-terminals have major device number 16 on macOS, so "16/38" is ttys038. No terminal is "??" either way
func TTYName(device string) string {
	minor, isPseudo := strings.CutPrefix(device, "16/")
	number, err := strconv.Atoi(minor)
	if !isPseudo || err != nil {
		return device
	}
	return fmt.Sprintf("ttys%03d", number)
}

// The first `count` whitespace-separated fields, and the rest of the line, which may contain spaces
func splitFields(line string, count int) ([]string, string) {
	fields := make([]string, 0, count)
	rest := strings.TrimLeft(line, " \t")

	for len(fields) < count {
		end := strings.IndexAny(rest, " \t")
		if end == -1 {
			end = len(rest)
		}
		if end == 0 {
			break
		}
		fields = append(fields, rest[:end])
		rest = strings.TrimLeft(rest[end:], " \t")
	}

	return fields, strings.TrimRight(rest, " \t\r")
}

func ParseArgsOutput(output string) map[int]string {
	result := map[int]string{}

	for line := range strings.SplitSeq(output, "\n") {
		fields, args := splitFields(line, 1)
		if len(fields) == 0 {
			continue
		}
		if pid, err := strconv.Atoi(fields[0]); err == nil {
			result[pid] = args
		}
	}

	return result
}

func ParsePsOutput(statOutput, argsOutput string) []proc.Info {
	argsByPid := ParseArgsOutput(argsOutput)
	processes := []proc.Info{}
	integer := func(text string) int {
		value, _ := strconv.Atoi(text)
		return value
	}

	for line := range strings.SplitSeq(statOutput, "\n") {
		fields, command := splitFields(line, len(StatFields))
		if len(fields) < len(StatFields) || command == "" {
			continue
		}

		pid := integer(fields[0])
		cpu, _ := strconv.ParseFloat(fields[5], 64)
		args, hasArgs := argsByPid[pid]
		if !hasArgs {
			args = command
		}

		processes = append(processes, proc.Info{
			PID:          pid,
			PPID:         integer(fields[1]),
			PGID:         integer(fields[2]),
			UID:          integer(fields[3]),
			User:         fields[4],
			PsCPUPercent: cpu,
			RSSKb:        integer(fields[6]),
			ElapsedSec:   ParseDuration(fields[7]),
			CPUTimeSec:   ParseDuration(fields[8]),
			Stat:         fields[9],
			TTY:          TTYName(fields[10]),
			Command:      command,
			Name:         path.Base(command),
			Args:         args,
		})
	}

	return processes
}

func ParseLaunchctlList(output string) map[int]string {
	jobs := map[int]string{}
	lines := strings.Split(output, "\n")
	if len(lines) == 0 {
		return jobs
	}

	for _, line := range lines[1:] {
		columns := strings.Split(line, "\t")
		if len(columns) < 3 || columns[2] == "" {
			continue
		}
		if pid, err := strconv.Atoi(columns[0]); err == nil && pid > 0 {
			jobs[pid] = columns[2]
		}
	}

	return jobs
}

// lsof -F output: `p<pid>` starts a process, `n<name>` lines belong to it
func parseLsofNames(output string) map[int][]string {
	result := map[int][]string{}
	pid := 0

	for line := range strings.SplitSeq(output, "\n") {
		if strings.HasPrefix(line, "p") {
			pid, _ = strconv.Atoi(line[1:])
		}
		if strings.HasPrefix(line, "n") && pid > 0 {
			result[pid] = append(result[pid], line[1:])
		}
	}

	return result
}

func ParseLsofCwd(output string) map[int]string {
	result := map[int]string{}
	for pid, names := range parseLsofNames(output) {
		if names[0] != "" {
			result[pid] = names[0]
		}
	}
	return result
}

func ParseLsofPorts(output string) map[int][]int {
	result := map[int][]int{}
	for pid, names := range parseLsofNames(output) {
		ports := []int{}
		for _, name := range names {
			port, err := strconv.Atoi(name[strings.LastIndex(name, ":")+1:])
			if err == nil && !slices.Contains(ports, port) {
				ports = append(ports, port)
			}
		}
		slices.Sort(ports)
		result[pid] = ports
	}
	return result
}

var (
	vmPageSize = regexp.MustCompile(`page size of (\d+) bytes`)
	vmStatLine = regexp.MustCompile(`^"?([^":]+)"?:\s+(\d+)\.?$`)
)

type vmStat struct {
	pageSize int64
	pages    map[string]int64
}

func parseVMStat(output string) vmStat {
	result := vmStat{pages: map[string]int64{}}
	if match := vmPageSize.FindStringSubmatch(output); match != nil {
		result.pageSize, _ = strconv.ParseInt(match[1], 10, 64)
	}
	for line := range strings.SplitSeq(output, "\n") {
		if match := vmStatLine.FindStringSubmatch(strings.TrimSpace(line)); match != nil {
			result.pages[match[1]], _ = strconv.ParseInt(match[2], 10, 64)
		}
	}
	return result
}

// ParseVMStatUsedBytes uses the same definition as Activity Monitor's Memory Used:
// app memory (anonymous minus purgeable) + wired + compressed
func ParseVMStatUsedBytes(output string) (int64, bool) {
	stat := parseVMStat(output)
	anonymous, hasAnonymous := stat.pages["Anonymous pages"]
	purgeable, hasPurgeable := stat.pages["Pages purgeable"]
	wired, hasWired := stat.pages["Pages wired down"]
	compressed, hasCompressed := stat.pages["Pages occupied by compressor"]

	if stat.pageSize == 0 || !hasAnonymous || !hasPurgeable || !hasWired || !hasCompressed {
		return 0, false
	}
	return (anonymous - purgeable + wired + compressed) * stat.pageSize, true
}

var (
	swapUsed  = regexp.MustCompile(`used = ([\d.]+)([GKM])`)
	unitBytes = map[string]float64{"K": 1024, "M": 1024 * 1024, "G": 1024 * 1024 * 1024}
)

// ParseSwapUsedBytes reads `sysctl vm.swapusage`:
// "vm.swapusage: total = 11264.00M  used = 9893.12M  free = 1370.88M  (encrypted)".
// Only `used` matters: macOS adds swap files as needed, so `total` is the current file size, not a limit
func ParseSwapUsedBytes(output string) (int64, bool) {
	match := swapUsed.FindStringSubmatch(output)
	if match == nil {
		return 0, false
	}
	amount, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0, false
	}
	return int64(math.Round(amount * unitBytes[match[2]])), true
}

func ParseVMStatCompressedBytes(output string) (int64, bool) {
	stat := parseVMStat(output)
	occupied, found := stat.pages["Pages occupied by compressor"]
	if stat.pageSize == 0 || !found {
		return 0, false
	}
	return occupied * stat.pageSize, true
}

func ParseVMStatCounters(output string) *MemoryCounters {
	stat := parseVMStat(output)
	swapIns, hasIns := stat.pages["Swapins"]
	swapOuts, hasOuts := stat.pages["Swapouts"]
	if stat.pageSize == 0 || !hasIns || !hasOuts {
		return nil
	}
	return &MemoryCounters{SwapIns: swapIns * stat.pageSize, SwapOuts: swapOuts * stat.pageSize}
}

var (
	pressureLevel = regexp.MustCompile(`kern\.memorystatus_vm_pressure_level: (\d+)`)
	// The kernel's own levels, the same ones behind Activity Monitor's memory pressure colors
	pressureLevels = map[string]MemoryPressure{"1": PressureNormal, "2": PressureWarning, "4": PressureCritical}
)

func ParsePressureLevel(output string) MemoryPressure {
	match := pressureLevel.FindStringSubmatch(output)
	if match == nil {
		return PressureUnknown
	}
	return pressureLevels[match[1]]
}

var memsize = regexp.MustCompile(`hw\.memsize: (\d+)`)

// ParseMemsize reads installed RAM in bytes from `sysctl hw.memsize`
func ParseMemsize(output string) int64 {
	match := memsize.FindStringSubmatch(output)
	if match == nil {
		return 0
	}
	total, _ := strconv.ParseInt(match[1], 10, 64)
	return total
}
