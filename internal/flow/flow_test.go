package flow_test

import (
	"math"
	"slices"
	"testing"

	"github.com/brachkow/whyslow/internal/flow"
	"github.com/brachkow/whyslow/internal/platform"
)

const (
	mib = 1024 * 1024
	gib = 1024 * mib
)

// Swap that grows into free disk space, as on macOS
func growingSwap(usedBytes int64) *platform.SwapUsage {
	return &platform.SwapUsage{UsedBytes: usedBytes, Growable: true}
}

// Swap of a set size, as on Linux
func fixedSwap(usedBytes, totalBytes int64) *platform.SwapUsage {
	return &platform.SwapUsage{UsedBytes: usedBytes, TotalBytes: totalBytes}
}

// A calm 8-core Mac with plenty of disk
func calm(overrides ...func(*flow.AssessmentInput)) flow.AssessmentInput {
	input := flow.AssessmentInput{
		WaitingForCore: 0,
		Cores:          8,
		SwappingIn:     0,
		Pressure:       platform.PressureNormal,
		Swap:           growingSwap(2 * gib),
		DiskFreeBytes:  100 * gib,
		DiskFreeKnown:  true,
	}
	for _, override := range overrides {
		override(&input)
	}
	return input
}

func TestLevelOf(t *testing.T) {
	thresholds := flow.Thresholds{Busy: 10, Heavy: 60}
	cases := []struct {
		name  string
		value float64
		want  flow.Level
	}{
		{"reads 0 as quiet", 0, flow.Quiet},
		{"reads 9.9 as quiet", 9.9, flow.Quiet},
		{"reads 10 as busy", 10, flow.Busy},
		{"reads 59 as busy", 59, flow.Busy},
		{"reads 60 as heavy", 60, flow.Heavy},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := flow.LevelOf(test.value, thresholds)

			if got != test.want {
				t.Errorf("LevelOf(%v) = %v, want %v", test.value, got, test.want)
			}
		})
	}
}

func TestCoreWaitLevel(t *testing.T) {
	cases := []struct {
		name    string
		waiting int
		cores   int
		want    flow.Level
	}{
		{"is quiet when nothing waits", 0, 8, flow.Quiet},
		{"is busy from one waiting thread", 1, 8, flow.Busy},
		{"is heavy when half the cores worth of threads wait", 4, 8, flow.Heavy},
		{"needs at least two waiting threads to be heavy on a single core", 1, 1, flow.Busy},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := flow.CoreWaitLevel(test.waiting, test.cores)

			if got != test.want {
				t.Errorf("CoreWaitLevel(%d, %d) = %v, want %v", test.waiting, test.cores, got, test.want)
			}
		})
	}
}

func TestWaitingThreads(t *testing.T) {
	cases := []struct {
		name    string
		waiting int
		want    string
	}{
		{`describes 0 waiting threads as "nothing waits"`, 0, "nothing waits"},
		{`describes 1 waiting threads as "1 thread waits"`, 1, "1 thread waits"},
		{`describes 2 waiting threads as "2 threads wait"`, 2, "2 threads wait"},
		{`describes 19 waiting threads as "19 threads wait"`, 19, "19 threads wait"},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := flow.WaitingThreads(test.waiting)

			if got != test.want {
				t.Errorf("WaitingThreads(%d) = %q, want %q", test.waiting, got, test.want)
			}
		})
	}
}

func TestSustainedQueue(t *testing.T) {
	cases := []struct {
		name     string
		readings []int
		want     int
	}{
		{"ignores a single spike", []int{5, 5, 23, 5, 5, 5}, 5},
		{"reports a line that lasted through every reading", []int{27, 25, 31, 38, 29, 42}, 25},
		{"clears on the first calm reading", []int{42, 42, 42, 42, 42, 4}, 4},
		{"reads no readings as an empty queue", []int{}, 0},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := flow.SustainedQueue(test.readings)

			if got != test.want {
				t.Errorf("SustainedQueue(%v) = %d, want %d", test.readings, got, test.want)
			}
		})
	}
}

