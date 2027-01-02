package platform_test

import (
	"slices"
	"testing"

	"github.com/brachkow/whyslow/internal/origin"
	"github.com/brachkow/whyslow/internal/platform"
	"github.com/brachkow/whyslow/internal/proc"
)

var linuxRules = platform.NewLinuxRules(myUID)

// A service context with defaults for the test to override
func serviceOf(unit string, overrides ...func(*platform.ServiceContext)) *platform.ServiceInfo {
	context := platform.ServiceContext{Unit: platform.CgroupUnit{Unit: unit}, Command: "/usr/bin/tool"}
	for _, override := range overrides {
		override(&context)
	}
	return platform.LinuxService(context)
}

func inUserManager(context *platform.ServiceContext) {
	context.Unit.UserManager = true
}

func withAppName(name string) func(*platform.ServiceContext) {
	return func(context *platform.ServiceContext) { context.AppName = name }
}

func withServiceCommand(command string) func(*platform.ServiceContext) {
	return func(context *platform.ServiceContext) { context.Command = command }
}

func withUnitFile(file string, vendor bool) func(*platform.ServiceContext) {
	return func(context *platform.ServiceContext) {
		context.UnitFile = &platform.UnitFile{File: file, Vendor: vendor}
	}
}

func TestLinuxService(t *testing.T) {
	t.Run("turns desktop app scopes into apps named after their .desktop entry", func(t *testing.T) {
		got := serviceOf("app-flatpak-org.telegram.desktop-123.scope", inUserManager, withAppName("Telegram Desktop"))

		if got == nil {
			t.Fatal("got nil")
		}
		if got.Kind != platform.App || got.AppName != "Telegram Desktop" {
			t.Errorf("got kind %q, app name %q, want app, Telegram Desktop", got.Kind, got.AppName)
		}
	})

	t.Run("falls back to the application id without a .desktop entry", func(t *testing.T) {
		got := serviceOf("app-gnome-firefox-3421.scope", inUserManager)

		if got == nil {
			t.Fatal("got nil")
		}
		if got.AppName != "firefox" {
			t.Errorf("AppName = %q, want %q", got.AppName, "firefox")
		}
	})

	t.Run("treats user services as agents", func(t *testing.T) {
		got := serviceOf("syncthing.service", inUserManager, withServiceCommand("/home/me/bin/syncthing"))

		if got == nil {
			t.Fatal("got nil")
		}
		if got.Kind != platform.Agent || got.System || got.Why != "systemd user service syncthing.service" {
			t.Errorf("got %+v, want an agent outside the system with why %q", *got, "systemd user service syncthing.service")
		}
	})

	t.Run("treats units shipped by the distribution as part of the system", func(t *testing.T) {
		got := serviceOf("ssh.service", withUnitFile("/usr/lib/systemd/system/ssh.service", true))

		if got == nil {
			t.Fatal("got nil")
		}
		if got.Kind != platform.Daemon || !got.System || got.Location != "/usr/lib/systemd/system/ssh.service" {
			t.Errorf("got %+v, want a system daemon located at its unit file", *got)
		}
	})

	t.Run("treats units the admin installed as third-party", func(t *testing.T) {
		got := serviceOf("myapp.service", withUnitFile("/etc/systemd/system/myapp.service", false))

		if got == nil {
			t.Fatal("got nil")
		}
		if got.System {
			t.Error("System = true, want false")
		}
	})

	t.Run("names Docker containers", func(t *testing.T) {
		got := serviceOf("docker-4f3a9b2c1d0e8f7a6b5c4d3e2f1a0b9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a.scope")

		if got == nil {
			t.Fatal("got nil")
		}
		if got.Why != "Docker container 4f3a9b2c1d0e" {
			t.Errorf("Why = %q, want %q", got.Why, "Docker container 4f3a9b2c1d0e")
		}
	})

	t.Run("ignores login session scopes", func(t *testing.T) {
		got := serviceOf("session-2.scope")

		if got != nil {
			t.Errorf("got %+v, want nil", *got)
		}
	})
}

func TestNewLinuxRules(t *testing.T) {
	t.Run("groups all kernel threads together", func(t *testing.T) {
		worker := makeProcess(func(process *proc.Info) {
			process.PID, process.PPID, process.UID = 55, 2, 0
			process.Name, process.Command = "kworker/0:1", "kworker/0:1"
		})

		got := linuxRules.SystemGroupOf(worker, nil)

		if got == nil {
			t.Fatal("got nil")
		}
		if got.Key != "system:kernel" {
			t.Errorf("Key = %q, want %q", got.Key, "system:kernel")
		}
	})

	t.Run("describes well-known system daemons", func(t *testing.T) {
		journald := makeProcess(func(process *proc.Info) {
			process.UID = 0
			process.Name, process.Command = "systemd-journald", "/usr/lib/systemd/systemd-journald"
		})

		got := linuxRules.SystemGroupOf(journald, nil)

		if got == nil {
			t.Fatal("got nil")
		}
		if got.Why != "system log" {
			t.Errorf("Why = %q, want %q", got.Why, "system log")
		}
	})

	t.Run("keeps the user's own tools from /usr/bin out of the system section", func(t *testing.T) {
		vim := makeProcess(func(process *proc.Info) {
			process.Name, process.Command = "vim", "/usr/bin/vim"
		})

		got := linuxRules.SystemGroupOf(vim, nil)

		if got != nil {
			t.Errorf("got %+v, want nil", *got)
		}
	})

	t.Run("counts desktop helpers the user runs from /usr/libexec as system", func(t *testing.T) {
		gvfs := makeProcess(func(process *proc.Info) {
			process.Name, process.Command = "gvfsd", "/usr/libexec/gvfsd"
		})

		got := linuxRules.SystemGroupOf(gvfs, nil)

		if got == nil {
			t.Fatal("got nil")
		}
		if want := "virtual file systems for apps (network shares, trash)"; got.Why != want {
			t.Errorf("Why = %q, want %q", got.Why, want)
		}
	})

	t.Run("recognizes Snap apps by their path", func(t *testing.T) {
		spotify := makeProcess(withCommand("/snap/spotify/80/usr/share/spotify/spotify"))

		got := linuxRules.AppOf(spotify, nil)

		if got == nil {
			t.Fatal("got nil")
		}
		if got.Name != "spotify" {
			t.Errorf("Name = %q, want %q", got.Name, "spotify")
		}
	})
}

