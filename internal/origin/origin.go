// Package origin assigns every process to the group responsible for it.
package origin

import (
	"fmt"
	"path"
	"runtime"
	"slices"
	"strings"

	"github.com/brachkow/whyslow/internal/analyze"
	"github.com/brachkow/whyslow/internal/platform"
	"github.com/brachkow/whyslow/internal/proc"
)

type Input struct {
	Processes    []proc.Analyzed
	MyUID        int
	Home         string
	Services     map[int]platform.ServiceInfo
	AdopterPIDs  map[int]bool
	Cwds         map[int]string
	ProjectRoots map[string]string
	Ports        map[int][]int
	Rules        platform.Rules
}

type zombieParent struct {
	name string
	pid  int
}

type origin struct {
	section  proc.Section
	key      string
	title    string
	why      string
	location string
	// Set for zombies, which are grouped by the parent that never collected them
	zombieParent *zombieParent
}

var (
	shells            = []string{"fish", "zsh", "bash", "sh", "dash", "nu", "login", "sudo", "env"}
	inheritedSections = []proc.Section{proc.Leftovers, proc.Apps, proc.Projects, proc.Background}
)

const (
	maxShownCommands = 2
	defaultAppWhy    = "app"
	maxCommandLength = 40
)

func Tildify(file, home string) string {
	if file == home || strings.HasPrefix(file, home+"/") {
		return "~" + file[len(home):]
	}
	return file
}

// Login shells are reported as `-fish`
func isShell(process proc.Info) bool {
	return slices.Contains(shells, strings.TrimPrefix(process.Name, "-"))
}

// ShortCommand keeps the command recognizable while dropping long absolute paths, which may contain spaces
func ShortCommand(process proc.Info) string {
	rest := ""
	if after, found := strings.CutPrefix(process.Args, process.Command); found {
		rest = after
	} else if _, after, found := strings.Cut(process.Args, " "); found {
		rest = after
	}

	parts := []string{process.Name}
	for _, token := range strings.Fields(rest) {
		flag, value := "", token
		if strings.HasPrefix(token, "--") && strings.Contains(token, "=") {
			pieces := strings.Split(token, "=")
			flag, value = pieces[0], pieces[1]
		}
		if strings.Contains(value, "/") {
			value = path.Base(value)
		}
		if flag != "" {
			value = flag + "=" + value
		}
		parts = append(parts, value)
	}

	full := []rune(strings.Join(parts, " "))
	if len(full) > maxCommandLength {
		return string(full[:maxCommandLength-1]) + "…"
	}
	return string(full)
}

// AncestorsOf lists the parents of a process, the nearest first
func AncestorsOf(process proc.Analyzed, byPid map[int]*proc.Analyzed) []*proc.Analyzed {
	result := []*proc.Analyzed{}
	seen := map[int]bool{process.PID: true}

	for parent := byPid[process.PPID]; parent != nil && !seen[parent.PID]; parent = byPid[parent.PPID] {
		result = append(result, parent)
		seen[parent.PID] = true
	}
	return result
}

func isLeftover(process *proc.Analyzed) bool {
	return slices.ContainsFunc(process.Flags, func(flag proc.Flag) bool { return flag.Kind == proc.Orphan || flag.Kind == proc.Stale })
}

func plural(count int, one, many string) string {
	if count == 1 {
		return one
	}
	return many
}

type builder struct {
	Input
	byPid     map[int]*proc.Analyzed
	origins   map[int]*origin
	resolving map[int]bool
}

func (b *builder) service(process proc.Info) *platform.ServiceInfo {
	if service, known := b.Services[process.PID]; known {
		return &service
	}
	return nil
}

func (b *builder) appOf(process proc.Info) *platform.AppInfo {
	return b.Rules.AppOf(process, b.service(process))
}

func (b *builder) systemGroupOf(process proc.Info) *platform.SystemGroup {
	return b.Rules.SystemGroupOf(process, b.service(process))
}

func (b *builder) displayName(process proc.Info) string {
	if app := b.appOf(process); app != nil {
		return app.Name
	}
	return process.Name
}

