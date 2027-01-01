package ui

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	tuinet "github.com/kerynex/kerynex-cli/internal/net"
	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
	shared "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

func TestSafetyConfirmations(t *testing.T) {
	for _, step := range []safetyStep{{challenge: "challenge"}, {share: &api.GrantAgentAccessRequest{}}} {
		out, deleted, err := safetyRequest(t.Context(), nil, 1, step, "cases")
		if err != nil || deleted || !strings.Contains(out.note, "Cancelled") {
			t.Fatal("confirmation bypass")
		}
	}
	if strings.ContainsAny(safeText("a\x1b[31m\nb"), "\x1b\n") {
		t.Fatal("unsafe output")
	}
}
func TestSafetyModal(t *testing.T) {
	ctx := t.Context()
	m := AppModel{page: pageMain, ctx: ctx, width: 90, height: 24}
	model, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	p := model.(AppModel).safety
	if p == nil {
		t.Fatal("no privacy panel")
	}
	model, _ = model.Update(safetyResult{session: ctx, panel: p, next: safetyStep{challenge: "test", note: "confirm"}})
	p.input.SetValue("123456")
	if p.input.EchoMode != textinput.EchoPassword || strings.Contains(model.View(), "123456") {
		t.Fatal("code displayed")
	}
	model, _ = model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if model.(AppModel).safety.challenge != "" {
		t.Fatal("challenge not cleared")
	}
}

type grantRPC struct {
	apiv1connect.SafetyServiceClient
	submitted *api.GrantAgentAccessRequest
}
type recipientRPC struct {
	apiv1connect.AgentServiceClient
}

func (recipientRPC) GetAgentInfo(context.Context, *connect.Request[api.GetAgentInfoRequest]) (*connect.Response[api.GetAgentInfoResponse], error) {
	return connect.NewResponse(&api.GetAgentInfoResponse{Agent: &shared.AgentInfo{User: &shared.UserInfo{UserId: 27, Nickname: "recipient"}}}), nil
}
func (g *grantRPC) GrantAgentAccess(_ context.Context, r *connect.Request[api.GrantAgentAccessRequest]) (*connect.Response[api.GrantAgentAccessResponse], error) {
	g.submitted = r.Msg
	return connect.NewResponse(&api.GrantAgentAccessResponse{Grant: &api.AgentGrant{GrantId: 42}}), nil
}
func TestSafetyShare(t *testing.T) {
	const chat = 9007199254740993
	for _, file := range []bool{true, false} {
		service := new(grantRPC)
		rpc := &tuinet.RPCClient{Agent: recipientRPC{}, Safety: service}
		line := "share 9223372036854775807 27"
		if file {
			line += " file"
		}
		step, _, err := safetyRequest(t.Context(), rpc, chat, safetyStep{}, line)
		if err != nil || service.submitted != nil || !strings.Contains(step.note, "recipient") {
			t.Fatal("missing recipient check")
		}
		_, _, err = safetyRequest(t.Context(), rpc, chat, step, "SHARE")
		got := service.submitted
		if err != nil || got == nil || got.AgentId != 27 || got.ConversationId != chat || got.MessageId != 1<<63-1 || got.TtlSeconds != 3600 || got.IncludeAttachment != file {
			t.Fatal("unexpected permission scope")
		}
	}
}

func TestPrivacyNoticeWithoutRPC(t *testing.T) {
	out, deleted, err := safetyRequest(t.Context(), nil, 0, safetyStep{}, "privacy")
	if err != nil || deleted || !strings.Contains(out.note, "mainland China") || !strings.Contains(out.note, "/help") {
		t.Fatal("missing default service or private support disclosure")
	}
}
