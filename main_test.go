package main

import (
	"github.com/urfave/cli"
	"os"
	"strings"
	"testing"
)

func TestCommandInventory(t *testing.T) {
	app := newApp()
	want, err := os.ReadFile("docs/performance/before/commands.txt")
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(want)), "\n") {
		names, _, _ := strings.Cut(line, "  ")
		expected[names] = true
	}
	delete(expected, "help, ?, ？")
	var check func(string, []cli.Command)
	check = func(prefix string, cmds []cli.Command) {
		for _, c := range cmds {
			if c.Hidden {
				continue
			}
			key := prefix + strings.Join(c.Names(), ", ")
			if !expected[key] {
				t.Errorf("unexpected command or alias %q", key)
			}
			delete(expected, key)
			check(prefix+c.Name+" ", c.Subcommands)
		}
	}
	check("", app.Commands)
	if len(expected) != 0 {
		t.Fatal(expected)
	}
	if app.Command("exit") == nil {
		t.Fatal("hidden quit alias missing")
	}
}
