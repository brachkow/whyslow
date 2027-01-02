package origin_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/brachkow/whyslow/internal/analyze"
	"github.com/brachkow/whyslow/internal/origin"
	"github.com/brachkow/whyslow/internal/platform"
	"github.com/brachkow/whyslow/internal/proc"
)

const (
	myUID = 501
	home  = "/Users/me"
)

var nextPID = 1000

// makeAnalyzed returns an idle background process of the current user.
// The pid, group, name, command and arguments follow from the overrides when those leave them unset
func makeAnalyzed(overrides ...func(*proc.Analyzed)) proc.Analyzed {
	process := proc.Analyzed{
		Info:  proc.Info{PPID: 500, UID: myUID, User: "me", RSSKb: 2048, ElapsedSec: 60, Stat: "S", TTY: "??"},
		Flags: []proc.Flag{},
	}
	for _, override := range overrides {
		override(&process)
	}
	if process.PID == 0 {
		nextPID++
		process.PID = nextPID
	}
	if process.PGID == 0 {
		process.PGID = process.PID
	}
	if process.Name == "" {
		process.Name = fmt.Sprintf("tool%d", process.PID)
	}
	if process.Command == "" {
		process.Command = "/usr/local/bin/" + process.Name
	}
	if process.Args == "" {
		process.Args = process.Name + " run"
	}
	return process
}

// What launchd knows: the label of each running job, and the plists found on disk
type launchdState struct {
	jobs   map[int]string
	plists []platform.LaunchdPlist
}

func makeLaunchd() proc.Analyzed {
	return makeAnalyzed(func(p *proc.Analyzed) {
		p.PID, p.PPID, p.UID, p.Command, p.Name, p.Stat = 1, 0, 0, "/sbin/launchd", "launchd", "Ss"
	})
}

// Origins are exercised with the macOS rules; launchd jobs and plists become services like on a real Mac
func makeInput(processes []proc.Analyzed, state launchdState, overrides ...func(*origin.Input)) origin.Input {
	infos := make([]proc.Info, 0, len(processes))
	for _, process := range processes {
		infos = append(infos, process.Info)
	}
	input := origin.Input{
		Processes:    append([]proc.Analyzed{makeLaunchd()}, processes...),
		MyUID:        myUID,
		Home:         home,
		Services:     platform.BuildDarwinServices(infos, state.jobs, state.plists),
		AdopterPIDs:  map[int]bool{1: true},
		Cwds:         map[int]string{},
		ProjectRoots: map[string]string{},
		Ports:        map[int][]int{},
		Rules:        platform.DarwinRules,
	}
	for _, override := range overrides {
		override(&input)
	}
	return input
}

func groupOf(groups []proc.Group, pid int) (proc.Group, bool) {
	for _, group := range groups {
		if slices.ContainsFunc(group.Processes, func(process proc.Analyzed) bool { return process.PID == pid }) {
			return group, true
		}
	}
	return proc.Group{}, false
}

func mustGroupOf(t *testing.T, groups []proc.Group, pid int) proc.Group {
	t.Helper()
	group, found := groupOf(groups, pid)
	if !found {
		t.Fatalf("no group holds pid %d", pid)
	}
	return group
}

func getGroup(t *testing.T, processes []proc.Analyzed, pid int, state launchdState, overrides ...func(*origin.Input)) proc.Group {
	t.Helper()
	return mustGroupOf(t, origin.BuildGroups(makeInput(processes, state, overrides...)), pid)
}

func pidsOf(processes []proc.Analyzed) []int {
	pids := []int{}
	for _, process := range processes {
		pids = append(pids, process.PID)
	}
	return pids
}

func makeGroup(overrides ...func(*proc.Group)) proc.Group {
	group := proc.Group{ID: "id", Section: proc.System, Title: "title", Processes: []proc.Analyzed{}, Ports: []int{}, Flags: []proc.Flag{}}
	for _, override := range overrides {
		override(&group)
	}
	return group
}