func TestRecentAverage(t *testing.T) {
	samples := []float64{100, 0, 0, 0, 0, 10}
	cases := []struct {
		name   string
		values []float64
		want   float64
	}{
		{"averages only the most recent samples", samples, 2},
		{"averages what there is when history is shorter", samples[:2], 50},
		{"is zero without samples", []float64{}, 0},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := flow.RecentAverage(test.values, 5)

			if got != test.want {
				t.Errorf("RecentAverage(%v, 5) = %v, want %v", test.values, got, test.want)
			}
		})
	}
}

func TestSwapRoomOf(t *testing.T) {
	whole := []struct {
		name          string
		swap          *platform.SwapUsage
		diskFreeBytes int64
		diskFreeKnown bool
		want          flow.SwapRoom
	}{
		{
			name:          "measures growing swap against the disk space it can still take",
			swap:          growingSwap(10 * gib),
			diskFreeBytes: 30 * gib,
			diskFreeKnown: true,
			want:          flow.SwapRoom{Share: 0.25, Level: flow.Quiet, Growable: true},
		},
		{
			name:          "stays quiet for growing swap when free disk space is unknown",
			swap:          growingSwap(10 * gib),
			diskFreeKnown: false,
			want:          flow.SwapRoom{Share: 0, Level: flow.Quiet, Growable: true},
		},
		{
			name:          "measures fixed swap against its own size, whatever the disk has free",
			swap:          fixedSwap(1*gib, 2*gib),
			diskFreeBytes: 1 * gib,
			diskFreeKnown: true,
			want:          flow.SwapRoom{Share: 0.5, Level: flow.Quiet, Growable: false},
		},
		{
			name:          "draws an empty gauge when swap is off",
			swap:          fixedSwap(0, 0),
			diskFreeBytes: 50 * gib,
			diskFreeKnown: true,
			want:          flow.SwapRoom{Share: 0, Level: flow.Quiet, Growable: false},
		},
	}

	for _, test := range whole {
		t.Run(test.name, func(t *testing.T) {
			got := flow.SwapRoomOf(test.swap, test.diskFreeBytes, test.diskFreeKnown)

			if got != test.want {
				t.Errorf("SwapRoomOf = %+v, want %+v", got, test.want)
			}
		})
	}

	levels := []struct {
		name          string
		swap          *platform.SwapUsage
		diskFreeBytes int64
		diskFreeKnown bool
		want          flow.Level
	}{
		{"warns when the disk leaves growing swap little room", growingSwap(10 * gib), 9 * gib, true, flow.Busy},
		{"is at its worst when the disk is nearly full", growingSwap(10 * gib), 2 * gib, true, flow.Heavy},
		{"warns when fixed swap is 90% full", fixedSwap(9*gib, 10*gib), 0, false, flow.Busy},
	}

	for _, test := range levels {
		t.Run(test.name, func(t *testing.T) {
			got := flow.SwapRoomOf(test.swap, test.diskFreeBytes, test.diskFreeKnown)

			if got.Level != test.want {
				t.Errorf("SwapRoomOf level = %v, want %v", got.Level, test.want)
			}
		})
	}

	t.Run("draws an empty gauge when swap is unknown", func(t *testing.T) {
		got := flow.SwapRoomOf(nil, 50*gib, true)

		if got.Share != 0 {
			t.Errorf("SwapRoomOf share = %v, want 0", got.Share)
		}
	})
}

