// whyslow explains what runs on your computer and why.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/fang/v2"
	"github.com/spf13/cobra"

	"github.com/brachkow/whyslow/internal/analyze"
	"github.com/brachkow/whyslow/internal/format"
	"github.com/brachkow/whyslow/internal/origin"
	"github.com/brachkow/whyslow/internal/platform"
	"github.com/brachkow/whyslow/internal/snapshot"
	"github.com/brachkow/whyslow/internal/ui"
)

const listTitleWidth = 28

func runInteractive(*cobra.Command, []string) error {
	_, err := tea.NewProgram(ui.New(platform.Current())).Run()
	return err
}

func printSections(sections []origin.SectionView) {
	for _, view := range sections {
		fmt.Printf("\n%s\n", origin.SectionTitle(view.Section))
		for _, group := range view.Groups {
			ports := ""
			if len(group.Ports) > 0 {
				ports = "  " + format.PortsLabel(group.Ports, 0)
			}
			flags := ""
			if len(group.Flags) > 0 {
				kinds := make([]string, 0, len(group.Flags))
				for _, flag := range group.Flags {
					kinds = append(kinds, string(flag.Kind))
				}
				flags = fmt.Sprintf("  [%s]", strings.Join(kinds, ", "))
			}
			title := []rune(group.Title)
			fmt.Printf("  %-*s%4d%7s%7s%8s  %s%s%s\n",
				listTitleWidth, string(title[:min(listTitleWidth, len(title))]),
				len(group.Processes),
				format.CPU(group.CPUPercent),
				format.Memory(float64(group.RSSKb)),
				format.Duration(group.ElapsedSec),
				group.Why, ports, flags,
			)
		}
		if view.QuietCount > 0 {
			fmt.Printf("  + %d quiet, --all to show\n", view.QuietCount)
		}
	}
}

func listCommand() *cobra.Command {
	var all, asJSON bool
	command := &cobra.Command{
		Use:   "list",
		Short: "Print what runs and why",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			taken, err := snapshot.Take(platform.Current())
			if err != nil {
				return err
			}
			sections := origin.ArrangeSections(taken.Groups, analyze.ByCPU, all)
			if !asJSON {
				printSections(sections)
				return nil
			}
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			return encoder.Encode(sections)
		},
	}
	command.Flags().BoolVar(&all, "all", false, "also show quiet groups")
	command.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return command
}

func main() {
	root := &cobra.Command{
		Use:   "whyslow",
		Short: "What runs on your computer and why",
		Long:  "whyslow groups processes by who is responsible for them, flags orphaned, stale and runaway ones, and can kill them.\nWithout a command it opens the interactive view.",
		Args:  cobra.NoArgs,
		RunE:  runInteractive,
	}
	root.AddCommand(listCommand())

	if err := fang.Execute(context.Background(), root); err != nil {
		os.Exit(1)
	}
}