func TestShortCommand(t *testing.T) {
	cases := []struct {
		name    string
		command string
		args    string
		want    string
	}{
		{
			name:    "drops the directory of an executable path with spaces",
			command: "/Library/Application Support/Tool/node",
			args:    "/Library/Application Support/Tool/node plugin.js",
			want:    "node plugin.js",
		},
		{
			name:    "shortens paths inside flags",
			command: "node",
			args:    "node --env-file=/Users/me/app/.env run.mts",
			want:    "node --env-file=.env run.mts",
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			process := makeAnalyzed(func(p *proc.Analyzed) { p.Command, p.Name, p.Args = test.command, "node", test.args })

			got := origin.ShortCommand(process.Info)

			if got != test.want {
				t.Errorf("ShortCommand = %q, want %q", got, test.want)
			}
		})
	}

	t.Run("truncates long commands", func(t *testing.T) {
		process := makeAnalyzed(func(p *proc.Analyzed) {
			p.Command, p.Name, p.Args = "grep", "grep", "grep "+strings.Repeat("x", 100)
		})

		got := origin.ShortCommand(process.Info)

		if length := utf8.RuneCountInString(got); length != 40 {
			t.Errorf("ShortCommand = %q, %d characters long, want 40", got, length)
		}
	})
}

func TestApps(t *testing.T) {
	t.Run("puts all helpers of an app into one group", func(t *testing.T) {
		main := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Command = 10, 1, "/Applications/Firefox.app/Contents/MacOS/firefox"
		})
		helper := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Command = 11, 10, "/Applications/Firefox.app/Contents/MacOS/plugin-container.app/Contents/MacOS/plugin-container"
		})

		groups := origin.BuildGroups(makeInput([]proc.Analyzed{main, helper}, launchdState{}))

		if got, want := mustGroupOf(t, groups, 11).ID, mustGroupOf(t, groups, 10).ID; got != want {
			t.Errorf("helper is in group %q, the app in %q", got, want)
		}
	})

	t.Run("reports how long the oldest process has been running", func(t *testing.T) {
		main := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Command, p.ElapsedSec = 10, 1, "/Applications/Firefox.app/Contents/MacOS/firefox", 7200
		})
		helper := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Command, p.ElapsedSec = 11, 10, "/Applications/Firefox.app/Contents/MacOS/helper", 60
		})

		group := getGroup(t, []proc.Analyzed{main, helper}, 10, launchdState{})

		if group.ElapsedSec != 7200 {
			t.Errorf("ElapsedSec = %v, want 7200", group.ElapsedSec)
		}
	})

	t.Run("names the busiest helper", func(t *testing.T) {
		main := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Command, p.CPUPercent = 10, 1, "/Applications/Firefox.app/Contents/MacOS/firefox", 2
		})
		helper := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Name, p.Command, p.CPUPercent = 11, 10, "plugin-container", "/Applications/Firefox.app/Contents/MacOS/plugin-container", 40
		})

		group := getGroup(t, []proc.Analyzed{main, helper}, 10, launchdState{})

		if want := "app, busiest: plugin-container"; group.Why != want {
			t.Errorf("Why = %q, want %q", group.Why, want)
		}
	})

	t.Run("adopts children started by an app from outside its bundle", func(t *testing.T) {
		app := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Command = 10, 1, "/Applications/Ghostty.app/Contents/MacOS/ghostty"
		})
		shell := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Name, p.Command = 11, 10, "fish", "/opt/homebrew/bin/fish"
		})

		group := getGroup(t, []proc.Analyzed{app, shell}, 11, launchdState{})

		if want := "app:Ghostty"; group.ID != want {
			t.Errorf("ID = %q, want %q", group.ID, want)
		}
	})

	t.Run("groups iOS Simulator processes together", func(t *testing.T) {
		sim := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Name, p.Command = 10, 1, "launchd_sim", "launchd_sim"
		})
		springboard := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Command = 11, 10, "/Library/Developer/CoreSimulator/Volumes/iOS/RuntimeRoot/Applications/MobileSafari.app/MobileSafari"
		})

		group := getGroup(t, []proc.Analyzed{sim, springboard}, 11, launchdState{})

		if want := "app:iOS Simulator"; group.ID != want {
			t.Errorf("ID = %q, want %q", group.ID, want)
		}
	})
}