// First ancestor outside the group that isn't a shell: the terminal, IDE or tool that started it
func (b *builder) launcherOf(process proc.Analyzed, groupPIDs map[int]bool) string {
	for _, ancestor := range AncestorsOf(process, b.byPid) {
		if groupPIDs[ancestor.PID] || isShell(ancestor.Info) {
			continue
		}
		if b.AdopterPIDs[ancestor.PID] {
			return ""
		}
		return b.displayName(ancestor.Info)
	}
	return ""
}

// A zombie has already exited; only its parent can clear it by collecting its exit status
func (b *builder) zombieOrigin(process *proc.Analyzed) *origin {
	parent := b.byPid[process.PPID]
	parentName, location := fmt.Sprintf("pid %d", process.PPID), ""
	if parent != nil {
		parentName, location = b.displayName(parent.Info), parent.Command
	}
	return &origin{section: proc.Leftovers, key: fmt.Sprintf("zombie:%d", process.PPID), location: location, zombieParent: &zombieParent{name: parentName, pid: process.PPID}}
}

func (b *builder) leftoverOrigin(process *proc.Analyzed) *origin {
	if process.IsZombie() {
		return b.zombieOrigin(process)
	}
	cwd := b.Cwds[process.PID]
	why := "`" + ShortCommand(process.Info) + "`"
	if root := b.ProjectRoots[cwd]; root != "" {
		why += " in project " + path.Base(root)
	} else if cwd != "" {
		why += " in " + Tildify(cwd, b.Home)
	}
	return &origin{section: proc.Leftovers, key: fmt.Sprintf("leftover:%d", process.PID), title: process.Name, why: why, location: cwd}
}

func (b *builder) ownOrigin(process *proc.Analyzed) *origin {
	if app := b.appOf(process.Info); app != nil {
		why := app.Why
		if why == "" {
			why = defaultAppWhy
		}
		return &origin{section: proc.Apps, key: app.Key, title: app.Name, why: why, location: app.Location}
	}

	cwd := b.Cwds[process.PID]
	root := b.ProjectRoots[cwd]
	if process.UID == b.MyUID && root != "" {
		return &origin{section: proc.Projects, key: "project:" + root, title: path.Base(root), location: root}
	}

	service := b.service(process.Info)
	if service != nil && service.Kind != platform.App && !service.System {
		location := service.Location
		if location == "" {
			location = process.Command
		}
		return &origin{section: proc.Background, key: "agent:" + service.Label, title: process.Name, why: service.Why, location: location}
	}

	detached := process.UID == b.MyUID && b.AdopterPIDs[process.PPID] && strings.Contains(process.Stat, "s") && service == nil
	if detached && b.systemGroupOf(process.Info) == nil {
		why := "detached from its terminal"
		if cwd != "" {
			why += ", started in " + Tildify(cwd, b.Home)
		}
		return &origin{section: proc.Background, key: fmt.Sprintf("detached:%d", process.PID), title: process.Name, why: why, location: process.Command}
	}

	return nil
}

// init and per-user service managers sit above everything, whatever directory they started in
func (b *builder) adopterOrigin(process *proc.Analyzed) *origin {
	key, why := "system:"+process.Name, "init process, adopts orphaned processes"
	if system := b.systemGroupOf(process.Info); system != nil {
		key, why = system.Key, system.Why
	}
	return &origin{section: proc.System, key: key, title: process.Name, why: why, location: process.Command}
}

func (b *builder) fallbackOrigin(process *proc.Analyzed) *origin {
	if system := b.systemGroupOf(process.Info); system != nil {
		return &origin{section: proc.System, key: system.Key, title: system.Title, why: system.Why, location: process.Command}
	}
	if process.UID != b.MyUID {
		return &origin{section: proc.Background, key: "system:" + process.Name, title: process.Name, why: "system-wide helper, runs as " + process.User, location: process.Command}
	}

	starter := b.Rules.AdopterName
	if parent := b.byPid[process.PPID]; parent != nil {
		starter = b.displayName(parent.Info)
	}
	return &origin{section: proc.Other, key: "other:" + process.Name, title: process.Name, why: "started by " + starter, location: process.Command}
}

