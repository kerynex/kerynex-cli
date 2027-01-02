package cmd

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
	"github.com/spf13/cobra"
)

// Retry only a read, a UUID-bound mutation or an exact task confirmation.
// Credentials, target and request identity remain fixed across attempts.
func followRPC[Q, R any](ctx context.Context, send func(context.Context, *connect.Request[Q]) (*connect.Response[R], error), q *Q) (*connect.Response[R], error) {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out, err := send(ctx, connect.NewRequest(q))
		code := connect.CodeOf(err)
		if err == nil || attempt >= 2 || (code != connect.CodeUnavailable && code != connect.CodeDeadlineExceeded) {
			return out, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(300 * time.Millisecond << attempt):
		}
	}
}

func followTime(value string) (int64, error) {
	if value == "" || value == "none" {
		return 0, nil
	}
	v, err := time.Parse(time.RFC3339, value)
	if err != nil || v.UnixMilli() <= 0 {
		return 0, errors.New("use an RFC3339 timestamp with a timezone or none")
	}
	return v.UnixMilli(), nil
}

func followCommand(account *string) *cobra.Command {
	var chat, id, before, version, grant int64
	var due, view, request string
	var confirm bool
	c := &cobra.Command{Use: "follow [list|create|reschedule|complete|reopen|delete|delegate]", Short: "Track a private message follow-up (defaults to list)", Args: cobra.MaximumNArgs(1)}
	f := c.Flags()
	f.Int64Var(&chat, "chat", 0, "source conversation")
	f.Int64Var(&id, "id", 0, "source message")
	f.Int64Var(&version, "version", 0, "current follow-up version")
	f.Int64Var(&before, "before", 0, "exclusive cursor returned by list")
	f.StringVar(&view, "view", "", "open, due, inbox or completed")
	f.StringVar(&due, "due", "", "RFC3339 time with zone, or none to clear")
	f.StringVar(&request, "request", "", "stable request UUID for retry")
	f.Int64Var(&grant, "grant", 0, "existing grant for this source")
	f.BoolVar(&confirm, "confirm", false, "confirm delegation or deletion")
	c.RunE = func(cmd *cobra.Command, args []string) error {
		action := "list"
		if len(args) > 0 {
			action = args[0]
		}
		switch action {
		case "list":
			if id != 0 || version != 0 || grant != 0 || request != "" || due != "" || confirm || before < 0 || chat < 0 {
				return errors.New("only --chat, --view and --before apply to list")
			}
		case "create", "complete", "reopen", "reschedule", "delete", "delegate":
			if chat <= 0 || id <= 0 || before != 0 || view != "" || version < 0 || (action == "create") != (version == 0) {
				return errors.New("specify a source and the current version for edits")
			}
			if (action == "delegate" || action == "delete") && !confirm {
				return errors.New("inspect the source and explicitly --confirm")
			}
			if grant < 0 || (action == "delegate") != (grant > 0) {
				return errors.New("use --grant only for delegation")
			}
			if action == "reschedule" && due == "" {
				return errors.New("provide --due or --due none")
			}
			if due != "" && action != "create" && action != "reschedule" && action != "reopen" {
				return errors.New("this action does not accept --due")
			}
		default:
			return errors.New("unknown follow-up action")
		}
		when, e := followTime(due)
		if e != nil {
			return e
		}
		if request == "" {
			request = uuid.NewString()
		} else if uuid.Validate(request) != nil {
			return errors.New("invalid request UUID")
		}
		server, token, e := (&messageOptions{account: *account}).credentials()
		if e != nil {
			return e
		}
		client, auth := automationTransport(token)
		w := apiv1connect.NewWorkspaceServiceClient(client, server, auth)
		if action == "list" {
			r, err := followRPC(cmd.Context(), w.ListFollowUps, &api.ListFollowUpsRequest{ConversationId: chat, View: view, BeforeId: before})
			if err != nil {
				return rpcError(err)
			}
			return writeJSON(cmd.OutOrStdout(), r.Msg)
		}
		r, err := followRPC(cmd.Context(), w.ChangeFollowUp, &api.ChangeFollowUpRequest{Action: action, ConversationId: chat, MessageId: id, Version: version, GrantId: grant, DueAt: when, RequestId: request})
		if err != nil {
			return rpcError(err)
		}
		if r.Msg.Conflict {
			return errors.New("follow-up changed, list it again before retrying")
		}
		return writeJSON(cmd.OutOrStdout(), r.Msg)
	}
	return c
}

func publishFollowCommand(account *string) *cobra.Command {
	q := new(api.PublishFollowUpRequest)
	cmd := &cobra.Command{Use: "publish", Short: "Reply as yourself to the source thread after reviewing task result", Args: cobra.NoArgs}
	f := cmd.Flags()
	f.Int64Var(&q.ConversationId, "chat", 0, "conversation with the intended audience")
	f.Int64Var(&q.MessageId, "id", 0, "reply target")
	f.Int64Var(&q.Version, "version", 0, "follow-up version")
	f.Int64Var(&q.TaskId, "task", 0, "linked task")
	f.Int64Var(&q.TaskVersion, "task-version", 0, "exact version inspected using task result")
	f.BoolVar(&q.Confirm, "confirm", false, "send the reviewed content to all conversation members")
	cmd.RunE = func(c *cobra.Command, args []string) error {
		if !q.Confirm || q.ConversationId < 1 || q.MessageId < 1 || q.Version < 1 || q.TaskId < 1 || q.TaskVersion < 1 {
			return errors.New("inspect task result, supply the source, both versions and --confirm")
		}
		server, token, err := (&messageOptions{account: *account}).credentials()
		if err != nil {
			return err
		}
		transport, auth := automationTransport(token)
		w := apiv1connect.NewWorkspaceServiceClient(transport, server, auth)
		ctx, cancel := context.WithTimeout(c.Context(), 22*time.Second)
		defer cancel()
		for _, delay := range []time.Duration{0, 1, 3, 4, 5, 5} {
			select {
			case <-ctx.Done():
				return errors.New("check workspace follow list for the delivery receipt")
			case <-time.After(delay * time.Second):
			}
			r, err := followRPC(ctx, w.PublishFollowUp, q)
			if err != nil {
				return rpcError(err)
			}
			if r.Msg.MessageId > 0 {
				return writeJSON(c.OutOrStdout(), r.Msg)
			}
		}
		return errors.New("delivery pending, check published_message_id in workspace follow list")
	}
	return cmd
}