func TestProjects(t *testing.T) {
	terminal := makeAnalyzed(func(p *proc.Analyzed) {
		p.PID, p.PPID, p.Command = 10, 1, "/Applications/Ghostty.app/Contents/MacOS/ghostty"
	})
	shell := makeAnalyzed(func(p *proc.Analyzed) {
		p.PID, p.PPID, p.Name, p.Command, p.Args = 11, 10, "-fish", "-fish", "-fish"
	})
	pnpm := makeAnalyzed(func(p *proc.Analyzed) {
		p.PID, p.PPID, p.Name, p.Command, p.Args = 12, 11, "pnpm", "pnpm", "pnpm dev"
	})
	vite := makeAnalyzed(func(p *proc.Analyzed) {
		p.PID, p.PPID, p.Name, p.Command, p.Args = 13, 12, "node", "node", "node /Users/me/Projects/site/node_modules/.bin/vite"
	})
	cwd := home + "/Projects/site/packages/web"
	inProject := func(input *origin.Input) {
		input.Cwds = map[int]string{11: cwd, 12: cwd, 13: cwd}
		input.ProjectRoots = map[string]string{cwd: home + "/Projects/site"}
		input.Ports = map[int][]int{13: {5173}}
	}
	// The same project, where only pid 20 runs in it
	onlyPid20 := func(input *origin.Input) {
		inProject(input)
		input.Cwds = map[int]string{20: cwd}
	}
	getProject := func(t *testing.T) proc.Group {
		t.Helper()
		return getGroup(t, []proc.Analyzed{terminal, shell, pnpm, vite}, 13, launchdState{}, inProject)
	}

	t.Run("groups processes by the repository they run in", func(t *testing.T) {
		project := getProject(t)

		if got, want := pidsOf(project.Processes), []int{11, 12, 13}; !slices.Equal(got, want) {
			t.Errorf("pids = %v, want %v", got, want)
		}
	})

	t.Run("names the project after its root folder", func(t *testing.T) {
		project := getProject(t)

		if want := "site"; project.Title != want {
			t.Errorf("Title = %q, want %q", project.Title, want)
		}
	})

	t.Run("explains which command runs and which app started it", func(t *testing.T) {
		project := getProject(t)

		if want := "`pnpm dev` from Ghostty"; project.Why != want {
			t.Errorf("Why = %q, want %q", project.Why, want)
		}
	})

	t.Run("collects listening ports", func(t *testing.T) {
		project := getProject(t)

		if want := []int{5173}; !slices.Equal(project.Ports, want) {
			t.Errorf("Ports = %v, want %v", project.Ports, want)
		}
	})

	t.Run("says a project has only idle shells", func(t *testing.T) {
		group := getGroup(t, []proc.Analyzed{terminal, shell}, 11, launchdState{}, inProject)

		if want := "idle shells from Ghostty"; group.Why != want {
			t.Errorf("Why = %q, want %q", group.Why, want)
		}
	})

	t.Run("marks project processes whose launcher is gone as detached", func(t *testing.T) {
		server := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Stat, p.Name, p.Command, p.Args = 20, 1, "Ss", "server", "server", "server"
		})

		group := getGroup(t, []proc.Analyzed{server}, 20, launchdState{}, onlyPid20)

		if want := "`server` detached"; group.Why != want {
			t.Errorf("Why = %q, want %q", group.Why, want)
		}
	})

	t.Run("ignores projects for processes of other users", func(t *testing.T) {
		rootProcess := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.UID, p.Command = 20, 1, 0, "/opt/tool"
		})

		group := getGroup(t, []proc.Analyzed{rootProcess}, 20, launchdState{}, onlyPid20)

		if group.Section == proc.Projects {
			t.Errorf("Section = %q, want anything but projects", group.Section)
		}
	})
}

