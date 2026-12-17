package format_test

import (
	"testing"

	"github.com/brachkow/whyslow/internal/format"
)

func TestDuration(t *testing.T) {
	cases := []struct {
		name    string
		seconds float64
		want    string
	}{
		{"formats 0 seconds as 0s", 0, "0s"},
		{"formats 59 seconds as 59s", 59, "59s"},
		{"formats 60 seconds as 1m", 60, "1m"},
		{"formats 3661 seconds as 1h1m", 3661, "1h1m"},
		{"formats 90000 seconds as 1d1h", 90_000, "1d1h"},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := format.Duration(test.seconds)

			if got != test.want {
				t.Errorf("Duration(%v) = %q, want %q", test.seconds, got, test.want)
			}
		})
	}
}

func TestMemory(t *testing.T) {
	cases := []struct {
		name string
		kb   float64
		want string
	}{
		{"formats 512 KB as 512K", 512, "512K"},
		{"formats 2048 KB as 2M", 2048, "2M"},
		{"formats 1572864 KB as 1.5G", 1024 * 1024 * 1.5, "1.5G"},
		{"formats 1932735283.2 KB as 1.8T", 1024 * 1024 * 1024 * 1.8, "1.8T"},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := format.Memory(test.kb)

			if got != test.want {
				t.Errorf("Memory(%v) = %q, want %q", test.kb, got, test.want)
			}
		})
	}
}

func TestTruncate(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		width int
		want  string
	}{
		{"keeps short text intact", "node", 10, "node"},
		{"adds an ellipsis to overflowing text", "Google Chrome Helper", 8, "Google …"},
		{"returns empty string for zero width", "node", 0, ""},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := format.Truncate(test.text, test.width)

			if got != test.want {
				t.Errorf("Truncate(%q, %d) = %q, want %q", test.text, test.width, got, test.want)
			}
		})
	}
}

func TestFitPorts(t *testing.T) {
	cases := []struct {
		name  string
		ports []int
		width int
		want  string
	}{
		{"shows all ports that fit", []int{3000, 5173}, 20, ":3000 :5173"},
		{"counts ports that do not fit", []int{5173, 5454, 8787, 9229, 59_779}, 20, ":5173 :5454 :8787 +2"},
		{"falls back to only a count when no port fits", []int{65_105, 65_107}, 4, "+2"},
		{"shows nothing without ports", []int{}, 20, ""},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			shown, hidden := format.FitPorts(test.ports, test.width)
			got := format.PortsLabel(shown, hidden)

			if got != test.want {
				t.Errorf("label of FitPorts(%v, %d) = %q, want %q", test.ports, test.width, got, test.want)
			}
		})
	}
}
