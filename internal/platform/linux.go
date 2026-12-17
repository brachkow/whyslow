//go:build linux

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/brachkow/whyslow/internal/proc"
)

// USER_HZ: /proc reports times in these ticks, fixed at 100 by the kernel ABI on mainstream architectures
const clockTicks = 100

var pidDirectory = regexp.MustCompile(`^\d+$`)

type linux struct {
	rules    Rules
	pageSize func() (int64, bool)
}

func Current() Platform {
	return &linux{
		rules: NewLinuxRules(os.Getuid()),
		pageSize: sync.OnceValues(func() (int64, bool) {
			smaps, ok := read("/proc/self/smaps")
			if !ok {
				return 0, false
			}
			return ParseKernelPageSize(smaps)
		}),
	}
}

func read(file string) (string, bool) {
	content, err := os.ReadFile(file)
	return string(content), err == nil
}

func (l *linux) Rules() Rules {
	return l.rules
}

func readProcess(pid int, uptimeSec float64, users map[int]string) (proc.Info, bool) {
	directory := fmt.Sprintf("/proc/%d", pid)
	statRaw, _ := read(directory + "/stat")
	statusRaw, _ := read(directory + "/status")
	cmdlineRaw, _ := read(directory + "/cmdline")
	// Only readable for our own processes
	exe, exeErr := os.Readlink(directory + "/exe")
	stat := ParseProcStat(statRaw)
	status := ParseProcStatus(statusRaw)
	if stat == nil || status == nil {
		return proc.Info{}, false
	}

	kernelThread := pid == kthreaddPID || stat.PPID == kthreaddPID
	cmdline := ParseCmdline(cmdlineRaw)
	args := cmdline
	if args == "" && kernelThread {
		args = "[" + stat.Comm + "]"
	}
	if args == "" {
		args = stat.Comm
	}
	firstArg, _, _ := strings.Cut(cmdline, " ")
	command, name := stat.Comm, stat.Comm
	if strings.HasPrefix(firstArg, "/") {
		command = firstArg
	}
	if exeErr == nil {
		command = strings.TrimSuffix(exe, " (deleted)")
		name = filepath.Base(command)
	}
	elapsedSec := max(0, uptimeSec-stat.Starttime/clockTicks)
	cpuTimeSec := (stat.Utime + stat.Stime) / clockTicks
	lifetimeCPU := 0.0
	if elapsedSec > 0 {
		lifetimeCPU = cpuTimeSec / elapsedSec * 100
	}
	user, known := users[status.UID]
	if !known {
		user = strconv.Itoa(status.UID)
	}

	// Same letters ps uses: `s` for a session leader, `+` for the terminal's foreground group
	state, tty := stat.State, "??"
	if stat.Session == pid {
		state += "s"
	}
	if stat.TTYNr != 0 && stat.Tpgid == stat.Pgrp {
		state += "+"
	}
	if stat.TTYNr != 0 {
		tty = strconv.Itoa(stat.TTYNr)
	}

	return proc.Info{
		PID:          pid,
		PPID:         stat.PPID,
		PGID:         stat.Pgrp,
		UID:          status.UID,
		User:         user,
		PsCPUPercent: lifetimeCPU,
		RSSKb:        status.RSSKb,
		ElapsedSec:   elapsedSec,
		CPUTimeSec:   cpuTimeSec,
		Stat:         state,
		TTY:          tty,
		Command:      command,
		Name:         name,
		Args:         args,
	}, true
}

func (*linux) ReadProcesses() ([]proc.Info, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	uptime, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return nil, err
	}
	uptimeField, _, _ := strings.Cut(string(uptime), " ")
	uptimeSec, _ := strconv.ParseFloat(uptimeField, 64)
	passwd, _ := read("/etc/passwd")
	users := ParsePasswd(passwd)

	processes := []proc.Info{}
	for _, entry := range entries {
		if !pidDirectory.MatchString(entry.Name()) {
			continue
		}
		pid, _ := strconv.Atoi(entry.Name())
		if process, ok := readProcess(pid, uptimeSec, users); ok {
			processes = append(processes, process)
		}
	}
	return processes, nil
}

func own(processes []proc.Info) []proc.Info {
	myUID := os.Getuid()
	return slices.DeleteFunc(slices.Clone(processes), func(candidate proc.Info) bool { return candidate.UID != myUID })
}

func (*linux) ReadCwds(processes []proc.Info) map[int]string {
	cwds := map[int]string{}
	for _, candidate := range own(processes) {
		if cwd, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", candidate.PID)); err == nil {
			cwds[candidate.PID] = cwd
		}
	}
	return cwds
}

func readSocketInodes(pid int) []int {
	directory := fmt.Sprintf("/proc/%d/fd", pid)
	entries, _ := os.ReadDir(directory)
	inodes := []int{}
	for _, entry := range entries {
		link, err := os.Readlink(filepath.Join(directory, entry.Name()))
		if err != nil {
			continue
		}
		if inode, ok := SocketInode(link); ok {
			inodes = append(inodes, inode)
		}
	}
	return inodes
}