func TestLeftovers(t *testing.T) {
	orphan := makeAnalyzed(func(p *proc.Analyzed) {
		p.PID, p.PPID, p.Name, p.Command, p.Args = 20, 1, "node", "node", "node watch.js"
		p.Flags = []proc.Flag{{Kind: proc.Orphan, Reason: "parent exited"}}
	})
	child := makeAnalyzed(func(p *proc.Analyzed) {
		p.PID, p.PPID, p.Name, p.Command = 21, 20, "esbuild", "/Applications/Tool.app/esbuild"
	})

	t.Run("keeps the whole leftover tree together, even app binaries", func(t *testing.T) {
		group := getGroup(t, []proc.Analyzed{orphan, child}, 21, launchdState{})

		if want := "leftover:20"; group.ID != want {
			t.Errorf("ID = %q, want %q", group.ID, want)
		}
	})

	t.Run("describes what the leftover was and where it ran", func(t *testing.T) {
		cwd := home + "/Projects/site"
		inProject := func(input *origin.Input) {
			input.Cwds = map[int]string{20: cwd}
			input.ProjectRoots = map[string]string{cwd: cwd}
		}

		group := getGroup(t, []proc.Analyzed{orphan}, 20, launchdState{}, inProject)

		if want := "`node watch.js` in project site"; group.Why != want {
			t.Errorf("Why = %q, want %q", group.Why, want)
		}
	})

	t.Run("counts children", func(t *testing.T) {
		group := getGroup(t, []proc.Analyzed{orphan, child}, 20, launchdState{})

		if want := "`node watch.js`, with 1 children"; group.Why != want {
			t.Errorf("Why = %q, want %q", group.Why, want)
		}
	})
}

func TestZombies(t *testing.T) {
	lazygit := makeAnalyzed(func(p *proc.Analyzed) {
		p.PID, p.PPID, p.Name, p.Command = 70, 1, "lazygit", "/opt/homebrew/bin/lazygit"
	})
	makeZombie := func(pid int) proc.Analyzed {
		return makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Name, p.Command, p.Args, p.Stat = pid, 70, "<defunct>", "<defunct>", "<defunct>", "Z+"
			p.Flags = []proc.Flag{{Kind: proc.Stale, Reason: "zombie"}}
		})
	}

	t.Run("names the parent that never collected the zombie", func(t *testing.T) {
		group := getGroup(t, []proc.Analyzed{lazygit, makeZombie(71)}, 71, launchdState{})

		wantTitle := "zombie of lazygit"
		wantWhy := "exited, but lazygit (70) never collected it. Uses no memory, goes away when the parent exits"
		if group.Section != proc.Leftovers || group.Title != wantTitle || group.Why != wantWhy {
			t.Errorf("section = %q, title = %q, why = %q, want leftovers, %q, %q", group.Section, group.Title, group.Why, wantTitle, wantWhy)
		}
	})

	t.Run("groups zombies of the same parent", func(t *testing.T) {
		group := getGroup(t, []proc.Analyzed{lazygit, makeZombie(71), makeZombie(72)}, 71, launchdState{})

		wantTitle, wantPIDs := "2 zombies of lazygit", []int{71, 72}
		if got := pidsOf(group.Processes); group.Title != wantTitle || !slices.Equal(got, wantPIDs) {
			t.Errorf("title = %q, pids = %v, want %q, %v", group.Title, got, wantTitle, wantPIDs)
		}
	})

	t.Run("keeps the parent out of the zombie group", func(t *testing.T) {
		group := getGroup(t, []proc.Analyzed{lazygit, makeZombie(71)}, 70, launchdState{})

		if group.ID == "zombie:70" {
			t.Errorf("ID = %q, the parent must not join its zombies", group.ID)
		}
	})
}

