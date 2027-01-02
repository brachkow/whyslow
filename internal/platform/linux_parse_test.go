package platform_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/brachkow/whyslow/internal/platform"
)

func TestParseProcStat(t *testing.T) {
	// Real /proc/1/stat from a container, with the command name changed to one containing spaces and parentheses
	const stat = "1 (my (weird) app) S 0 1 1 34816 1 4194560 1049 33 0 0 250 50 0 0 20 0 1 0 130240990 2396160 310 18446744073709551615"

	t.Run("keeps spaces and parentheses in the command name", func(t *testing.T) {
		got := platform.ParseProcStat(stat)

		if got == nil {
			t.Fatal("got nil")
		}
		if got.Comm != "my (weird) app" {
			t.Errorf("Comm = %q, want %q", got.Comm, "my (weird) app")
		}
	})

	t.Run("reads the process tree and terminal fields", func(t *testing.T) {
		type tree struct {
			state                             string
			ppid, pgrp, session, ttyNr, tpgid int
		}
		want := tree{state: "S", ppid: 0, pgrp: 1, session: 1, ttyNr: 34_816, tpgid: 1}

		got := platform.ParseProcStat(stat)

		if got == nil {
			t.Fatal("got nil")
		}
		if fields := (tree{got.State, got.PPID, got.Pgrp, got.Session, got.TTYNr, got.Tpgid}); fields != want {
			t.Errorf("got %+v, want %+v", fields, want)
		}
	})

	t.Run("reads cpu and start times in clock ticks", func(t *testing.T) {
		got := platform.ParseProcStat(stat)

		if got == nil {
			t.Fatal("got nil")
		}
		if got.Utime != 250 || got.Stime != 50 || got.Starttime != 130_240_990 {
			t.Errorf("got utime %v, stime %v, starttime %v, want 250, 50, 130240990", got.Utime, got.Stime, got.Starttime)
		}
	})

	t.Run("rejects truncated content", func(t *testing.T) {
		got := platform.ParseProcStat("1 (sh) S 0 1")

		if got != nil {
			t.Errorf("got %+v, want nil", *got)
		}
	})
}

func TestParseProcStatus(t *testing.T) {
	cases := []struct {
		name   string
		status string
		want   platform.ProcStatus
	}{
		{
			"reads the real uid and resident memory",
			"Name:\tnode\nPid:\t7\nUid:\t1000\t1000\t1000\t1000\nVmRSS:\t   51200 kB\n",
			platform.ProcStatus{UID: 1000, RSSKb: 51_200},
		},
		{
			"treats kernel threads without VmRSS as using no memory",
			"Name:\tkworker/0:1\nUid:\t0\t0\t0\t0\n",
			platform.ProcStatus{UID: 0, RSSKb: 0},
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := platform.ParseProcStatus(test.status)

			if got == nil {
				t.Fatalf("got nil, want %+v", test.want)
			}
			if *got != test.want {
				t.Errorf("got %+v, want %+v", *got, test.want)
			}
		})
	}
}

