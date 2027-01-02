package platform

import (
	"path"
	"regexp"
	"strings"

	"github.com/brachkow/whyslow/internal/proc"
)

const kthreaddPID = 2

var dockerScope = regexp.MustCompile(`^docker-([\da-f]+)\.scope$`)

type UnitFile struct {
	File string
	// Shipped by the distribution rather than written by the admin or the user
	Vendor bool
}

type ServiceContext struct {
	Unit    CgroupUnit
	Command string
	// Nil when no unit file was looked up or found
	UnitFile *UnitFile
	AppName  string
}

func LinuxService(context ServiceContext) *ServiceInfo {
	unit := context.Unit
	if applicationID := ParseAppUnit(unit.Unit); applicationID != "" {
		appName := context.AppName
		if appName == "" {
			appName = applicationID
		}
		return &ServiceInfo{Label: unit.Unit, Kind: App, Why: "app " + applicationID, AppName: appName}
	}

	if container := dockerScope.FindStringSubmatch(unit.Unit); container != nil {
		id := container[1]
		return &ServiceInfo{Label: unit.Unit, Kind: Daemon, Why: "Docker container " + id[:min(12, len(id))]}
	}

	if !strings.HasSuffix(unit.Unit, ".service") {
		return nil
	}
	service := &ServiceInfo{Label: unit.Unit, Kind: Daemon, System: isLinuxSystemPath(context.Command), Why: "systemd service " + unit.Unit}
	if unit.UserManager {
		service.Kind = Agent
		service.Why = "systemd user service " + unit.Unit
	}
	if context.UnitFile != nil {
		service.System = context.UnitFile.Vendor
		service.Location = context.UnitFile.File
	}
	return service
}

var snapPath = regexp.MustCompile(`^/snap/([^/]+)/`)

func NewLinuxRules(myUID int) Rules {
	return Rules{
		AdopterName: "systemd",

		AppOf: func(process proc.Info, service *ServiceInfo) *AppInfo {
			if service != nil && service.Kind == App {
				name := service.AppName
				if name == "" {
					name = service.Label
				}
				return &AppInfo{Key: "app:" + name, Name: name}
			}
			if snap := snapPath.FindStringSubmatch(process.Command); snap != nil {
				return &AppInfo{Key: "app:" + snap[1], Name: snap[1], Why: "Snap app", Location: "/snap/" + snap[1]}
			}
			return nil
		},

		SystemGroupOf: func(process proc.Info, service *ServiceInfo) *SystemGroup {
			if process.PID == kthreaddPID || process.PPID == kthreaddPID {
				return &SystemGroup{Key: "system:kernel", Title: "kernel threads", Why: "Linux kernel workers"}
			}

			description, described := describeLinuxProcess(process.Name)
			systemBinary := isLinuxSystemPath(process.Command) && (process.UID != myUID || isLinuxHelperPath(process.Command))
			isSystem := (service != nil && service.System) || systemBinary || (described && process.UID != myUID)
			if !isSystem {
				return nil
			}

			why := "system component from " + path.Dir(process.Command)
			if service != nil {
				why = service.Why
			}
			if described {
				why = description
			}
			return &SystemGroup{Key: "system:" + process.Name, Title: process.Name, Why: why}
		},
	}
}
