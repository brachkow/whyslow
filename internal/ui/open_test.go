package ui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestPortAt(t *testing.T) {
	ports := []int{5173, 3000}
	cases := []struct {
		name   string
		column int
		port   int
		hit    bool
	}{
		{"before the ports", portsStart - 1, 0, false},
		{"first column of the first port", portsStart, 5173, true},
		{"last column of the first port", portsStart + 4, 5173, true},
		{"gap between ports", portsStart + 5, 0, false},
		{"first column of the second port", portsStart + 6, 3000, true},
		{"after the ports", portsStart + 11, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			port, hit := portAt(ports, c.column)
			if port != c.port || hit != c.hit {
				t.Fatalf("column %d: got %d, %v, want %d, %v", c.column, port, hit, c.port, c.hit)
			}
		})
	}
}

func TestPortAtWithoutPorts(t *testing.T) {
	if _, hit := portAt(nil, portsStart); hit {
		t.Fatal("expected no hit")
	}
}

func TestClickOnPortOpensIt(t *testing.T) {
	model := testModel(t, 3, 120, 30)
	var opened []string
	openURL = func(url string) error { opened = append(opened, url); return nil }
	t.Cleanup(func() { openURL = openBrowser })
	firstGroupLine := headerRows + monitorRows + 2

	model.Update(tea.MouseClickMsg{X: portsStart + 1, Y: firstGroupLine, Button: tea.MouseLeft})

	if len(opened) != 1 || opened[0] != "http://localhost:3000" {
		t.Fatalf("opened %v", opened)
	}
}
