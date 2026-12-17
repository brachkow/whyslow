package platform_test

import (
	"math"
	"testing"
	"time"

	"github.com/brachkow/whyslow/internal/platform"
)

func TestRunnableFromLoad(t *testing.T) {
	cases := []struct {
		name           string
		previous, load float64
		want           float64
	}{
		// Readings taken on an M1 Pro right after 16 busy processes started
		{"recovers the live thread count from two load readings", 8.44, 9.92, 27},
		// The same machine right after they stopped, while the average was still above 16
		{"follows a drop while the average is still high", 17.98, 16.86, 4},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := platform.RunnableFromLoad(test.previous, test.load)

			if math.Abs(got-test.want) >= 0.5 {
				t.Errorf("RunnableFromLoad(%v, %v) = %v, want about %v", test.previous, test.load, got, test.want)
			}
		})
	}

	t.Run("never goes below zero", func(t *testing.T) {
		got := platform.RunnableFromLoad(10, 1)

		if got != 0 {
			t.Errorf("got %v, want 0", got)
		}
	})
}

type loadReading struct {
	load float64
	ms   int
}

func TestRunQueueEstimator(t *testing.T) {
	start := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

	cases := []struct {
		name string
		// Readings fed before the one under test
		earlier []loadReading
		reading loadReading
		want    int
		known   bool
	}{
		{
			name:    "has no answer from the first reading, which may still reflect a load that ended",
			reading: loadReading{23.49, 0},
		},
		{
			name:    "still has no answer while the average has not changed yet",
			earlier: []loadReading{{8.44, 0}},
			reading: loadReading{8.44, 1000},
		},
		{
			name:    "switches to the live count once the average changes",
			earlier: []loadReading{{8.44, 0}},
			reading: loadReading{9.92, 1000},
			want:    27,
			known:   true,
		},
		{
			name:    "keeps the live count between kernel updates",
			earlier: []loadReading{{8.44, 0}, {9.92, 1000}},
			reading: loadReading{9.92, 2000},
			want:    27,
			known:   true,
		},
		{
			name:    "reads an average that stopped changing as the live count",
			earlier: []loadReading{{2, 0}, {3, 1000}, {3, 3000}, {3, 5000}, {3, 7000}},
			reading: loadReading{3, 9000},
			want:    3,
			known:   true,
		},
		{
			name:    "starts over after a gap that could hide several kernel updates",
			earlier: []loadReading{{8.44, 0}},
			reading: loadReading{12, 30_000},
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			estimator := platform.RunQueueEstimator{}
			at := func(ms int) time.Time { return start.Add(time.Duration(ms) * time.Millisecond) }
			for _, reading := range test.earlier {
				estimator.Estimate(reading.load, at(reading.ms))
			}

			got, known := estimator.Estimate(test.reading.load, at(test.reading.ms))

			if known != test.known {
				t.Fatalf("got (%d, %t), want known = %t", got, known, test.known)
			}
			if known && got != test.want {
				t.Errorf("got %d, want %d", got, test.want)
			}
		})
	}
}
