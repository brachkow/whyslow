# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

whyslow is a terminal tool written in Go (Bubble Tea v2, Lip Gloss v2, Bubbles v2, Cobra with Fang) that explains what runs on macOS and Linux and why: it groups processes by who is responsible for them, flags orphaned, stale and runaway ones, and can kill them.

## Commands

Tools come from `mise.toml` (go, golangci-lint). Use that Go (`mise which go`): the Homebrew `go` on this machine is older and would download its own toolchain.

```sh
go run .                                  # run the interactive view from source
go run . list --all                       # non-interactive output, quickest way to inspect classification
go build -o bin/whyslow .                 # `bin/` is ignored by git
mise run install                          # installs the global `whyslow` into ~/.local/bin (plain `go install` lands in mise's Go folder, which comes first on the PATH inside this project and shadows the installed copy with a stale one)
go test ./...
go test ./internal/origin -run TestBuildGroups   # single package / test name
golangci-lint run ./...                   # and again with GOOS=linux for the Linux-only files
gofmt -l .                                # lists files that need formatting
docker compose -f test/linux/compose.yaml run --build --rm -T test        # test suite inside a Linux container
docker compose -f test/linux/compose.yaml run --build --rm linux whyslow  # interactive view inside that container, next to a sample project and a leftover
```

## Architecture

One snapshot flows through these layers, one package each under `internal/`. `proc` holds the shared types.

1. **`platform`** — everything OS-specific behind the `Platform` interface (`types.go`), returned by `Current()`. `darwin.go` uses `ps`, `lsof`, `launchctl`, `vm_stat`, `sysctl` and parses launchd plists with `howett.net/plist`; `linux.go` reads `/proc` directly (no `ps`/`lsof`/`ss`) and gets services and desktop apps from systemd cgroups. Only `darwin.go`, `exec_darwin.go` and `linux.go` carry build constraints. Parsers (`*_parse.go`), rules (`*_rules.go`) and the run queue estimator have none, so their tests run on any OS. Each platform provides `Rules` (`AppOf`, `SystemGroupOf`, `AdopterName`): pure classification rules used by the shared code.
2. **`analyze`** — `Tracker` turns raw processes into `proc.Analyzed` with CPU % and flags. CPU is the cputime delta between two samples taken 1s apart (`snapshot`), not `ps %cpu`. Thresholds are the fixed `DefaultThresholds`; there is no config file. Orphan detection relies on `Context`: `AdopterPIDs` (pid 1, plus `systemd --user` on Linux), `ManagedPIDs` (started by launchd/systemd) and `SelfPID` (whyslow never flags itself).
3. **`origin`** — `BuildGroups` assigns every process an origin and merges them into `proc.Group`s per section (leftovers, projects, apps, background, system, other). Resolution order per process: leftover tree (orphan/stale root and its descendants; zombies grouped by parent) → adopters → own origin (app, project by working directory, non-system service, detached daemon) → inherit from parent (only for leftovers/apps/projects/background, never from adopters) → system group → other. Projects come from `projects` (nearest `.git`, then package manifests, never `$HOME`). `sections.go` arranges the finished groups into sections for the views and decides which ones are quiet.
4. **`snapshot`** — glue: two samples for the tracker, then working directories, ports and detailed service definitions for grouping.
5. **`flow`** — logic of the live monitor strip, all pure: rates from counter deltas, `Assess` (levels per resource and a one-line verdict, which the view does not show), the thresholds, and the dot streams (`Stream`, `Queue`).
6. **`ui`** — the Bubble Tea program. `app.go` is the model with all state and `Update`, `input.go` handles keys and the mouse, `selection.go` holds the cursor and the shift-selection, `kill.go` works out what a kill would hit and deals with zombies, `view.go` renders the model, `layout.go` holds the row model, the scrolling window and line→row mapping for mouse clicks. `poll.go` reads CPU times (gopsutil), memory, run queue and free disk space every second through a command that sleeps and reports back, independent of the snapshot, which refreshes on `r`, or every second in live mode (`R`): each monitor tick also runs `snapshot.Live.Next`, which keeps the CPU tracker between ticks, so it needs one `ps` sample per tick. It rereads working directories and ports every 5 seconds and in between looks up only new processes. A result from before the last toggle is dropped by comparing its `*snapshot.Live`. `monitor.go` draws the strip as a diagram: CPU, Memory and Swap boxes whose borders take the state color, a queue of dots inside the CPU box for waiting threads, and two pipes with moving dots between Memory and Swap. Keep it a diagram: versions built from gauges, legends and history graphs were rejected as unreadable and dull. `overlay.go` draws the kill and help dialogs over the screen with Lip Gloss layers, `tree.go` orders an expanded group as a process tree with `lipgloss/tree`, `keys.go` is the key map the help is generated from.

`main.go` is the command line: the interactive view by default and `list [--all] [--json]`.

## Things that are easy to get wrong

- Testing kills against real processes: only ever kill processes you started yourself (spawn a throwaway `sleep`/`perl` and select it, e.g. via `/` search). The first Leftovers row is usually a real user process.
- Zombies can't be killed; `x` nudges the parent with SIGCHLD and only then offers to stop the parent.
- `rebuild()` recomputes the rows and has to run after anything that changes the snapshot, search, sort or expanded groups. The animation and monitor messages skip it on purpose.
- A selected row is drawn inverted span by span (`renderLine`), because Lip Gloss styles do not nest.
- The process tree relies on `lipgloss/tree` printing exactly one line per process; `processTree` falls back to plain commands when that does not hold.
- Shift is detected from the key modifier and from an uppercase `J`/`K`, because not every terminal reports the modifier.
- Where a figure may be missing, functions return a `(value, ok)` pair, a nil pointer or an empty string. `SwapUsage.Growable` marks macOS swap, which has no fixed total.
- A file named `darwin_parse.go` is not limited to macOS; only a name ending in `_darwin.go` is.
- macOS `ps` reads the terminal as `tdev`, not `tty`: resolving `tty` names costs ps about 150 ms of CPU per run, which live mode would pay every second.
- macOS `ps` `comm` is the full executable path (may contain spaces), Linux `comm` is 15 chars; `proc.Info.Command`/`Name` normalize this.
- macOS has no live run queue figure. `platform/darwin_load.go` recovers it from the change between two load average readings (the kernel folds an integer thread count into the average every 5 seconds). The plain load average lags about a minute in both directions, so never show it as "threads waiting".
- A live run queue is spiky, so `poll.go` only counts threads as waiting when the queue stayed high for `sustainSec`.
- On macOS that queue rests on a kernel sample up to 5 seconds old, so after a burst it lags behind the CPU. `flow.WaitingForCore` counts nothing as waiting unless the CPU was at least `SaturatedShare` busy over the last second.
- Linux times in `/proc/<pid>/stat` are in USER_HZ (100) ticks; memory is read from `status` VmRSS because page size varies on arm64.

## Tooling notes

- `test/linux/` runs as a regular user with `init: true`, so orphans are adopted by pid 1 like on a real system. It has no systemd or desktop session; app scopes, unit files and `systemd --user` adoption are covered by unit tests with fixtures instead.
- This project was first written in TypeScript with Ink; that version is in the git history before the Go port.
