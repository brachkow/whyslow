package ui

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/brachkow/whyslow/internal/format"
)

// Column where the ports begin in group and process rows
const portsStart = fixedWidth - portsWidth - 2

// A variable so tests can replace the browser
var openURL = openBrowser

func portURL(port int) string {
	return fmt.Sprintf("http://localhost:%d", port)
}

// The port drawn at the column, if any. Mirrors the layout of portSpans
func portAt(ports []int, column int) (int, bool) {
	shown, _ := format.FitPorts(ports, portsWidth)
	offset := column - portsStart
	for _, port := range shown {
		width := len(fmt.Sprintf(":%d", port))
		if offset >= 0 && offset < width {
			return port, true
		}
		offset -= width + 1
	}
	return 0, false
}

// Inside Rex the browser belongs to the computer running the Rex app, which may not be the one running whyslow.
// That needs Remote Control turned on in Rex, so the local opener is the fallback
func openers(url string) [][]string {
	var commands [][]string
	if os.Getenv("REX_BLOCK") != "" {
		if rex, err := exec.LookPath("rex"); err == nil {
			commands = append(commands, []string{rex, "open", url})
		}
	}
	if local := map[string]string{"darwin": "open", "linux": "xdg-open"}[runtime.GOOS]; local != "" {
		commands = append(commands, []string{local, url})
	}
	return commands
}

// Mouse tracking keeps terminals from handling clicks on hyperlinks, so the view opens them itself
func openBrowser(url string) error {
	commands := openers(url)
	if len(commands) == 0 {
		return fmt.Errorf("opening links is not supported on %s", runtime.GOOS)
	}
	var failure error
	for _, args := range commands {
		output, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		if err == nil {
			return nil
		}
		failure = fmt.Errorf("%s: %s", args[0], strings.TrimSpace(string(output)))
	}
	return failure
}