func TestAssess(t *testing.T) {
	verdicts := []struct {
		name  string
		input flow.AssessmentInput
		want  string
	}{
		{
			name:  "calls the machine slow when apps read a lot back from disk",
			input: calm(func(input *flow.AssessmentInput) { input.SwappingIn = 12 * mib }),
			want:  "Slow: apps wait for disk",
		},
		{
			name:  "reports light reading from disk as tight",
			input: calm(func(input *flow.AssessmentInput) { input.SwappingIn = 2 * mib }),
			want:  "Tight: some apps wait for disk",
		},
		{
			name:  "passes on the system warning when nothing is read from disk",
			input: calm(func(input *flow.AssessmentInput) { input.Pressure = platform.PressureWarning }),
			want:  "Tight: memory is running low",
		},
		{
			name: "prefers critical pressure over light reading from disk",
			input: calm(func(input *flow.AssessmentInput) {
				input.Pressure, input.SwappingIn = platform.PressureCritical, 2*mib
			}),
			want: "Slow: memory is full",
		},
		{
			name: "names reading from disk when it is as severe as the pressure",
			input: calm(func(input *flow.AssessmentInput) {
				input.Pressure, input.SwappingIn = platform.PressureCritical, 12*mib
			}),
			want: "Slow: apps wait for disk",
		},
		{
			name:  "warns about a disk too full for swap to grow",
			input: calm(func(input *flow.AssessmentInput) { input.DiskFreeBytes = 2 * gib }),
			want:  "Slow: disk is full, swap cannot grow",
		},
		{
			name:  "warns about fixed swap filling up",
			input: calm(func(input *flow.AssessmentInput) { input.Swap = fixedSwap(9*gib, 10*gib) }),
			want:  "Tight: swap is almost full",
		},
	}

	for _, test := range verdicts {
		t.Run(test.name, func(t *testing.T) {
			got := flow.Assess(test.input)

			if got.Verdict.Text != test.want {
				t.Errorf("verdict = %q, want %q", got.Verdict.Text, test.want)
			}
		})
	}

	memoryLevels := []struct {
		name  string
		input flow.AssessmentInput
		want  flow.Level
	}{
		{
			name:  "rates memory heavy when apps read a lot back from disk",
			input: calm(func(input *flow.AssessmentInput) { input.SwappingIn = 12 * mib }),
			want:  flow.Heavy,
		},
		{
			name:  "rates memory busy on the system warning when nothing is read from disk",
			input: calm(func(input *flow.AssessmentInput) { input.Pressure = platform.PressureWarning }),
			want:  flow.Busy,
		},
	}

	for _, test := range memoryLevels {
		t.Run(test.name, func(t *testing.T) {
			got := flow.Assess(test.input)

			if got.Memory != test.want {
				t.Errorf("memory level = %v, want %v", got.Memory, test.want)
			}
		})
	}

	t.Run("reports a calm machine as running fine", func(t *testing.T) {
		got := flow.Assess(calm())

		want := flow.Issue{Level: flow.Quiet, Text: "Running fine: nothing waits"}
		if got.CPU != flow.Quiet || got.Memory != flow.Quiet || got.Verdict != want {
			t.Errorf("cpu = %v, memory = %v, verdict = %+v, want both quiet and %+v", got.CPU, got.Memory, got.Verdict, want)
		}
	})

	t.Run("calls the machine tight when a few threads wait for a core", func(t *testing.T) {
		got := flow.Assess(calm(func(input *flow.AssessmentInput) { input.WaitingForCore = 2 }))

		want := flow.Issue{Level: flow.Busy, Text: "Tight: 2 threads wait for a core"}
		if got.Verdict != want {
			t.Errorf("verdict = %+v, want %+v", got.Verdict, want)
		}
	})

	t.Run("calls the machine slow when many threads wait for a core", func(t *testing.T) {
		got := flow.Assess(calm(func(input *flow.AssessmentInput) { input.WaitingForCore = 19 }))

		want := flow.Issue{Level: flow.Heavy, Text: "Slow: 19 threads wait for a core"}
		if got.CPU != flow.Heavy || got.Verdict != want {
			t.Errorf("cpu = %v, verdict = %+v, want heavy and %+v", got.CPU, got.Verdict, want)
		}
	})

	t.Run("works without a pressure verdict, as on Linux", func(t *testing.T) {
		got := flow.Assess(calm(func(input *flow.AssessmentInput) { input.Pressure = platform.PressureUnknown }))

		if got.Verdict.Level != flow.Quiet {
			t.Errorf("verdict level = %v, want quiet", got.Verdict.Level)
		}
	})

	t.Run("describes each resource for the line under its gauge", func(t *testing.T) {
		got := flow.Assess(calm(func(input *flow.AssessmentInput) {
			input.Pressure, input.DiskFreeBytes = platform.PressureWarning, 5*gib
		}))

		if got.MemoryStatus != "memory is running low" || got.SwapStatus != "disk is almost full" {
			t.Errorf("memory status = %q, swap status = %q", got.MemoryStatus, got.SwapStatus)
		}
	})

	t.Run("has calm words for memory and none for swap when both are fine", func(t *testing.T) {
		got := flow.Assess(calm())

		if got.MemoryStatus != "nothing waits" || got.SwapStatus != "" {
			t.Errorf("memory status = %q, swap status = %q", got.MemoryStatus, got.SwapStatus)
		}
	})

	t.Run("lists every issue, worst first, under the worst level", func(t *testing.T) {
		got := flow.Assess(calm(func(input *flow.AssessmentInput) {
			input.WaitingForCore, input.SwappingIn, input.DiskFreeBytes = 1, 12*mib, 5*gib
		}))

		want := flow.Issue{Level: flow.Heavy, Text: "Slow: apps wait for disk · 1 thread waits for a core · disk is almost full"}
		if got.Verdict != want {
			t.Errorf("verdict = %+v, want %+v", got.Verdict, want)
		}
	})
}

