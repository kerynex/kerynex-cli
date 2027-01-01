package cmd

import (
	"testing"

	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
)

func TestTaskTerminal(t *testing.T) {
	for n := range api.TaskState_name {
		if taskFinal(api.TaskState(n)) != (n >= 5) {
			t.Fatalf("state %d", n)
		}
	}
	for _, c := range newTaskCommand().Commands() {
		if c.Name() == "approve" || c.Flags().Lookup("approve") != nil {
			t.Fatal("approval must be interactive")
		}
	}
}
