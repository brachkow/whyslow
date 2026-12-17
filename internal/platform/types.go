// Package platform hides everything OS-specific behind the Platform interface.
// Parsers and classification rules have no build tags, so their tests run on any OS.
package platform

import (
	"strings"
	"syscall"

	"github.com/brachkow/whyslow/internal/proc"
)

type ServiceKind string

const (
	Agent  ServiceKind = "agent"
	Daemon ServiceKind = "daemon"
	// A desktop app launch (systemd app-*.scope, launchd application.*)
	App ServiceKind = "app"
)

// What the OS service manager (launchd, systemd) knows about a process
type ServiceInfo struct {
	Label string
	Kind  ServiceKind
	// Shipped with the OS rather than installed by the user
	System   bool
	Why      string
	Location string
	// Display name of a desktop app, from its .desktop file
	AppName string
}

type AppInfo struct {
	Key  string
	Name string
	// Empty for a plain app with nothing more to say
	Why      string
	Location string
}

type SystemGroup struct {
	Key   string
	Title string
	Why   string
}

// Pure classification rules, so origins can be computed and tested without the OS.
// The service is nil for a process the service manager does not know
type Rules struct {
	AdopterName   string
	AppOf         func(process proc.Info, service *ServiceInfo) *AppInfo
	SystemGroupOf func(process proc.Info, service *ServiceInfo) *SystemGroup
}

type SwapUsage struct {
	UsedBytes int64
	// Zero where swap files grow on demand
	TotalBytes int64
	// Swap that grows into free disk space (macOS) instead of having a fixed size (Linux)
	Growable bool
}

// Totals since boot in bytes, so two reads a second apart give a rate
type MemoryCounters struct {
	SwapIns  int64
	SwapOuts int64
}

// The system's own verdict on how hard it works to fit everything into memory
type MemoryPressure string

const (
	// The system gives no verdict (Linux), or it could not be read
	PressureUnknown  MemoryPressure = ""
	PressureNormal   MemoryPressure = "normal"
	PressureWarning  MemoryPressure = "warning"
	PressureCritical MemoryPressure = "critical"
)

// Pointers are nil when the platform could not report the figure
type MemoryUsage struct {
	UsedBytes  *int64
	TotalBytes int64
	// RAM taken by compressed memory, part of UsedBytes; nil without a compressor (Linux)
	CompressedBytes *int64
	Swap            *SwapUsage
	Counters        *MemoryCounters
	Pressure        MemoryPressure
}

type Platform interface {
	Rules() Rules
	ReadProcesses() ([]proc.Info, error)
	// Detailed also resolves definitions (plists, unit files), which is slower
	ReadServices(processes []proc.Info, detailed bool) map[int]ServiceInfo
	// Processes that adopt orphans: pid 1, and per-user service managers on Linux
	AdopterPIDs(processes []proc.Info) map[int]bool
	ReadCwds(processes []proc.Info) map[int]string
	ReadListeningPorts(processes []proc.Info) map[int][]int
	ReadMemoryUsage() MemoryUsage
	// Threads that want a core right now, including those running; false while that is not known yet
	ReadRunQueue() (int, bool)
	// Mount point of the volume swap lives on, or shares free space with
	SwapVolume() string
}

// DiskFree is the space available to regular users, the same figure `df` shows
func DiskFree(volume string) (int64, bool) {
	var stats syscall.Statfs_t
	if err := syscall.Statfs(volume, &stats); err != nil {
		return 0, false
	}
	// The field types differ between macOS and Linux
	return int64(stats.Bavail) * int64(stats.Bsize), true //nolint:unconvert
}

func hasAnyPrefix(value string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	return false
}

// Like parseInt: the digits a text starts with, ignoring what follows ("1024 kB")
func leadingInt(text string) (int64, bool) {
	text = strings.TrimSpace(text)
	end := 0
	for end < len(text) && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	var value int64
	for _, digit := range text[:end] {
		value = value*10 + int64(digit-'0')
	}
	return value, true
}