func sameRates(got, want flow.CPURates, tolerance float64) bool {
	near := func(a, b float64) bool { return math.Abs(a-b) <= tolerance }
	return slices.EqualFunc(got.Cores, want.Cores, near) && near(got.Apps, want.Apps) && near(got.System, want.System)
}

func TestRatesOfCPU(t *testing.T) {
	cases := []struct {
		name   string
		before []flow.CoreTimes
		after  []flow.CoreTimes
		want   flow.CPURates
		// Zero where the shares are exact in floating point
		tolerance float64
	}{
		{
			name:      "splits each core into apps and system",
			before:    []flow.CoreTimes{{}},
			after:     []flow.CoreTimes{{User: 300, Nice: 100, Sys: 150, Irq: 50, Idle: 400}},
			want:      flow.CPURates{Cores: []float64{0.6}, Apps: 0.4, System: 0.2},
			tolerance: 0.005,
		},
		{
			name:   "averages the machine shares over all cores",
			before: []flow.CoreTimes{{}, {}},
			after:  []flow.CoreTimes{{User: 100}, {Idle: 100}},
			want:   flow.CPURates{Cores: []float64{1, 0}, Apps: 0.5, System: 0},
		},
		{
			name:   "reads a core with no elapsed time as idle",
			before: []flow.CoreTimes{{User: 5}},
			after:  []flow.CoreTimes{{User: 5}},
			want:   flow.CPURates{Cores: []float64{0}, Apps: 0, System: 0},
		},
		{
			name:   "skips cores that appeared between samples",
			before: []flow.CoreTimes{},
			after:  []flow.CoreTimes{{User: 100}},
			want:   flow.CPURates{Cores: []float64{}, Apps: 0, System: 0},
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := flow.RatesOfCPU(test.before, test.after)

			if !sameRates(got, test.want, test.tolerance) {
				t.Errorf("RatesOfCPU = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestRatesOfMemory(t *testing.T) {
	t.Run("turns counter deltas into bytes per second", func(t *testing.T) {
		before := platform.MemoryCounters{SwapIns: 0, SwapOuts: 1000}
		after := platform.MemoryCounters{SwapIns: 500, SwapOuts: 3000}

		got, ok := flow.RatesOfMemory(before, after, 2)

		want := flow.MemoryRates{SwappingOut: 1000, SwappingIn: 250}
		if !ok || got != want {
			t.Errorf("RatesOfMemory = (%+v, %v), want (%+v, true)", got, ok, want)
		}
	})

	t.Run("reads a counter that went down, after a reboot, as zero", func(t *testing.T) {
		before := platform.MemoryCounters{SwapIns: 0, SwapOuts: 900}
		after := platform.MemoryCounters{SwapIns: 0, SwapOuts: 100}

		got, ok := flow.RatesOfMemory(before, after, 1)

		if !ok || got.SwappingOut != 0 {
			t.Errorf("RatesOfMemory = (%+v, %v), want swapping out 0", got, ok)
		}
	})

	t.Run("returns nothing without elapsed time", func(t *testing.T) {
		got, ok := flow.RatesOfMemory(platform.MemoryCounters{}, platform.MemoryCounters{}, 0)

		if ok {
			t.Errorf("RatesOfMemory = (%+v, true), want no rates", got)
		}
	})
}

func TestSparkline(t *testing.T) {
	cases := []struct {
		name   string
		values []float64
		full   float64
		want   string
	}{
		{"draws the lowest block for zero and the highest for max", []float64{0, 50, 100}, 100, "▁▅█"},
		{"caps values above max", []float64{500}, 100, "█"},
		{"draws a flat line when max is zero", []float64{3, 4}, 0, "▁▁"},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := flow.Sparkline(test.values, test.full)

			if got != test.want {
				t.Errorf("Sparkline(%v, %v) = %q, want %q", test.values, test.full, got, test.want)
			}
		})
	}
}

func TestStream(t *testing.T) {
	cases := []struct {
		name      string
		length    int
		direction flow.Direction
		level     flow.Level
		frame     int
		want      string
	}{
		{"is an empty pipe with an arrowhead when the flow is quiet", 6, flow.Right, flow.Quiet, 3, "─────▶"},
		{"puts a dot every four cells when busy", 9, flow.Right, flow.Busy, 0, "•───•───▶"},
		{"keeps busy dots in place on the first frame", 9, flow.Right, flow.Busy, 1, "•───•───▶"},
		{"moves busy dots one cell every second frame", 9, flow.Right, flow.Busy, 2, "─•───•──▶"},
		{"points and moves the other way for a backward flow", 9, flow.Left, flow.Busy, 2, "◀───•───•"},
		{"packs heavy dots closer", 7, flow.Right, flow.Heavy, 0, "•──•──▶"},
		{"moves heavy dots one cell every frame", 7, flow.Right, flow.Heavy, 1, "─•──•─▶"},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := flow.Stream(test.length, test.direction, test.level, test.frame)

			if got != test.want {
				t.Errorf("Stream(%d, %v, %v, %d) = %q, want %q", test.length, test.direction, test.level, test.frame, got, test.want)
			}
		})
	}
}

