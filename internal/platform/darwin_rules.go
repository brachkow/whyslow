package platform

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/brachkow/whyslow/internal/proc"
)

type LaunchdPlist struct {
	Label string
	// Empty when the plist names no program
	Program   string
	Path      string
	Kind      ServiceKind
	RunAtLoad bool
}

func describePlist(plist LaunchdPlist) string {
	kind := "LaunchDaemon"
	if plist.Kind == Agent {
		kind = "LaunchAgent"
	}
	starts := ""
	if plist.RunAtLoad {
		starts = ", starts at boot/login"
	}
	return fmt.Sprintf("%s %s%s", kind, plist.Label, starts)
}

func plistService(plist LaunchdPlist) ServiceInfo {
	return ServiceInfo{
		Label:    plist.Label,
		Kind:     plist.Kind,
		System:   strings.HasPrefix(plist.Label, "com.apple."),
		Why:      describePlist(plist),
		Location: plist.Path,
	}
}

func labelService(label string) ServiceInfo {
	system := strings.HasPrefix(label, "com.apple.")
	kind, why := Agent, "launchd job "+label
	if strings.HasPrefix(label, "application.") {
		kind = App
	}
	if system {
		why = "macOS service " + label
	}
	return ServiceInfo{Label: label, Kind: kind, System: system, Why: why}
}

// BuildDarwinServices matches processes to launchd jobs.
// The user's launchd domain lists its own jobs; system daemons are matched to their plists by program path
func BuildDarwinServices(processes []proc.Info, jobs map[int]string, plists []LaunchdPlist) map[int]ServiceInfo {
	plistByLabel := map[string]LaunchdPlist{}
	plistByProgram := map[string]LaunchdPlist{}
	for _, plist := range plists {
		plistByLabel[plist.Label] = plist
		if plist.Program != "" {
			plistByProgram[plist.Program] = plist
		}
	}

	services := map[int]ServiceInfo{}
	for _, process := range processes {
		label, hasLabel := jobs[process.PID]
		plist, found := plistByLabel[label]
		if !hasLabel || !found {
			plist, found = plistByProgram[process.Command]
		}
		if found {
			services[process.PID] = plistService(plist)
			continue
		}
		if hasLabel {
			services[process.PID] = labelService(label)
		}
	}
	return services
}

var (
	appRegex    = regexp.MustCompile(`/Applications/(?:[^/]*/)*?([^/]+)\.app(?:/|$)`)
	bundleRegex = regexp.MustCompile(`/([^/]+)\.(framework|dext|bundle|xpc)/`)
)

func isSimulator(process proc.Info) bool {
	return process.Name == "launchd_sim" || strings.Contains(process.Command, ".simruntime/") || strings.Contains(process.Command, "/CoreSimulator/")
}

var DarwinRules = Rules{
	AdopterName: "launchd",

	AppOf: func(process proc.Info, _ *ServiceInfo) *AppInfo {
		if isSimulator(process) {
			return &AppInfo{Key: "app:iOS Simulator", Name: "iOS Simulator", Why: "simulated devices booted from Xcode"}
		}
		match := appRegex.FindStringSubmatch(process.Command)
		if match == nil {
			return nil
		}
		name := match[1]
		return &AppInfo{Key: "app:" + name, Name: name, Location: process.Command[:strings.Index(process.Command, ".app")+4]}
	},

	SystemGroupOf: func(process proc.Info, service *ServiceInfo) *SystemGroup {
		if !isMacosPath(process.Command) {
			return nil
		}
		why := "macOS component from " + path.Dir(process.Command)
		if bundle := bundleRegex.FindStringSubmatch(process.Command); bundle != nil {
			why = fmt.Sprintf("part of %s %s", bundle[1], bundle[2])
		}
		if service != nil {
			why = "macOS service " + service.Label
		}
		if description, described := describeMacosProcess(process.Name); described {
			why = description
		}
		return &SystemGroup{Key: "system:" + process.Name, Title: process.Name, Why: why}
	},
}
