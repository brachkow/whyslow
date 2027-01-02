//go:build darwin

package platform

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/load"
	"howett.net/plist"

	"github.com/brachkow/whyslow/internal/proc"
)

type darwin struct {
	runQueue RunQueueEstimator
}

func Current() Platform {
	return &darwin{}
}

func (*darwin) Rules() Rules {
	return DarwinRules
}

func (*darwin) ReadProcesses() ([]proc.Info, error) {
	fields := make([]string, 0, len(StatFields)+1)
	for _, field := range append(StatFields[:len(StatFields):len(StatFields)], "comm") {
		fields = append(fields, field+"=")
	}

	var stat, args string
	var statErr, argsErr error
	var wait sync.WaitGroup
	wait.Go(func() { stat, statErr = runOrError("ps", "-axo", strings.Join(fields, ",")) })
	wait.Go(func() { args, argsErr = runOrError("ps", "-axo", "pid=,args=") })
	wait.Wait()

	if statErr != nil {
		return nil, statErr
	}
	if argsErr != nil {
		return nil, argsErr
	}
	return ParsePsOutput(stat, args), nil
}

func (*darwin) ReadMemoryUsage() MemoryUsage {
	var vmStatOutput, sysctl string
	var wait sync.WaitGroup
	wait.Go(func() { vmStatOutput, _ = run("vm_stat") })
	wait.Go(func() { sysctl, _ = run("sysctl", "hw.memsize", "vm.swapusage", "kern.memorystatus_vm_pressure_level") })
	wait.Wait()

	vmStat := ParseVMStat(vmStatOutput)
	usage := MemoryUsage{
		TotalBytes: ParseMemsize(sysctl),
		Counters:   vmStat.Counters(),
		Pressure:   ParsePressureLevel(sysctl),
	}
	if used, ok := vmStat.UsedBytes(); ok {
		usage.UsedBytes = &used
	}
	if compressed, ok := vmStat.CompressedBytes(); ok {
		usage.CompressedBytes = &compressed
	}
	if swapUsed, ok := ParseSwapUsedBytes(sysctl); ok {
		usage.Swap = &SwapUsage{UsedBytes: swapUsed, Growable: true}
	}
	return usage
}

func (d *darwin) ReadRunQueue() (int, bool) {
	average, err := load.Avg()
	if err != nil {
		return 0, false
	}
	return d.runQueue.Estimate(average.Load1, time.Now())
}

// Other users' processes are not readable without root, so only ask for ours
// Live mode asks for a few new processes at a time, and lsof answers that much faster for a list of pids
const cwdPidListLimit = 100

func (*darwin) ReadCwds(processes []proc.Info) map[int]string {
	if len(processes) <= cwdPidListLimit {
		// Like the full read, only the user's own processes
		pids := []string{}
		for _, process := range processes {
			if process.UID == os.Getuid() {
				pids = append(pids, strconv.Itoa(process.PID))
			}
		}
		if len(pids) == 0 {
			return map[int]string{}
		}
		output, _ := run("lsof", "-a", "-d", "cwd", "-p", strings.Join(pids, ","), "-Fpn")
		return ParseLsofCwd(output)
	}
	output, _ := run("lsof", "-a", "-d", "cwd", "-u", strconv.Itoa(os.Getuid()), "-Fpn")
	return ParseLsofCwd(output)
}

func (*darwin) ReadListeningPorts([]proc.Info) map[int][]int {
	output, _ := run("lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-Fpn")
	return ParseLsofPorts(output)
}

type plistFile struct {
	Label            string   `plist:"Label"`
	Program          string   `plist:"Program"`
	ProgramArguments []string `plist:"ProgramArguments"`
	// Some plists store a number or a string here, and only a real `true` counts
	RunAtLoad any `plist:"RunAtLoad"`
}

func readPlist(file string, kind ServiceKind) (LaunchdPlist, bool) {
	data, err := os.ReadFile(file)
	if err != nil {
		return LaunchdPlist{}, false
	}
	var parsed plistFile
	if _, err := plist.Unmarshal(data, &parsed); err != nil || parsed.Label == "" {
		return LaunchdPlist{}, false
	}

	program := parsed.Program
	if program == "" && len(parsed.ProgramArguments) > 0 {
		program = parsed.ProgramArguments[0]
	}
	return LaunchdPlist{Label: parsed.Label, Program: program, Path: file, Kind: kind, RunAtLoad: parsed.RunAtLoad == true}, true
}

func readLaunchdPlists() []LaunchdPlist {
	home, _ := os.UserHomeDir()
	directories := []struct {
		path string
		kind ServiceKind
	}{
		{filepath.Join(home, "Library", "LaunchAgents"), Agent},
		{"/Library/LaunchAgents", Agent},
		{"/Library/LaunchDaemons", Daemon},
	}

	plists := []LaunchdPlist{}
	for _, directory := range directories {
		files, _ := filepath.Glob(filepath.Join(directory.path, "*.plist"))
		for _, file := range files {
			if parsed, ok := readPlist(file, directory.kind); ok {
				plists = append(plists, parsed)
			}
		}
	}
	return plists
}

func (*darwin) ReadServices(processes []proc.Info, detailed bool) map[int]ServiceInfo {
	output, _ := run("launchctl", "list")
	plists := []LaunchdPlist{}
	if detailed {
		plists = readLaunchdPlists()
	}
	return BuildDarwinServices(processes, ParseLaunchctlList(output), plists)
}

func (*darwin) AdopterPIDs([]proc.Info) map[int]bool {
	return map[int]bool{1: true}
}

// Swap files sit on the VM volume, which shares its APFS container's free space with the data volume
func (*darwin) SwapVolume() string {
	return "/System/Volumes/Data"
}
