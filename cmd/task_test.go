package cmd

import (
	"bytes"
	"connectrpc.com/connect"
	"context"
	"errors"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
	"strings"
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

type taskStream struct {
	apiv1connect.TaskServiceClient
	calls int
	gap   bool
}

func (s *taskStream) GetTask(_ context.Context, q *connect.Request[api.GetTaskRequest]) (*connect.Response[api.GetTaskResponse], error) {
	s.calls++
	final := &api.TaskSnapshot{TaskId: 9, Run: 2, Version: 8, State: api.TaskState_TASK_STATE_SUCCEEDED, ResultId: "sandbox-9-2"}
	if s.calls == 1 {
		e := &api.TaskSnapshot{TaskId: 9, Run: 2, Version: 7, State: api.TaskState_TASK_STATE_APPROVED}
		if s.gap {
			e.Version = 6
		}
		return connect.NewResponse(&api.GetTaskResponse{Task: final, Events: []*api.TaskSnapshot{e}, HasMore: true}), nil
	}
	if s.calls == 2 && !s.gap {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("private"))
	}
	if !s.gap && q.Msg.AfterVersion != 7 {
		return nil, errors.New("lost resume cursor")
	}
	return connect.NewResponse(&api.GetTaskResponse{Task: final, Events: []*api.TaskSnapshot{final}}), nil
}

func TestTaskReplay(t *testing.T) {
	o := taskOptions{id: 9, run: 2}
	var out, diag bytes.Buffer
	err := o.read(t.Context(), new(taskStream), "watch", &out, &diag)
	if err != nil || strings.Count(out.String(), "\n") != 2 || !strings.Contains(out.String(), "sandbox-9-2") || !strings.Contains(diag.String(), "retrying") || strings.Contains(diag.String(), "private") {
		t.Fatal("incorrect task replay")
	}
	out.Reset()
	if o.read(t.Context(), &taskStream{gap: true}, "watch", &out, &diag) == nil || strings.Contains(out.String(), "sandbox-9-2") {
		t.Fatal("accepted missing event")
	}
}
