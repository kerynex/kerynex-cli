package cmd

import (
	"bytes"
	"strings"
	"testing"
)

func TestWorkspaceRejectsAmbiguousInput(t *testing.T) {
	t.Setenv("KERYNEX_SERVER", "http://localhost:1")
	t.Setenv("KERYNEX_TOKEN", "test")
	for _, args := range [][]string{
		{"find", "--thread", "8"},
		{"find", "--from", "200", "--until", "100"},
		{"find", "--before", "21"},
		{"revisions"},
		{"forget", "--chat", "21", "--agent", "8"},
		{"remember", "--chat", "21", "--agent", "8", "private-content"},
		{"remember", "--chat", "21", "--agent", "8"},
	} {
		cmd := newWorkspaceCommand()
		cmd.SetArgs(args)
		cmd.SetIn(strings.NewReader("  "))
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		if err := cmd.Execute(); err == nil || strings.Contains(err.Error()+out.String(), "private-content") {
			t.Fatal("invalid workspace command was accepted or echoed input")
		}
	}
}
