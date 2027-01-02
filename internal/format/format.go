// Package format turns numbers into the short texts the views show.
package format

import (
	"fmt"
	"math"
	"strings"
)

func Duration(totalSec float64) string {
	sec := int(math.Floor(totalSec))
	days := sec / 86_400
	hours := (sec % 86_400) / 3600
	minutes := (sec % 3600) / 60

	if days > 0 {
		return fmt.Sprintf("%dd%dh", days, hours)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh%dm", hours, minutes)
	}
	if minutes > 0 {
		return fmt.Sprintf("%dm", minutes)
	}
	return fmt.Sprintf("%ds", sec)
}

func Memory(kb float64) string {
	if kb >= 1024*1024*1024 {
		return fmt.Sprintf("%.1fT", kb/1024/1024/1024)
	}
	if kb >= 1024*1024 {
		return fmt.Sprintf("%.1fG", kb/1024/1024)
	}
	if kb >= 1024 {
		return fmt.Sprintf("%.0fM", math.Round(kb/1024))
	}
	return fmt.Sprintf("%.0fK", kb)
}

func CPU(percent float64) string {
	return fmt.Sprintf("%.1f%%", percent)
}

// Truncate counts characters, not bytes, and ends a cut text with an ellipsis
func Truncate(text string, width int) string {
	if width <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= width {
		return text
	}
	return string(runes[:width-1]) + "…"
}

func Port(port int) string {
	return fmt.Sprintf(":%d", port)
}

func PortsLabel(shown []int, hidden int) string {
	parts := make([]string, 0, len(shown)+1)
	for _, port := range shown {
		parts = append(parts, Port(port))
	}
	if hidden > 0 {
		parts = append(parts, fmt.Sprintf("+%d", hidden))
	}
	return strings.Join(parts, " ")
}

// FitPorts returns as many ports as fit into the width, and how many are left for a `+N`
func FitPorts(ports []int, width int) (shown []int, hidden int) {
	count := len(ports)
	for count > 0 && len(PortsLabel(ports[:count], len(ports)-count)) > width {
		count--
	}
	return ports[:count], len(ports) - count
}