func TestBackground(t *testing.T) {
	plist := platform.LaunchdPlist{
		Label:     "com.vendor.sync",
		Program:   "/opt/vendor/syncd",
		Path:      "/Library/LaunchDaemons/com.vendor.sync.plist",
		Kind:      platform.Daemon,
		RunAtLoad: true,
	}
	atHome := func(input *origin.Input) { input.Cwds = map[int]string{30: home} }

	cases := []struct {
		name      string
		process   proc.Analyzed
		state     launchdState
		overrides []func(*origin.Input)
		want      string
	}{
		{
			name: "explains root helpers by their LaunchDaemon plist",
			process: makeAnalyzed(func(p *proc.Analyzed) {
				p.PID, p.PPID, p.UID, p.Command, p.Name = 30, 1, 0, "/opt/vendor/syncd", "syncd"
			}),
			state: launchdState{plists: []platform.LaunchdPlist{plist}},
			want:  "LaunchDaemon com.vendor.sync, starts at boot/login",
		},
		{
			name: "names third-party launchd jobs without a plist",
			process: makeAnalyzed(func(p *proc.Analyzed) {
				p.PID, p.PPID, p.Stat, p.Command = 30, 1, "Ss", "/opt/tool/agent"
			}),
			state: launchdState{jobs: map[int]string{30: "dev.tool.agent"}},
			want:  "launchd job dev.tool.agent",
		},
		{
			name: "recognizes processes that daemonized themselves",
			process: makeAnalyzed(func(p *proc.Analyzed) {
				p.PID, p.PPID, p.Stat, p.Command = 30, 1, "Ss", "/opt/tool/muxd"
			}),
			overrides: []func(*origin.Input){atHome},
			want:      "detached from its terminal, started in ~",
		},
		{
			name: "labels other root processes as system-wide helpers",
			process: makeAnalyzed(func(p *proc.Analyzed) {
				p.PID, p.PPID, p.UID, p.User, p.Command = 30, 1, 0, "root", "/Library/PrivilegedHelperTools/helper"
			}),
			want: "system-wide helper, runs as root",
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			group := getGroup(t, []proc.Analyzed{test.process}, 30, test.state, test.overrides...)

			if group.Why != test.want {
				t.Errorf("Why = %q, want %q", group.Why, test.want)
			}
		})
	}
}

func TestSystem(t *testing.T) {
	cases := []struct {
		name    string
		process proc.Analyzed
		state   launchdState
		want    string
	}{
		{
			name: "uses the built-in description",
			process: makeAnalyzed(func(p *proc.Analyzed) {
				p.PID, p.PPID, p.UID, p.Name, p.Command = 40, 1, 0, "mds_stores", "/System/Library/Frameworks/CoreServices.framework/mds_stores"
			}),
			want: "Spotlight is indexing files",
		},
		{
			name: "falls back to the launchd label",
			process: makeAnalyzed(func(p *proc.Analyzed) {
				p.PID, p.PPID, p.Name, p.Command = 40, 1, "biomed", "/usr/libexec/biomed"
			}),
			state: launchdState{jobs: map[int]string{40: "com.apple.biomed"}},
			want:  "macOS service com.apple.biomed",
		},
		{
			name: "falls back to the framework the binary belongs to",
			process: makeAnalyzed(func(p *proc.Analyzed) {
				p.PID, p.PPID, p.UID, p.Name, p.Command = 40, 1, 0, "adid", "/System/Library/PrivateFrameworks/CoreADI.framework/adid"
			}),
			want: "part of CoreADI framework",
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			group := getGroup(t, []proc.Analyzed{test.process}, 40, test.state)

			if group.Why != test.want {
				t.Errorf("Why = %q, want %q", group.Why, test.want)
			}
		})
	}

	t.Run("merges same-named system processes", func(t *testing.T) {
		workers := []proc.Analyzed{}
		for _, pid := range []int{41, 42, 43} {
			workers = append(workers, makeAnalyzed(func(p *proc.Analyzed) {
				p.PID, p.PPID, p.UID, p.Name, p.Command = pid, 1, 0, "mdworker_shared", "/System/Library/mdworker_shared"
			}))
		}

		group := getGroup(t, workers, 41, launchdState{})

		if count := len(group.Processes); count != 3 {
			t.Errorf("group holds %d processes, want 3", count)
		}
	})
}

