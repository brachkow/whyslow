package platform_test

import (
	"testing"

	"github.com/brachkow/whyslow/internal/platform"
	"github.com/brachkow/whyslow/internal/proc"
)

// The app name, or "" when the process belongs to no app
func darwinAppName(command string) string {
	app := platform.DarwinRules.AppOf(makeProcess(withCommand(command)), nil)
	if app == nil {
		return ""
	}
	return app.Name
}

func TestDarwinRulesAppOf(t *testing.T) {
	outermost := []struct {
		command string
		want    string
	}{
		{"/Applications/Firefox.app/Contents/MacOS/firefox", "Firefox"},
		{"/Applications/Google Chrome.app/Contents/Frameworks/Helper.app/Contents/MacOS/Helper", "Google Chrome"},
		{"/Applications/Utilities/Terminal.app/Contents/MacOS/Terminal", "Terminal"},
		{"/System/Applications/Mail.app/Contents/MacOS/Mail", "Mail"},
	}

	for _, test := range outermost {
		t.Run("finds the outermost app in "+test.command, func(t *testing.T) {
			got := darwinAppName(test.command)

			if got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}

	t.Run("ignores bundles outside Applications folders", func(t *testing.T) {
		process := makeProcess(withCommand("/System/Library/CoreServices/Dock.app/Contents/MacOS/Dock"))

		got := platform.DarwinRules.AppOf(process, nil)

		if got != nil {
			t.Errorf("got %+v, want nil", *got)
		}
	})

	t.Run("recognizes iOS Simulator runtimes", func(t *testing.T) {
		got := darwinAppName("/Library/Developer/CoreSimulator/Volumes/iOS/x.simruntime/Contents/Resources/RuntimeRoot/usr/libexec/foo")

		if got != "iOS Simulator" {
			t.Errorf("got %q, want %q", got, "iOS Simulator")
		}
	})
}

func TestBuildDarwinServices(t *testing.T) {
	plist := platform.LaunchdPlist{Label: "com.vendor.sync", Program: "/opt/vendor/syncd", Path: "/Library/LaunchDaemons/com.vendor.sync.plist", Kind: platform.Daemon, RunAtLoad: false}
	withPID := func(pid int) func(*proc.Info) {
		return func(process *proc.Info) { process.PID = pid }
	}

	t.Run("matches root daemons to their plist by program path", func(t *testing.T) {
		daemon := makeProcess(withPID(30), withCommand("/opt/vendor/syncd"))

		service, found := platform.BuildDarwinServices([]proc.Info{daemon}, map[int]string{}, []platform.LaunchdPlist{plist})[30]

		if !found {
			t.Fatal("pid 30 has no service")
		}
		if service.Label != "com.vendor.sync" || service.Kind != platform.Daemon || service.System {
			t.Errorf("got %+v, want label com.vendor.sync, kind daemon, not system", service)
		}
	})

	t.Run("treats application.* jobs as app launches", func(t *testing.T) {
		app := makeProcess(withPID(31))
		jobs := map[int]string{31: "application.org.mozilla.firefox.1.2"}

		service, found := platform.BuildDarwinServices([]proc.Info{app}, jobs, nil)[31]

		if !found {
			t.Fatal("pid 31 has no service")
		}
		if service.Kind != platform.App {
			t.Errorf("Kind = %q, want %q", service.Kind, platform.App)
		}
	})

	t.Run("marks com.apple jobs as part of the system", func(t *testing.T) {
		agent := makeProcess(withPID(32))
		jobs := map[int]string{32: "com.apple.Finder"}

		service, found := platform.BuildDarwinServices([]proc.Info{agent}, jobs, nil)[32]

		if !found {
			t.Fatal("pid 32 has no service")
		}
		if !service.System {
			t.Error("System = false, want true")
		}
	})

	t.Run("ignores processes launchd does not know", func(t *testing.T) {
		unknown := makeProcess(withPID(33))

		services := platform.BuildDarwinServices([]proc.Info{unknown}, map[int]string{}, nil)

		if len(services) != 0 {
			t.Errorf("got %v, want no services", services)
		}
	})
}