func TestBuildGroupsOnLinux(t *testing.T) {
	systemd := func(pid, ppid, uid int) proc.Analyzed {
		return makeAnalyzed(func(process *proc.Info) {
			process.PID, process.PPID, process.UID = pid, ppid, uid
			process.Name, process.Command, process.Stat = "systemd", "/usr/lib/systemd/systemd", "Ss"
		})
	}
	init := systemd(1, 0, 0)
	userManager := systemd(900, 1, myUID)

	// The group that holds the process with this pid
	groupOf := func(t *testing.T, processes []proc.Analyzed, pid int, services map[int]platform.ServiceInfo) proc.Group {
		t.Helper()
		groups := origin.BuildGroups(origin.Input{
			Processes:    slices.Concat([]proc.Analyzed{init, userManager}, processes),
			MyUID:        myUID,
			Home:         "/home/me",
			Services:     services,
			AdopterPIDs:  map[int]bool{1: true, 900: true},
			Cwds:         map[int]string{},
			ProjectRoots: map[string]string{},
			Ports:        map[int][]int{},
			Rules:        linuxRules,
		})
		for _, group := range groups {
			if slices.ContainsFunc(group.Processes, func(process proc.Analyzed) bool { return process.PID == pid }) {
				return group
			}
		}
		t.Fatalf("no group holds pid %d", pid)
		return proc.Group{}
	}
	mustService := func(t *testing.T, service *platform.ServiceInfo) platform.ServiceInfo {
		t.Helper()
		if service == nil {
			t.Fatal("the unit is not a service")
		}
		return *service
	}
	userProcess := func(pid, ppid int, name, command string) proc.Analyzed {
		return makeAnalyzed(func(process *proc.Info) {
			process.PID, process.PPID = pid, ppid
			process.Name, process.Command = name, command
		})
	}

	t.Run("groups every process of a desktop app scope into the app", func(t *testing.T) {
		firefox := userProcess(10, 900, "", "/usr/lib/firefox/firefox")
		content := userProcess(11, 10, "", "/usr/lib/firefox/firefox")
		scope := mustService(t, serviceOf("app-gnome-firefox-10.scope", inUserManager, withAppName("Firefox")))

		group := groupOf(t, []proc.Analyzed{firefox, content}, 11, map[int]platform.ServiceInfo{10: scope, 11: scope})

		pids := []int{}
		for _, process := range group.Processes {
			pids = append(pids, process.PID)
		}
		if group.Section != proc.Apps || group.Title != "Firefox" || !slices.Equal(pids, []int{10, 11}) {
			t.Errorf("got section %q, title %q, pids %v, want apps, Firefox, [10 11]", group.Section, group.Title, pids)
		}
	})

	t.Run("does not treat children of systemd --user as part of the user manager", func(t *testing.T) {
		tool := userProcess(20, 900, "tool", "/home/me/bin/tool")

		group := groupOf(t, []proc.Analyzed{tool}, 20, map[int]platform.ServiceInfo{})

		if group.Why != "started by systemd" {
			t.Errorf("Why = %q, want %q", group.Why, "started by systemd")
		}
	})

	t.Run("shows third-party user services as background agents", func(t *testing.T) {
		syncthing := makeAnalyzed(func(process *proc.Info) {
			process.PID, process.PPID, process.Stat = 30, 900, "Ss"
			process.Command = "/home/me/bin/syncthing"
		})
		service := mustService(t, serviceOf("syncthing.service", inUserManager, withServiceCommand(syncthing.Command)))

		group := groupOf(t, []proc.Analyzed{syncthing}, 30, map[int]platform.ServiceInfo{30: service})

		if group.Section != proc.Background || group.Why != "systemd user service syncthing.service" {
			t.Errorf("got section %q, why %q, want background, %q", group.Section, group.Why, "systemd user service syncthing.service")
		}
	})

	t.Run("keeps vendor services in the system section", func(t *testing.T) {
		pipewire := userProcess(40, 900, "pipewire", "/usr/bin/pipewire")
		service := mustService(t, serviceOf("pipewire.service", inUserManager, withUnitFile("/usr/lib/systemd/user/pipewire.service", true)))

		group := groupOf(t, []proc.Analyzed{pipewire}, 40, map[int]platform.ServiceInfo{40: service})

		if group.Section != proc.System || group.Why != "audio and video streams" {
			t.Errorf("got section %q, why %q, want system, %q", group.Section, group.Why, "audio and video streams")
		}
	})
}