// The origin a process takes over from its parent, or nil
func (b *builder) inherited(process *proc.Analyzed) *origin {
	parent := b.byPid[process.PPID]
	// Adopters and the kernel parent everything, so they say nothing about where a process came from.
	// A parent that is still being resolved means the parent links form a loop
	if parent == nil || parent.PID == 0 || b.AdopterPIDs[parent.PID] || b.resolving[parent.PID] {
		return nil
	}
	parentOrigin := b.resolve(parent)
	if slices.Contains(inheritedSections, parentOrigin.section) {
		return parentOrigin
	}
	return nil
}

func (b *builder) leftoverRoot(process *proc.Analyzed) *proc.Analyzed {
	if isLeftover(process) {
		return process
	}
	for _, ancestor := range AncestorsOf(*process, b.byPid) {
		if isLeftover(ancestor) {
			return ancestor
		}
	}
	return nil
}

func (b *builder) resolve(process *proc.Analyzed) *origin {
	if cached := b.origins[process.PID]; cached != nil {
		return cached
	}
	b.resolving[process.PID] = true
	defer delete(b.resolving, process.PID)

	result := b.findOrigin(process)
	b.origins[process.PID] = result
	return result
}

func (b *builder) findOrigin(process *proc.Analyzed) *origin {
	if root := b.leftoverRoot(process); root != nil {
		return b.leftoverOrigin(root)
	}
	if b.AdopterPIDs[process.PID] {
		return b.adopterOrigin(process)
	}
	if own := b.ownOrigin(process); own != nil {
		return own
	}
	if inherited := b.inherited(process); inherited != nil {
		return inherited
	}
	return b.fallbackOrigin(process)
}

func (b *builder) projectWhy(members []proc.Analyzed, pids map[int]bool) string {
	jobs := []proc.Analyzed{}
	for _, member := range members {
		parent := b.byPid[member.PPID]
		if !isShell(member.Info) && (parent == nil || !pids[parent.PID] || isShell(parent.Info)) {
			jobs = append(jobs, member)
		}
	}
	slices.SortStableFunc(jobs, func(a, b proc.Analyzed) int { return analyze.ByCPU(a.Weight(), b.Weight()) })

	commands := []string{}
	for _, job := range jobs {
		if command := "`" + ShortCommand(job.Info) + "`"; !slices.Contains(commands, command) {
			commands = append(commands, command)
		}
	}
	more := ""
	if len(commands) > maxShownCommands {
		more = fmt.Sprintf(" +%d more", len(commands)-maxShownCommands)
	}
	shown := "idle shells"
	if len(commands) > 0 {
		shown = strings.Join(commands[:min(maxShownCommands, len(commands))], ", ")
	}

	first := members[0]
	if len(jobs) > 0 {
		first = jobs[0]
	}
	source := "detached"
	if launcher := b.launcherOf(first, pids); launcher != "" {
		source = "from " + launcher
	}
	return fmt.Sprintf("%s%s %s", shown, more, source)
}

