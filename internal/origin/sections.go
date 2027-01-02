package origin

import (
	"runtime"
	"slices"

	"github.com/brachkow/whyslow/internal/analyze"
	"github.com/brachkow/whyslow/internal/proc"
)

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