func TestQueue(t *testing.T) {
	cases := []struct {
		name    string
		waiting int
		length  int
		want    string
	}{
		{"draws one dot per waiting thread, lined up at the door", 3, 5, "  ●●●"},
		{"fills the room when more threads wait than fit", 22, 5, "●●●●●"},
		{"is empty when nothing waits", 0, 5, "     "},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := flow.Queue(test.waiting, test.length)

			if got != test.want {
				t.Errorf("Queue(%d, %d) = %q, want %q", test.waiting, test.length, got, test.want)
			}
		})
	}
}

func TestWaitingForCore(t *testing.T) {
	tests := []struct {
		name  string
		queue int
		cores int
		busy  float64
		want  int
	}{
		{"stale queue after a burst, CPU calm", 69, 8, 0.58, 0},
		{"just below saturation", 69, 8, 0.89, 0},
		{"saturated", 69, 8, 0.9, 61},
		{"fully busy", 20, 8, 1, 12},
		{"fully busy, fewer threads than cores", 5, 8, 1, 0},
		{"fully busy, exactly one thread per core", 8, 8, 1, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := flow.WaitingForCore(test.queue, test.cores, test.busy); got != test.want {
				t.Errorf("WaitingForCore(%d, %d, %v) = %d, want %d", test.queue, test.cores, test.busy, got, test.want)
			}
		})
	}
}
