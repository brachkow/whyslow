package ui

import "charm.land/bubbles/v2/key"

// Every key the list answers to, with the words the help shows for it
type keyMap struct {
	Move    key.Binding
	Select  key.Binding
	Expand  key.Binding
	Search  key.Binding
	Kill    key.Binding
	Quiet   key.Binding
	Sort    key.Binding
	Refresh key.Binding
	Live    key.Binding
	Help    key.Binding
	Quit    key.Binding
}

var keys = keyMap{
	Move:    key.NewBinding(key.WithKeys("up", "down", "j", "k"), key.WithHelp("↑↓/jk", "move")),
	Select:  key.NewBinding(key.WithKeys("shift+up", "shift+down", "J", "K"), key.WithHelp("shift+↑↓", "select several")),
	Expand:  key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter/click", "expand")),
	Search:  key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "search")),
	Kill:    key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "kill")),
	Quiet:   key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "quiet groups")),
	Sort:    key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "sort")),
	Refresh: key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "refresh")),
	Live:    key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "live")),
	Help:    key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
	Quit:    key.NewBinding(key.WithKeys("q", "esc"), key.WithHelp("q", "quit")),
}

func (k keyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.Move, k.Expand, k.Search, k.Kill, k.Sort, k.Help, k.Quit}
}

func (k keyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.Move, k.Select, k.Expand, k.Search},
		{k.Kill, k.Quiet, k.Sort, k.Refresh, k.Live},
		{k.Help, k.Quit},
	}
}
