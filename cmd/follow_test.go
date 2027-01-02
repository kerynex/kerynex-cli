package cmd

import (
	"connectrpc.com/connect"
	"context"
	"errors"
	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"testing"
)

func TestFollowTime(t *testing.T) {
	a, e := followTime("2030-02-03T08:00:00+08:00")
	b, f := followTime("2030-02-03T00:00:00Z")
	if e != nil || f != nil || a != b || a == 0 {
		t.Fatal("timezone conversion failed")
	}
	for _, bad := range []string{"2030-02-03T08:00:00", "2030-02-30T08:00:00Z", "0"} {
		if _, err := followTime(bad); err == nil {
			t.Fatal("accepted invalid time")
		}
	}
}

func TestFollowGuards(t *testing.T) {
	for _, args := range [][]string{{"reschedule"}, {"delete"}, {"delegate", "--grant", "8"}, {"complete", "--due", "none"}} {
		c := newWorkspaceCommand()
		c.SilenceUsage = true
		c.SetArgs(append(append([]string{"follow"}, args...), "--chat", "1", "--id", "2", "--version", "3"))
		if e := c.Execute(); e == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestFollowReplay(t *testing.T) {
	q := &api.ChangeFollowUpRequest{Action: "complete", Version: 8, RequestId: "test-id"}
	calls := 0
	send := func(_ context.Context, r *connect.Request[api.ChangeFollowUpRequest]) (*connect.Response[api.ChangeFollowUpResponse], error) {
		calls++
		if r.Msg.RequestId != "test-id" || r.Msg.Version != 8 {
			t.Fatal("retry changed operation")
		}
		if calls == 1 {
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("disconnect"))
		}
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("denied"))
	}
	_, err := followRPC(t.Context(), send, q)
	if calls != 2 || connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatal("unexpected retry policy")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = followRPC(ctx, send, q)
	if !errors.Is(err, context.Canceled) || calls != 2 {
		t.Fatal("retried after cancellation")
	}
}
