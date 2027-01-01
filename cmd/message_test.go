package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
	shared "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

type messageServer struct {
	apiv1connect.UnimplementedMessageServiceHandler
}

func (messageServer) SendMessage(_ context.Context, r *connect.Request[api.SendMessageRequest]) (*connect.Response[api.SendMessageResponse], error) {
	if r.Header().Get("Authorization") != "Bearer ephemeral" || r.Msg.ConversationId != 9007199254740993 || r.Msg.ClientMessageId != 9 || r.Msg.GetReplyToMessageId() != 14 || r.Msg.Body.GetMarkdown().GetRawMarkdown() != "**hello**" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("ephemeral"))
	}
	return connect.NewResponse(&api.SendMessageResponse{MessageId: 9007199254740993}), nil
}

func (messageServer) GetMessage(_ context.Context, r *connect.Request[api.GetMessageRequest]) (*connect.Response[api.GetMessageResponse], error) {
	return nil, connect.NewError(connect.CodePermissionDenied, errors.New(r.Header().Get("Authorization")))
}

func TestRPCErrorExposesOnlyCodes(t *testing.T) {
	e := connect.NewError(connect.CodePermissionDenied, errors.New("private"))
	d, err := connect.NewErrorDetail(&shared.ErrorDetail{ErrorCode: 9103, ErrorName: "private", Metadata: map[string]string{"note": "private"}})
	if err != nil {
		t.Fatal(err)
	}
	e.AddDetail(d)
	if got := rpcError(e).Error(); !strings.Contains(got, "9103") || strings.Contains(got, "private") {
		t.Fatal("wrong or unsafe error diagnostic")
	}
}

func TestHeadless(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle(apiv1connect.NewMessageServiceHandler(messageServer{}))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	t.Setenv("KERYNEX_SERVER", srv.URL)
	t.Setenv("KERYNEX_TOKEN", "ephemeral")
	run := func(input string, success bool, args ...string) string {
		t.Helper()
		c := newMessageCommand()
		c.SilenceErrors = true
		c.SilenceUsage = true
		var out, diag bytes.Buffer
		c.SetIn(strings.NewReader(input))
		c.SetOut(&out)
		c.SetErr(&diag)
		c.SetArgs(args)
		e := c.Execute()
		if (e == nil) != success || diag.Len() != 0 || strings.Contains(out.String()+fmt.Sprint(e), "ephemeral") || (!success && out.Len() != 0) {
			t.Fatal("wrong command status or unsafe output")
		}
		return out.String()
	}
	sent := run(`{"type":"MESSAGE_TYPE_MARKDOWN","markdown":{"raw_markdown":"**hello**"}}`, true, "send", "--json", "--conversation", "9007199254740993", "--client-id", "9", "--reply-to", "14")
	if !json.Valid([]byte(sent)) || !strings.Contains(sent, `"message_id":"9007199254740993"`) {
		t.Fatal("lost ID precision")
	}
	run("", false, "get", "--conversation", "2", "--id", "4")
	run("ephemeral", false, "send", "--conversation", "2", "--json")
	run("", false, "send", "--conversation", "2", "--reply-to", "0")
	run("", false, "history", "--conversation", "2", "--after", "0", "--before", "2")
	run("", false, "watch", "--once")
	run("", false, "history", "--limit", "ephemeral")
	t.Setenv("KERYNEX_SERVER", "http://remote.invalid")
	run("", false, "cursor")
}

func event(sn int32, conv int64) *shared.SnUpdate {
	return &shared.SnUpdate{Sn: sn, Update: &shared.SnUpdate_MessageEnvelope{MessageEnvelope: &shared.MessageEnvelope{ConversationId: conv, MessageId: 5}}}
}

type interrupted struct {
	apiv1connect.SyncServiceClient
	calls int
}

func (s *interrupted) GetDifference(_ context.Context, q *connect.Request[api.GetDifferenceRequest]) (*connect.Response[api.GetDifferenceResponse], error) {
	s.calls++
	switch s.calls {
	case 1:
		return connect.NewResponse(&api.GetDifferenceResponse{Sn: 1, HasMore: true, Updates: []*shared.SnUpdate{event(1, 7)}}), nil
	case 2:
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("ephemeral"))
	case 3:
		if q.Msg.Sn != 1 {
			return nil, errors.New("resume cursor lost")
		}
		return connect.NewResponse(&api.GetDifferenceResponse{Sn: 3, HasMore: true, Updates: []*shared.SnUpdate{event(1, 7), event(2, 7), event(3, 8)}}), nil
	default:
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("ephemeral"))
	}
}

func TestWatchReconnect(t *testing.T) {
	o := messageOptions{conversation: 7}
	var out, diag bytes.Buffer
	err := o.watch(t.Context(), new(interrupted), &out, &diag)
	if err == nil || o.sn != 3 || !strings.Contains(err.Error(), "unauthenticated") || !strings.Contains(diag.String(), "retrying") || strings.Contains(out.String()+diag.String()+err.Error(), "ephemeral") {
		t.Fatal("wrong restart or error handling")
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 || lines[2] != `{"sn":3}` {
		t.Fatal("expected two events and a filtered checkpoint")
	}
	for i, line := range lines {
		var row struct {
			SN      int32
			Message json.RawMessage `json:"message_envelope"`
		}
		if json.Unmarshal([]byte(line), &row) != nil || row.SN != int32(i+1) || (i < 2 && len(row.Message) == 0) {
			t.Fatal("invalid event order")
		}
	}
	for _, bad := range []*api.GetDifferenceResponse{
		{UpdateTooLong: true}, {Sn: 5, Updates: []*shared.SnUpdate{event(5, 7)}}, {Sn: 3, HasMore: true},
	} {
		out.Reset()
		if o.consume(bad, &out) == nil || out.Len() != 0 || o.sn != 3 {
			t.Fatal("invalid cursor accepted")
		}
	}
}
