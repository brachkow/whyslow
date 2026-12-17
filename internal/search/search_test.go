package search_test

import (
	"reflect"
	"testing"

	"github.com/brachkow/whyslow/internal/proc"
	"github.com/brachkow/whyslow/internal/search"
)

const myUID = 501

func makeAnalyzed(pid int, name, args string) proc.Analyzed {
	return proc.Analyzed{
		Info: proc.Info{
			PID:        pid,
			PPID:       500,
			PGID:       pid,
			UID:        myUID,
			User:       "me",
			RSSKb:      2048,
			ElapsedSec: 60,
			Stat:       "S",
			TTY:        "??",
			Command:    "/usr/local/bin/" + name,
			Name:       name,
			Args:       args,
		},
		Flags: []proc.Flag{},
	}
}

func makeGroups() []proc.Group {
	vite := makeAnalyzed(101, "node", "node vite --port 5173")
	lazygit := makeAnalyzed(102, "lazygit", "lazygit")
	site := proc.Group{
		ID:        "project:site",
		Section:   proc.Projects,
		Title:     "site",
		Why:       "`pnpm dev` from Ghostty",
		Location:  "~/Projects/site",
		Processes: []proc.Analyzed{vite, lazygit},
		Ports:     []int{5173},
		Flags:     []proc.Flag{},
	}
	firefox := proc.Group{
		ID:        "app:Firefox",
		Section:   proc.Apps,
		Title:     "Firefox",
		Why:       "app",
		Processes: []proc.Analyzed{},
		Ports:     []int{},
		Flags:     []proc.Flag{},
	}
	return []proc.Group{site, firefox}
}

func TestGroups(t *testing.T) {
	whole := search.Match{All: true}
	only := func(pids ...int) search.Match {
		match := search.Match{PIDs: map[int]bool{}}
		for _, pid := range pids {
			match.PIDs[pid] = true
		}
		return match
	}

	cases := []struct {
		name  string
		query string
		ports map[int][]int
		want  search.Matches
	}{
		{"does not filter on an empty query", "   ", nil, nil},
		{"matches group titles case-insensitively", "FIREFOX", nil, search.Matches{"app:Firefox": whole}},
		{"matches the why line", "ghostty", nil, search.Matches{"project:site": whole}},
		{"matches the location", "projects/site", nil, search.Matches{"project:site": whole}},
		{"matches group ports", ":5173", nil, search.Matches{"project:site": whole}},
		{"narrows a group to the processes that matched", "lazygit", nil, search.Matches{"project:site": only(102)}},
		{"matches a process by pid", "101", nil, search.Matches{"project:site": only(101)}},
		{"matches a process by its own ports", ":9229", map[int][]int{102: {9229}}, search.Matches{"project:site": only(102)}},
		{"requires every term to match", "node lazygit", nil, search.Matches{}},
		{"hides groups without matches", "telegram", nil, search.Matches{}},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			groups := makeGroups()

			got := search.Groups(groups, test.query, test.ports)

			// A nil result means "no search", an empty one "nothing matched", so they must not be mixed up
			if (got == nil) != (test.want == nil) {
				t.Fatalf("Groups(%q) = %#v, want %#v", test.query, got, test.want)
			}
			if len(got) != len(test.want) {
				t.Fatalf("Groups(%q) = %#v, want %#v", test.query, got, test.want)
			}
			for id, want := range test.want {
				if !reflect.DeepEqual(got[id], want) {
					t.Errorf("Groups(%q)[%q] = %#v, want %#v", test.query, id, got[id], want)
				}
			}
		})
	}
}
