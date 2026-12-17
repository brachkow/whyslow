// Package kill sends signals to processes.
package kill

import (
	"errors"
	"syscall"
)

type Failure struct {
	PID   int
	Error string
}

type Result struct {
	Killed []int
	Failed []Failure
}

// Processes signals each pid. One that is already gone counts as neither killed nor failed
func Processes(pids []int, signal syscall.Signal) Result {
	result := Result{}

	for _, pid := range pids {
		err := syscall.Kill(pid, signal)
		if err == nil {
			result.Killed = append(result.Killed, pid)
			continue
		}
		if errors.Is(err, syscall.ESRCH) {
			continue
		}
		reason := err.Error()
		if errors.Is(err, syscall.EPERM) {
			reason = "permission denied"
		}
		result.Failed = append(result.Failed, Failure{PID: pid, Error: reason})
	}

	return result
}

// NudgeParent sends SIGCHLD, which tells a parent that a child finished and prompts well-behaved programs to collect their zombies
func NudgeParent(pid int) bool {
	return syscall.Kill(pid, syscall.SIGCHLD) == nil
}
