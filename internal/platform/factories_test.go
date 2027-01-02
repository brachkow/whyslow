package platform_test

import (
	"sync/atomic"

	"github.com/brachkow/whyslow/internal/proc"
)

const myUID = 501

var lastPID atomic.Int64

// Every process gets its own pid, so two defaults never collide in one process list
func nextPID() int {
	return int(lastPID.Add(1)) + 1000
}

func makeProcess(overrides ...func(*proc.Info)) proc.Info {
	process := proc.Info{
		// Not 1 or 2, so a default process is neither a child of init nor a kernel thread
		PPID:       500,
		UID:        myUID,
		User:       "me",
		RSSKb:      2048,
		ElapsedSec: 60,
		Stat:       "S",
		TTY:        "??",
	}
	for _, override := range overrides {
		override(&process)
	}

	if process.PID == 0 {
		process.PID = nextPID()
	}
	if process.PGID == 0 {
		process.PGID = process.PID
	}
	if process.Name == "" {
		process.Name = "tool"
	}
	if process.Command == "" {
		process.Command = "/usr/local/bin/" + process.Name
	}
	if process.Args == "" {
		process.Args = process.Name + " run"
	}
	return process
}

func makeAnalyzed(overrides ...func(*proc.Info)) proc.Analyzed {
	return proc.Analyzed{Info: makeProcess(overrides...), Flags: []proc.Flag{}}
}

func withCommand(command string) func(*proc.Info) {
	return func(process *proc.Info) { process.Command = command }
}