func TestParseCmdline(t *testing.T) {
	t.Run("joins NUL-separated arguments", func(t *testing.T) {
		got := platform.ParseCmdline("node\x00server.js\x00--port\x005173\x00")

		if want := "node server.js --port 5173"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

func TestParsePasswd(t *testing.T) {
	t.Run("maps uids to user names", func(t *testing.T) {
		want := map[int]string{0: "root", 1000: "me"}

		got := platform.ParsePasswd("root:x:0:0:root:/root:/bin/bash\n# comment\nme:x:1000:1000::/home/me:/bin/zsh\n")

		if !maps.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

func TestParseMeminfo(t *testing.T) {
	t.Run("counts everything that is not available as used", func(t *testing.T) {
		want := platform.Meminfo{UsedBytes: (8_196_876 - 7_070_168) * 1024, TotalBytes: 8_196_876 * 1024}

		got := platform.ParseMeminfo("MemTotal:        8196876 kB\nMemFree:         5439256 kB\nMemAvailable:    7070168 kB\n")

		if got == nil {
			t.Fatalf("got nil, want %+v", want)
		}
		if *got != want {
			t.Errorf("got %+v, want %+v", *got, want)
		}
	})

	t.Run("returns nil on kernels without MemAvailable", func(t *testing.T) {
		got := platform.ParseMeminfo("MemTotal:        8196876 kB\n")

		if got != nil {
			t.Errorf("got %+v, want nil", *got)
		}
	})
}

func TestParseListeningSockets(t *testing.T) {
	const header = "  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode"
	// Real tcp6 row of a server listening on 5173, plus an established connection
	const listening = "   0: 00000000000000000000000000000000:1435 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 20625040 1 00000000322524ba 100 0 0 10 0"
	const established = "   1: 0100007F:1F90 0100007F:D2A4 01 00000000:00000000 00:00000000 00000000  1000        0 555 1 0000000000000000 20 4 30 10 -1"

	t.Run("maps listening socket inodes to ports", func(t *testing.T) {
		want := map[int]int{20_625_040: 5173}

		got := platform.ParseListeningSockets(strings.Join([]string{header, listening, established}, "\n"))

		if !maps.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

func TestSocketInode(t *testing.T) {
	t.Run("reads the inode of a socket fd link", func(t *testing.T) {
		inode, isSocket := platform.SocketInode("socket:[20625040]")
		other, otherIsSocket := platform.SocketInode("/dev/null")

		if !isSocket || inode != 20_625_040 {
			t.Errorf("socket link: got (%d, %t), want (20625040, true)", inode, isSocket)
		}
		if otherIsSocket {
			t.Errorf("/dev/null: got (%d, true), want no inode", other)
		}
	})
}

func TestParseCgroupUnit(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    platform.CgroupUnit
	}{
		{
			"finds the system service on cgroup v2",
			"0::/system.slice/docker.service\n",
			platform.CgroupUnit{Unit: "docker.service", UserManager: false},
		},
		{
			"finds a user service inside the user manager",
			"0::/user.slice/user-1000.slice/user@1000.service/session.slice/pipewire.service\n",
			platform.CgroupUnit{Unit: "pipewire.service", UserManager: true},
		},
		{
			"treats the user manager process itself as a system unit",
			"0::/user.slice/user-1000.slice/user@1000.service/init.scope\n",
			platform.CgroupUnit{Unit: "init.scope", UserManager: true},
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := platform.ParseCgroupUnit(test.content)

			if got == nil {
				t.Fatalf("got nil, want %+v", test.want)
			}
			if *got != test.want {
				t.Errorf("got %+v, want %+v", *got, test.want)
			}
		})
	}

	// Only the unit name matters in these cases
	units := []struct {
		name    string
		content string
		want    string
	}{
		{
			"finds the app scope of a desktop app",
			"0::/user.slice/user-1000.slice/user@1000.service/app.slice/app-gnome-firefox-3421.scope\n",
			"app-gnome-firefox-3421.scope",
		},
		{
			"reads the systemd hierarchy on cgroup v1",
			"12:pids:/system.slice/ssh.service\n1:name=systemd:/system.slice/ssh.service\n",
			"ssh.service",
		},
	}

	for _, test := range units {
		t.Run(test.name, func(t *testing.T) {
			got := platform.ParseCgroupUnit(test.content)

			if got == nil {
				t.Fatalf("got nil, want unit %q", test.want)
			}
			if got.Unit != test.want {
				t.Errorf("Unit = %q, want %q", got.Unit, test.want)
			}
		})
	}

	t.Run("returns nil inside a container without systemd", func(t *testing.T) {
		got := platform.ParseCgroupUnit("0::/\n")

		if got != nil {
			t.Errorf("got %+v, want nil", *got)
		}
	})
}

func TestParseAppUnit(t *testing.T) {
	// Examples from https://systemd.io/DESKTOP_ENVIRONMENTS/
	cases := []struct {
		unit string
		want string
	}{
		{"app-gnome-org.gnome.Evince@12345.service", "org.gnome.Evince"},
		{"app-flatpak-org.telegram.desktop@12345.service", "org.telegram.desktop"},
		{"app-KDE-org.kde.okular@12345.service", "org.kde.okular"},
		{"app-org.kde.amarok.service", "org.kde.amarok"},
		{"app-org.gnome.Evince-12345.scope", "org.gnome.Evince"},
		{"app-gnome-firefox-3421.scope", "firefox"},
		{"app-dbus-:1.2-org.freedesktop.Tracker@0.service", "org.freedesktop.Tracker"},
		{`app-gnome-my\x2dapp-99.scope`, "my-app"},
	}

	for _, test := range cases {
		t.Run("reads the application id of "+test.unit, func(t *testing.T) {
			got := platform.ParseAppUnit(test.unit)

			if got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}

	t.Run("ignores units that are not app launches", func(t *testing.T) {
		got := platform.ParseAppUnit("session-2.scope")

		if got != "" {
			t.Errorf("got %q, want no application id", got)
		}
	})
}

func TestParseDesktopName(t *testing.T) {
	t.Run("reads the untranslated name of the desktop entry", func(t *testing.T) {
		desktop := "[Desktop Entry]\nName[de]=Telegramm\nName=Telegram Desktop\nExec=telegram\n\n[Desktop Action quit]\nName=Quit\n"

		got := platform.ParseDesktopName(desktop)

		if got != "Telegram Desktop" {
			t.Errorf("got %q, want %q", got, "Telegram Desktop")
		}
	})

	t.Run("ignores names of other groups", func(t *testing.T) {
		got := platform.ParseDesktopName("[Desktop Entry]\nExec=x\n[Desktop Action new]\nName=New Window\n")

		if got != "" {
			t.Errorf("got %q, want no name", got)
		}
	})
}

func TestUnitFileName(t *testing.T) {
	t.Run("maps template instances to their template", func(t *testing.T) {
		instance := platform.UnitFileName("getty@tty1.service")
		plain := platform.UnitFileName("ssh.service")

		if instance != "getty@.service" || plain != "ssh.service" {
			t.Errorf("got %q and %q, want %q and %q", instance, plain, "getty@.service", "ssh.service")
		}
	})
}

func TestParseMeminfoSwap(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    platform.SwapUsage
	}{
		{
			"counts swap that is not free as used",
			"SwapTotal:       2097148 kB\nSwapFree:        1048574 kB\n",
			platform.SwapUsage{UsedBytes: (2_097_148 - 1_048_574) * 1024, TotalBytes: 2_097_148 * 1024},
		},
		{
			"reports a zero total when swap is off",
			"SwapTotal:             0 kB\nSwapFree:              0 kB\n",
			platform.SwapUsage{UsedBytes: 0, TotalBytes: 0},
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := platform.ParseMeminfoSwap(test.content)

			if got == nil {
				t.Fatalf("got nil, want %+v", test.want)
			}
			if *got != test.want {
				t.Errorf("got %+v, want %+v", *got, test.want)
			}
		})
	}

	t.Run("returns nil when the swap lines are missing", func(t *testing.T) {
		got := platform.ParseMeminfoSwap("MemTotal:        8196876 kB\n")

		if got != nil {
			t.Errorf("got %+v, want nil", *got)
		}
	})
}

func TestParseVmstatSwap(t *testing.T) {
	const vmstat = "nr_free_pages 123\npswpin 10\npswpout 30\npgfault 99\n"

	t.Run("turns swapped pages into bytes with the given page size", func(t *testing.T) {
		want := platform.MemoryCounters{SwapIns: 10 * 16_384, SwapOuts: 30 * 16_384}

		got := platform.ParseVmstatSwap(vmstat, 16_384)

		if got == nil {
			t.Fatalf("got nil, want %+v", want)
		}
		if *got != want {
			t.Errorf("got %+v, want %+v", *got, want)
		}
	})

	t.Run("returns nil without swap counters", func(t *testing.T) {
		got := platform.ParseVmstatSwap("nr_free_pages 123\n", 4096)

		if got != nil {
			t.Errorf("got %+v, want nil", *got)
		}
	})
}

func TestParseProcsRunning(t *testing.T) {
	t.Run("reads the running thread count", func(t *testing.T) {
		got, ok := platform.ParseProcsRunning("cpu  1 2 3 4\nctxt 999\nprocs_running 5\nprocs_blocked 1\n")

		if !ok || got != 5 {
			t.Errorf("got (%d, %t), want (5, true)", got, ok)
		}
	})

	t.Run("returns nothing when the line is missing", func(t *testing.T) {
		got, ok := platform.ParseProcsRunning("cpu  1 2 3 4\n")

		if ok {
			t.Errorf("got (%d, true), want no result", got)
		}
	})
}

func TestParseKernelPageSize(t *testing.T) {
	t.Run("reads the page size of the first mapping", func(t *testing.T) {
		got, ok := platform.ParseKernelPageSize("Size:  132 kB\nKernelPageSize:       64 kB\nMMUPageSize:  64 kB\n")

		if !ok || got != 65_536 {
			t.Errorf("got (%d, %t), want (65536, true)", got, ok)
		}
	})

	t.Run("returns nothing without the field", func(t *testing.T) {
		got, ok := platform.ParseKernelPageSize("Size:  132 kB\n")

		if ok {
			t.Errorf("got (%d, true), want no result", got)
		}
	})
}
