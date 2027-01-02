package platform_test

import (
	"fmt"
	"maps"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/brachkow/whyslow/internal/platform"
)

func TestParseDuration(t *testing.T) {
	cases := []struct {
		input string
		want  float64
	}{
		{"00:07", 7},
		{"12:34", 754},
		{"01:00:00", 3600},
		{"06-08:30:34", 6*86_400 + 8*3600 + 30*60 + 34},
		{"725:15.84", 725*60 + 15.84},
	}

	for _, test := range cases {
		t.Run("parses "+test.input, func(t *testing.T) {
			got := platform.ParseDuration(test.input)

			if math.Abs(got-test.want) >= 0.005 {
				t.Errorf("ParseDuration(%q) = %v, want %v", test.input, got, test.want)
			}
		})
	}
}

func TestParsePsOutput(t *testing.T) {
	const statLine = "  3609     1  3609   501 brachkow   2.5 175792 15-01:29:18   1:02.50 Ss   ??       /Applications/OrbStack.app/Contents/MacOS/OrbStack Helper"
	const argsLine = " 3609 /Applications/OrbStack.app/Contents/MacOS/OrbStack Helper --flag value"

	t.Run("keeps spaces in the executable path", func(t *testing.T) {
		processes := platform.ParsePsOutput(statLine, argsLine)

		if len(processes) != 1 {
			t.Fatalf("got %d processes, want 1", len(processes))
		}
		if want := "/Applications/OrbStack.app/Contents/MacOS/OrbStack Helper"; processes[0].Command != want {
			t.Errorf("Command = %q, want %q", processes[0].Command, want)
		}
	})

	t.Run("uses executable basename as name", func(t *testing.T) {
		processes := platform.ParsePsOutput(statLine, argsLine)

		if len(processes) != 1 {
			t.Fatalf("got %d processes, want 1", len(processes))
		}
		if want := "OrbStack Helper"; processes[0].Name != want {
			t.Errorf("Name = %q, want %q", processes[0].Name, want)
		}
	})

	t.Run("joins full arguments by pid", func(t *testing.T) {
		processes := platform.ParsePsOutput(statLine, argsLine)

		if len(processes) != 1 {
			t.Fatalf("got %d processes, want 1", len(processes))
		}
		if want := "/Applications/OrbStack.app/Contents/MacOS/OrbStack Helper --flag value"; processes[0].Args != want {
			t.Errorf("Args = %q, want %q", processes[0].Args, want)
		}
	})

	t.Run("parses numeric fields", func(t *testing.T) {
		type numbers struct {
			pid, ppid, pgid, uid int
			user                 string
			psCPUPercent         float64
			rssKb                int
			cpuTimeSec           float64
		}
		want := numbers{pid: 3609, ppid: 1, pgid: 3609, uid: 501, user: "brachkow", psCPUPercent: 2.5, rssKb: 175_792, cpuTimeSec: 62.5}

		processes := platform.ParsePsOutput(statLine, argsLine)

		if len(processes) != 1 {
			t.Fatalf("got %d processes, want 1", len(processes))
		}
		process := processes[0]
		got := numbers{process.PID, process.PPID, process.PGID, process.UID, process.User, process.PsCPUPercent, process.RSSKb, process.CPUTimeSec}
		if got != want {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})

	t.Run("falls back to command when args are missing", func(t *testing.T) {
		processes := platform.ParsePsOutput(statLine, "")

		if len(processes) != 1 {
			t.Fatalf("got %d processes, want 1", len(processes))
		}
		if processes[0].Args != processes[0].Command {
			t.Errorf("Args = %q, want the command %q", processes[0].Args, processes[0].Command)
		}
	})

	t.Run("skips blank lines", func(t *testing.T) {
		processes := platform.ParsePsOutput("\n"+statLine+"\n\n", argsLine)

		if len(processes) != 1 {
			t.Errorf("got %d processes, want 1", len(processes))
		}
	})
}

func TestParseLaunchctlList(t *testing.T) {
	t.Run("maps running job pids to labels and skips stopped ones", func(t *testing.T) {
		output := "PID\tStatus\tLabel\n-\t0\tcom.apple.idle\n3334\t0\tcom.apple.Finder\n1171\t-9\tcom.apple.mediaremoteagent\n"
		want := map[int]string{3334: "com.apple.Finder", 1171: "com.apple.mediaremoteagent"}

		got := platform.ParseLaunchctlList(output)

		if !maps.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

func TestParseLsofCwd(t *testing.T) {
	t.Run("maps pids to working directories, including paths with spaces", func(t *testing.T) {
		output := "p150\nfcwd\nn/Users/me/Projects/site\np271\nfcwd\nn/Users/me/My Files\n"
		want := map[int]string{150: "/Users/me/Projects/site", 271: "/Users/me/My Files"}

		got := platform.ParseLsofCwd(output)

		if !maps.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

func TestParseLsofPorts(t *testing.T) {
	t.Run("collects unique sorted ports for ipv4, ipv6 and wildcard listeners", func(t *testing.T) {
		output := "p1534\nf9\nn*:7000\nf10\nn[::1]:7000\nf11\nn127.0.0.1:5000\n"
		want := map[int][]int{1534: {5000, 7000}}

		got := platform.ParseLsofPorts(output)

		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

func TestParseVMStatUsedBytes(t *testing.T) {
	output := strings.Join([]string{
		"Mach Virtual Memory Statistics: (page size of 16384 bytes)",
		"Pages free:                                     3809.",
		"Pages wired down:                             200.",
		"Pages purgeable:                                   20.",
		`"Translation faults":                    69882547244.`,
		"File-backed pages:                            110114.",
		"Anonymous pages:                              1000.",
		"Pages occupied by compressor:                 300.",
	}, "\n")

	t.Run("adds app memory without purgeable pages, wired and compressed", func(t *testing.T) {
		const want = int64((1000 - 20 + 200 + 300) * 16_384)

		got, ok := platform.ParseVMStat(output).UsedBytes()

		if !ok || got != want {
			t.Errorf("got (%d, %t), want (%d, true)", got, ok, want)
		}
	})

	t.Run("returns nothing when a field is missing", func(t *testing.T) {
		incomplete := strings.Replace(output, "Anonymous pages", "Something else", 1)

		got, ok := platform.ParseVMStat(incomplete).UsedBytes()

		if ok {
			t.Errorf("got (%d, true), want no result", got)
		}
	})
}

func TestParseSwapUsedBytes(t *testing.T) {
	cases := []struct {
		name   string
		output string
		want   int64
	}{
		{"reads used swap in megabytes", "total = 11264.00M  used = 9893.12M  free = 1370.88M  (encrypted)", int64(math.Round(9893.12 * 1024 * 1024))},
		{"reads used swap in gigabytes", "total = 4.00G  used = 1.50G  free = 2.50G", 1.5 * 1024 * 1024 * 1024},
		{"reads zero when nothing is swapped", "total = 0.00M  used = 0.00M  free = 0.00M", 0},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, ok := platform.ParseSwapUsedBytes(test.output)

			if !ok || got != test.want {
				t.Errorf("got (%d, %t), want (%d, true)", got, ok, test.want)
			}
		})
	}

	t.Run("returns nothing on unexpected output", func(t *testing.T) {
		got, ok := platform.ParseSwapUsedBytes("")

		if ok {
			t.Errorf("got (%d, true), want no result", got)
		}
	})
}

func TestParseVMStatCounters(t *testing.T) {
	output := strings.Join([]string{
		"Mach Virtual Memory Statistics: (page size of 16384 bytes)",
		"Pages occupied by compressor:                 300.",
		"Swapins:                                   246451674.",
		"Swapouts:                                  264805311.",
	}, "\n")

	t.Run("turns swapped page counts into bytes", func(t *testing.T) {
		want := platform.MemoryCounters{SwapIns: 246_451_674 * 16_384, SwapOuts: 264_805_311 * 16_384}

		got := platform.ParseVMStat(output).Counters()

		if got == nil {
			t.Fatalf("got nil, want %+v", want)
		}
		if *got != want {
			t.Errorf("got %+v, want %+v", *got, want)
		}
	})

	t.Run("returns nil when a counter is missing", func(t *testing.T) {
		incomplete := strings.Replace(output, "Swapins", "Something else", 1)

		got := platform.ParseVMStat(incomplete).Counters()

		if got != nil {
			t.Errorf("got %+v, want nil", *got)
		}
	})

	t.Run("reads the RAM the compressor occupies", func(t *testing.T) {
		const want = int64(300 * 16_384)

		got, ok := platform.ParseVMStat(output).CompressedBytes()

		if !ok || got != want {
			t.Errorf("got (%d, %t), want (%d, true)", got, ok, want)
		}
	})

	t.Run("has no compressed size without the compressor line", func(t *testing.T) {
		incomplete := strings.Replace(output, "Pages occupied by compressor", "Something else", 1)

		got, ok := platform.ParseVMStat(incomplete).CompressedBytes()

		if ok {
			t.Errorf("got (%d, true), want no result", got)
		}
	})
}

func TestParsePressureLevel(t *testing.T) {
	levels := []struct {
		level int
		want  platform.MemoryPressure
	}{
		{1, platform.PressureNormal},
		{2, platform.PressureWarning},
		{4, platform.PressureCritical},
	}

	for _, test := range levels {
		t.Run(fmt.Sprintf("reads kernel level %d as %s", test.level, test.want), func(t *testing.T) {
			output := fmt.Sprintf("vm.swapusage: total = 1024.00M  used = 2.00M  free = 1022.00M\nkern.memorystatus_vm_pressure_level: %d\n", test.level)

			got := platform.ParsePressureLevel(output)

			if got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}

	unknown := []struct {
		name   string
		output string
	}{
		{"is unknown for a level it does not know", "kern.memorystatus_vm_pressure_level: 3\n"},
		{"is unknown when the line is missing", "vm.swapusage: total = 0.00M  used = 0.00M  free = 0.00M\n"},
	}

	for _, test := range unknown {
		t.Run(test.name, func(t *testing.T) {
			got := platform.ParsePressureLevel(test.output)

			if got != platform.PressureUnknown {
				t.Errorf("got %q, want unknown", got)
			}
		})
	}
}

func TestTTYName(t *testing.T) {
	cases := map[string]string{"??": "??", "16/38": "ttys038", "16/1": "ttys001", "16/123": "ttys123", "0/0": "0/0"}
	for device, want := range cases {
		if got := platform.TTYName(device); got != want {
			t.Errorf("TTYName(%q) = %q, want %q", device, got, want)
		}
	}
}