// Listening sockets come from /proc/net, their owners from the socket links in each process's fd table
func (*linux) ReadListeningPorts(processes []proc.Info) map[int][]int {
	portByInode := map[int]int{}
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		content, _ := read(table)
		for inode, port := range ParseListeningSockets(content) {
			portByInode[inode] = port
		}
	}
	result := map[int][]int{}
	if len(portByInode) == 0 {
		return result
	}

	for _, candidate := range own(processes) {
		ports := []int{}
		for _, inode := range readSocketInodes(candidate.PID) {
			if port, listening := portByInode[inode]; listening && !slices.Contains(ports, port) {
				ports = append(ports, port)
			}
		}
		if len(ports) > 0 {
			slices.Sort(ports)
			result[candidate.PID] = ports
		}
	}
	return result
}

func (l *linux) ReadMemoryUsage() MemoryUsage {
	usage := MemoryUsage{}
	if meminfo, ok := read("/proc/meminfo"); ok {
		if memory := ParseMeminfo(meminfo); memory != nil {
			usage.UsedBytes = &memory.UsedBytes
			usage.TotalBytes = memory.TotalBytes
		}
		usage.Swap = ParseMeminfoSwap(meminfo)
	}
	vmstat, hasVmstat := read("/proc/vmstat")
	if pageSize, known := l.pageSize(); hasVmstat && known {
		usage.Counters = ParseVmstatSwap(vmstat, pageSize)
	}
	return usage
}

// procs_running includes whyslow itself while it reads the file
func (*linux) ReadRunQueue() (int, bool) {
	stat, _ := read("/proc/stat")
	running, ok := ParseProcsRunning(stat)
	return max(0, running-1), ok
}

func configHome() string {
	if directory := os.Getenv("XDG_CONFIG_HOME"); directory != "" {
		return directory
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config")
}

type unitDirectory struct {
	path   string
	vendor bool
}

// Unit files shipped by the distribution live under /usr or /lib; /etc and home hold the admin's and user's own
func unitDirectories(userManager bool) []unitDirectory {
	if userManager {
		return []unitDirectory{
			{filepath.Join(configHome(), "systemd", "user"), false},
			{"/etc/systemd/user", false},
			{"/usr/lib/systemd/user", true},
			{"/usr/share/systemd/user", true},
		}
	}
	return []unitDirectory{
		{"/etc/systemd/system", false},
		{"/run/systemd/system", false},
		{"/usr/lib/systemd/system", true},
		{"/lib/systemd/system", true},
	}
}

func findUnitFile(unit CgroupUnit) *UnitFile {
	for _, directory := range unitDirectories(unit.UserManager) {
		file := filepath.Join(directory.path, UnitFileName(unit.Unit))
		if _, err := os.Stat(file); err == nil {
			return &UnitFile{File: file, Vendor: directory.vendor}
		}
	}
	return nil
}

func desktopDirectories() []string {
	home, _ := os.UserHomeDir()
	return []string{
		filepath.Join(home, ".local", "share", "applications"),
		filepath.Join(home, ".local", "share", "flatpak", "exports", "share", "applications"),
		"/var/lib/flatpak/exports/share/applications",
		"/usr/local/share/applications",
		"/usr/share/applications",
		"/var/lib/snapd/desktop/applications",
	}
}

func findDesktopName(applicationID string) string {
	for _, directory := range desktopDirectories() {
		content, _ := read(filepath.Join(directory, applicationID+".desktop"))
		if name := ParseDesktopName(content); name != "" {
			return name
		}
	}
	return ""
}

func (*linux) ReadServices(processes []proc.Info, detailed bool) map[int]ServiceInfo {
	// Many processes share a unit, so each definition is looked up once
	unitFiles := map[CgroupUnit]*UnitFile{}
	appNames := map[string]string{}
	services := map[int]ServiceInfo{}

	for _, candidate := range processes {
		cgroup, _ := read(fmt.Sprintf("/proc/%d/cgroup", candidate.PID))
		unit := ParseCgroupUnit(cgroup)
		if unit == nil {
			continue
		}

		context := ServiceContext{Unit: *unit, Command: candidate.Command}
		if detailed {
			if _, looked := unitFiles[*unit]; !looked {
				unitFiles[*unit] = findUnitFile(*unit)
			}
			context.UnitFile = unitFiles[*unit]
		}
		if applicationID := ParseAppUnit(unit.Unit); detailed && applicationID != "" {
			if _, looked := appNames[applicationID]; !looked {
				appNames[applicationID] = findDesktopName(applicationID)
			}
			context.AppName = appNames[applicationID]
		}
		if service := LinuxService(context); service != nil {
			services[candidate.PID] = *service
		}
	}
	return services
}

// Besides pid 1, each user's systemd instance adopts orphans from its session as a subreaper
func (*linux) AdopterPIDs(processes []proc.Info) map[int]bool {
	adopters := map[int]bool{1: true}
	for _, candidate := range processes {
		if candidate.Name == "systemd" && candidate.UID != 0 {
			adopters[candidate.PID] = true
		}
	}
	return adopters
}

func (*linux) SwapVolume() string {
	return "/"
}