func (b *builder) group(members []proc.Analyzed) proc.Group {
	result := b.resolve(&members[0])
	pids := map[int]bool{}
	group := proc.Group{ID: result.key, Section: result.section, Title: result.title, Why: result.why, Processes: members, Ports: []int{}, Flags: []proc.Flag{}}
	if result.location != "" {
		group.Location = Tildify(result.location, b.Home)
	}

	for _, member := range members {
		pids[member.PID] = true
		group.CPUPercent += member.CPUPercent
		group.RSSKb += member.RSSKb
		group.ElapsedSec = max(group.ElapsedSec, member.ElapsedSec)
		for _, port := range b.Ports[member.PID] {
			if !slices.Contains(group.Ports, port) {
				group.Ports = append(group.Ports, port)
			}
		}
		// The first flag of each kind stands for the group
		for _, flag := range member.Flags {
			if !slices.ContainsFunc(group.Flags, func(known proc.Flag) bool { return known.Kind == flag.Kind }) {
				group.Flags = append(group.Flags, flag)
			}
		}
	}
	slices.Sort(group.Ports)

	count := len(members)
	if zombie := result.zombieParent; zombie != nil {
		group.Title = fmt.Sprintf("%s of %s", plural(count, "zombie", fmt.Sprintf("%d zombies", count)), zombie.name)
		group.Why = fmt.Sprintf("exited, but %s (%d) never collected %s. Uses no memory, goes away when the parent exits", zombie.name, zombie.pid, plural(count, "it", "them"))
		return group
	}
	if result.section == proc.Projects {
		group.Why = b.projectWhy(members, pids)
	}
	if result.section == proc.Apps && result.why == defaultAppWhy && count > 1 {
		heaviest := slices.MaxFunc(members, func(a, b proc.Analyzed) int { return -analyze.ByCPU(a.Weight(), b.Weight()) })
		if heaviest.CPUPercent >= 1 {
			group.Why = "app, busiest: " + heaviest.Name
		}
	}
	if result.section == proc.Leftovers && count > 1 {
		group.Why = fmt.Sprintf("%s, with %d children", result.why, count-1)
	}
	return group
}

// BuildGroups resolves an origin for every process and merges processes that share one
func BuildGroups(input Input) []proc.Group {
	b := &builder{Input: input, byPid: map[int]*proc.Analyzed{}, origins: map[int]*origin{}, resolving: map[int]bool{}}
	for index := range input.Processes {
		b.byPid[input.Processes[index].PID] = &input.Processes[index]
	}

	// Groups keep the order in which their first process appeared
	order := []string{}
	members := map[string][]proc.Analyzed{}
	for index := range input.Processes {
		key := b.resolve(&input.Processes[index]).key
		if _, known := members[key]; !known {
			order = append(order, key)
		}
		members[key] = append(members[key], input.Processes[index])
	}

	groups := make([]proc.Group, 0, len(order))
	for _, key := range order {
		groups = append(groups, b.group(members[key]))
	}
	return groups
}

var SectionOrder = []proc.Section{proc.Leftovers, proc.Projects, proc.Apps, proc.Background, proc.System, proc.Other}

var sectionTitles = map[proc.Section]string{
	proc.Leftovers:  "Suspected leftovers",
	proc.Projects:   "Your projects",
	proc.Apps:       "Apps",
	proc.Background: "Background agents",
	proc.System:     "System",
	proc.Other:      "Other",
}

func SectionTitle(section proc.Section) string {
	if section == proc.System && runtime.GOOS == "darwin" {
		return "macOS"
	}
	return sectionTitles[section]
}

const (
	quietCPUPercent = 1
	quietRSSKb      = 100 * 1024
)

// IsQuiet tells whether a group is hidden until the user asks for everything
func IsQuiet(group proc.Group) bool {
	alwaysShown := group.Section == proc.Leftovers || group.Section == proc.Projects
	return !alwaysShown && len(group.Flags) == 0 && group.CPUPercent < quietCPUPercent && group.RSSKb < quietRSSKb
}

type SectionView struct {
	Section    proc.Section `json:"section"`
	Groups     []proc.Group `json:"groups"`
	QuietCount int          `json:"quietCount"`
}

// ArrangeSections sorts groups into sections and leaves out the empty ones
func ArrangeSections(groups []proc.Group, sorter analyze.Sorter, showQuiet bool) []SectionView {
	views := []SectionView{}
	for _, section := range SectionOrder {
		inSection := []proc.Group{}
		for _, group := range groups {
			if group.Section == section {
				inSection = append(inSection, group)
			}
		}
		slices.SortStableFunc(inSection, func(a, b proc.Group) int { return sorter(a.Weight(), b.Weight()) })

		shown := inSection
		if !showQuiet {
			shown = slices.DeleteFunc(slices.Clone(inSection), IsQuiet)
		}
		if len(inSection) > 0 {
			views = append(views, SectionView{Section: section, Groups: shown, QuietCount: len(inSection) - len(shown)})
		}
	}
	return views
}
