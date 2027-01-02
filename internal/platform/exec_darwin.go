package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// C locale keeps the `%cpu` decimal separator a dot
var cLocale = append(os.Environ(), "LC_ALL=C")

// Output and exit code of a command; a command that could not start counts as exit code 1
func run(name string, args ...string) (string, int) {
	command := exec.Command(name, args...)
	command.Env = cLocale
	output, err := command.Output()
	if err == nil {
		return string(output), 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(output), exit.ExitCode()
	}
	return string(output), 1
}

func runOrError(name string, args ...string) (string, error) {
	output, code := run(name, args...)
	if code != 0 {
		return "", fmt.Errorf("%s %s exited with %d", name, strings.Join(args, " "), code)
	}
	return output, nil
}
