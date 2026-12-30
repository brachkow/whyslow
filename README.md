# whyslow

Answers what runs on your computer and why, on macOS and Linux. Processes are grouped by who is responsible for them, with a one-line explanation for each group, and you can kill a whole group or a single process. A strip at the top shows live whether the machine is slow right now, and why.

Written in Go with [Bubble Tea](https://charm.land/bubbletea), Lip Gloss and Bubbles.

## Setup

```sh
mise install                 # brings Go and golangci-lint
mise run install             # builds `whyslow` into ~/.local/bin
```

`go build -o bin/whyslow .` builds into the repository instead, and `go run .` runs from source

## Usage

```sh
whyslow                          # interactive view
whyslow list [--all] [--json]    # print what runs and why
```

Keys in the interactive view: `↑↓`/`jk` or the mouse wheel move, `shift+↑↓` selects several rows, Enter or a click expands or collapses a group, `/` searches (Enter keeps the filter, Esc clears it), `x` kills the selection with its children, `a` shows quiet groups, `s` cycles the sort between CPU, memory and runtime, `r` refreshes the list, `R` turns live mode on or off (the list refreshes every second, together with the CPU box), `?` shows all keys, `q` quits.

An expanded group shows its processes as a tree, children under the process that started them. `x` opens a dialog that names what it will stop: `y` sends SIGTERM, `f` sends SIGKILL, any other key cancels. whyslow never kills itself. On a zombie, `x` first asks its parent to collect it and only offers to stop the parent if it ignores that

## Live monitor

A diagram at the top shows the CPU with one bar per core and the threads waiting for a core, memory with its compressed part, and swap with the free disk space. Dots move through the pipes between memory and swap while memory is written to disk or read back

## Sections

- **Suspected leftovers** — orphaned, stale or suspended processes, with the command they ran and where
- **Your projects** — processes working inside a repository (found via `.git` or a package manifest), with the commands running there, who started them (terminal, IDE, multiplexer) and listening ports
- **Apps** — everything that belongs to an app, including helpers and child processes. On macOS that is an `.app` bundle (iOS Simulator devices are grouped together), on Linux the systemd scope a desktop environment starts each app in, named from its `.desktop` file, or a Snap
- **Background agents** — services that didn't ship with the OS: LaunchAgents/LaunchDaemons matched to their plist on macOS, systemd services and user services with units in `/etc` or your home on Linux, Docker containers, plus self-daemonized processes and system-wide helpers
- **macOS / System** — the OS itself, with a built-in description for common heavy services (Spotlight, Time Machine, journald, PipeWire…), otherwise their launchd label, systemd unit or framework. On Linux all kernel threads form one group
- **Other** — the rest, explained by their parent

Groups with under 1% CPU and 100M memory are hidden in Apps, Background, macOS/System and Other until you press `a`

## Flags

- **orphan** — your process whose parent exited and that got adopted by launchd, init or `systemd --user`, while it doesn't look like an intentional daemon: the service manager didn't start it, it isn't a session leader, and either its process group leader is gone or it still holds a terminal
- **stale** — an orphan alive longer than 30 minutes, or a zombie or a job suspended with Ctrl+Z left for more than 10 minutes
- **runaway** — at least 80% CPU for longer than 10 minutes

An orphan can still be doing useful work, for example a long job started in the background by a tool whose shell has exited. Check the command and directory before killing it

## Linux

Everything is read from `/proc`, so no `ps`, `lsof` or `ss` is needed. Ports and working directories are only visible for your own processes, like on macOS

## Development

```sh
go test ./...
golangci-lint run ./...
GOOS=linux golangci-lint run ./...                                        # the Linux-only files
docker compose -f test/linux/compose.yaml run --build --rm -T test        # the test suite on Linux
docker compose -f test/linux/compose.yaml run --build --rm linux          # `list` on Linux, next to a sample project and a leftover
docker compose -f test/linux/compose.yaml run --build --rm linux whyslow  # the interactive view on Linux
```

OS-specific code lives in `internal/platform`: `darwin.go` and `linux.go` implement the same `Platform` interface