func TestAdopters(t *testing.T) {
	t.Run("keeps the init process out of projects even when it runs inside one", func(t *testing.T) {
		initProcess := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Name, p.Command = 1, 0, "tini", "/usr/local/bin/tini"
		})
		cwd := home + "/Projects/site"
		input := makeInput(nil, launchdState{}, func(input *origin.Input) {
			input.Processes = []proc.Analyzed{initProcess}
			input.Cwds = map[int]string{1: cwd}
			input.ProjectRoots = map[string]string{cwd: cwd}
		})

		group := mustGroupOf(t, origin.BuildGroups(input), 1)

		if want := "init process, adopts orphaned processes"; group.Section != proc.System || group.Why != want {
			t.Errorf("section = %q, why = %q, want system, %q", group.Section, group.Why, want)
		}
	})
}

func TestOther(t *testing.T) {
	t.Run("explains a process by its parent", func(t *testing.T) {
		parent := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Name, p.Command = 50, 1, "toolhost", "/opt/toolhost"
		})
		child := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Name, p.Command = 51, 50, "worker", "/opt/worker"
		})

		group := getGroup(t, []proc.Analyzed{parent, child}, 51, launchdState{})

		if want := "started by toolhost"; group.Why != want {
			t.Errorf("Why = %q, want %q", group.Why, want)
		}
	})

	t.Run("keeps children of background helpers in the helper group", func(t *testing.T) {
		helper := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.UID, p.User, p.Command = 50, 1, 0, "root", "/opt/helper"
		})
		child := makeAnalyzed(func(p *proc.Analyzed) {
			p.PID, p.PPID, p.Command = 51, 50, "/opt/worker"
		})

		groups := origin.BuildGroups(makeInput([]proc.Analyzed{helper, child}, launchdState{}))

		if got, want := mustGroupOf(t, groups, 51).ID, mustGroupOf(t, groups, 50).ID; got != want {
			t.Errorf("child is in group %q, the helper in %q", got, want)
		}
	})
}

func TestArrangeSections(t *testing.T) {
	t.Run("orders sections from leftovers to other", func(t *testing.T) {
		groups := []proc.Group{
			makeGroup(func(g *proc.Group) { g.Section, g.CPUPercent = proc.Other, 5 }),
			makeGroup(func(g *proc.Group) { g.Section = proc.Leftovers }),
			makeGroup(func(g *proc.Group) { g.Section, g.CPUPercent = proc.Apps, 5 }),
		}

		views := origin.ArrangeSections(groups, analyze.ByCPU, false)

		sections := []proc.Section{}
		for _, view := range views {
			sections = append(sections, view.Section)
		}
		if want := []proc.Section{proc.Leftovers, proc.Apps, proc.Other}; !slices.Equal(sections, want) {
			t.Errorf("sections = %v, want %v", sections, want)
		}
	})

	t.Run("hides quiet groups and counts them", func(t *testing.T) {
		groups := []proc.Group{
			makeGroup(func(g *proc.Group) { g.ID, g.CPUPercent = "busy", 30 }),
			makeGroup(func(g *proc.Group) { g.ID, g.CPUPercent, g.RSSKb = "idle", 0.1, 1000 }),
		}

		views := origin.ArrangeSections(groups, analyze.ByCPU, false)

		if len(views) == 0 {
			t.Fatal("no sections, want the system one")
		}
		ids := []string{}
		for _, group := range views[0].Groups {
			ids = append(ids, group.ID)
		}
		if want := []string{"busy"}; !slices.Equal(ids, want) || views[0].QuietCount != 1 {
			t.Errorf("groups = %v, quiet count = %d, want %v, 1", ids, views[0].QuietCount, want)
		}
	})

	t.Run("keeps quiet projects visible", func(t *testing.T) {
		groups := []proc.Group{makeGroup(func(g *proc.Group) { g.Section = proc.Projects })}

		views := origin.ArrangeSections(groups, analyze.ByCPU, false)

		if len(views) == 0 || len(views[0].Groups) != 1 {
			t.Errorf("views = %+v, want one section with one group", views)
		}
	})

	t.Run("shows quiet groups on request", func(t *testing.T) {
		groups := []proc.Group{makeGroup(func(g *proc.Group) { g.CPUPercent = 0 })}

		views := origin.ArrangeSections(groups, analyze.ByCPU, true)

		if len(views) == 0 || views[0].QuietCount != 0 {
			t.Errorf("views = %+v, want one section with no quiet groups", views)
		}
	})
}
