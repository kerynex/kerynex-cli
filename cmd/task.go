package cmd

import (
	"errors"
	"os"
	"os/signal"
	"time"

	"connectrpc.com/connect"
	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
	"github.com/spf13/cobra"
)

func init() { rootCmd.AddCommand(newTaskCommand()) }

type taskOptions struct {
	account            string
	id, after, version int64
	run                int32
	once               bool
}

func newTaskCommand() *cobra.Command {
	root := &cobra.Command{Use: "task", Short: "Track agent runs without approving actions"}
	for _, spec := range []struct{ name, desc string }{
		{"get", "Print the current snapshot or a previous run"},
		{"watch", "Follow ordered snapshots as JSONL until a terminal state"},
		{"result", "Print a final snapshot including state and receipt"},
		{"cancel", "Cancel the exact run and version you inspected"},
	} {
		o := new(taskOptions)
		c := &cobra.Command{Use: spec.name, Short: spec.desc, Args: cobra.NoArgs, RunE: o.execute}
		f := c.Flags()
		f.StringVar(&o.account, "account", "", "saved account")
		f.Int64Var(&o.id, "id", 0, "task ID")
		f.Int32Var(&o.run, "run", 0, "run number (defaults to latest, required to cancel)")
		if spec.name == "watch" {
			f.Int64Var(&o.after, "after", 0, "exclusive event version")
			f.BoolVar(&o.once, "once", false, "drain available events and exit")
		}
		if spec.name == "cancel" {
			f.Int64Var(&o.version, "version", 0, "expected snapshot version")
		}
		root.AddCommand(c)
	}
	return root
}

func (o *taskOptions) execute(cmd *cobra.Command, _ []string) error {
	if o.id <= 0 || o.run < 0 || o.after < 0 || cmd.Name() == "cancel" && (o.run == 0 || o.version <= 0) {
		return errors.New("invalid or missing task ID, run or version")
	}
	server, token, err := (&messageOptions{account: o.account}).credentials()
	if err != nil {
		return err
	}
	httpClient, auth := automationTransport(token)
	c := apiv1connect.NewTaskServiceClient(httpClient, server, auth)
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer stop()
	out := cmd.OutOrStdout()
	if cmd.Name() == "cancel" {
		response, err := c.UpdateTask(ctx, connect.NewRequest(&api.UpdateTaskRequest{TaskId: o.id, Run: o.run, Version: o.version, Action: api.TaskAction_TASK_ACTION_CANCEL}))
		if err != nil {
			return rpcError(err)
		}
		if err = writeJSON(out, response.Msg); err != nil {
			return err
		}
		if !response.Msg.Applied {
			return errors.New("task changed or already finished")
		}
		return nil
	}
	q := &api.GetTaskRequest{TaskId: o.id, Run: o.run, AfterVersion: o.after}
	for {
		r, err := c.GetTask(ctx, connect.NewRequest(q))
		if err != nil {
			return rpcError(err)
		}
		t := r.Msg.Task
		if t == nil || t.TaskId != o.id || o.run > 0 && t.Run != o.run || t.Version < q.AfterVersion {
			return errors.New("invalid snapshot or cursor")
		}
		finished := taskFinal(t.State)
		if cmd.Name() != "watch" {
			if cmd.Name() == "result" && !finished {
				return errors.New("run has not finished")
			}
			return writeJSON(out, t)
		}
		for _, e := range r.Msg.Events {
			if e.TaskId != o.id || o.run > 0 && e.Run != o.run || e.Version <= q.AfterVersion || e.Version > t.Version {
				return errors.New("unexpected task event")
			}
			if err = writeJSON(out, e); err != nil {
				return err
			}
			q.AfterVersion = e.Version
		}
		if r.Msg.HasMore {
			if len(r.Msg.Events) == 0 {
				return errors.New("missing events")
			}
			continue
		}
		if o.once || finished {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
	}
}
func taskFinal(state api.TaskState) bool {
	switch state {
	case api.TaskState_TASK_STATE_SUCCEEDED, api.TaskState_TASK_STATE_CANCELLED, api.TaskState_TASK_STATE_REJECTED, api.TaskState_TASK_STATE_REVOKED, api.TaskState_TASK_STATE_FAILED, api.TaskState_TASK_STATE_EXPIRED:
		return true
	}
	return false
}
