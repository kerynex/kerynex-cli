package cmd

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"connectrpc.com/connect"
	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
	shared "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

type sourceClient struct {
	apiv1connect.MessageServiceClient
	message *shared.MessageEnvelope
}

func (c sourceClient) GetMessage(context.Context, *connect.Request[api.GetMessageRequest]) (*connect.Response[api.GetMessageResponse], error) {
	return connect.NewResponse(&api.GetMessageResponse{Message: c.message}), nil
}

type accessClient struct {
	apiv1connect.SafetyServiceClient
	shared      *api.GrantAgentAccessRequest
	revoked     int64
	repeat      bool
	wrongSource bool
}

func (c *accessClient) GrantAgentAccess(_ context.Context, r *connect.Request[api.GrantAgentAccessRequest]) (*connect.Response[api.GrantAgentAccessResponse], error) {
	c.shared = r.Msg
	g := &api.AgentGrant{GrantId: 12, OwnerId: 42, ConversationId: r.Msg.ConversationId, MessageId: r.Msg.MessageId, AgentId: r.Msg.AgentId, IncludeAttachment: r.Msg.IncludeAttachment}
	if c.wrongSource {
		g.MessageId++
	}
	return connect.NewResponse(&api.GrantAgentAccessResponse{Grant: g}), nil
}

func (c *accessClient) ListAgentGrants(_ context.Context, r *connect.Request[api.ListAgentGrantsRequest]) (*connect.Response[api.ListAgentGrantsResponse], error) {
	page := &api.ListAgentGrantsResponse{}
	if r.Msg.BeforeId == 0 || c.repeat {
		for i := int64(51); i > 1; i-- {
			page.Grants = append(page.Grants, &api.AgentGrant{ConversationId: 8, MessageId: 4, GrantId: i})
		}
	} else if r.Msg.BeforeId == 2 {
		page.Grants = []*api.AgentGrant{{ConversationId: 7, MessageId: 4, GrantId: 1}}
	}
	return connect.NewResponse(page), nil
}

func (c *accessClient) RevokeAgentAccess(_ context.Context, r *connect.Request[api.RevokeAgentAccessRequest]) (*connect.Response[api.RevokeAgentAccessResponse], error) {
	c.revoked = r.Msg.GrantId
	return connect.NewResponse(&api.RevokeAgentAccessResponse{}), nil
}

func TestGrantRequiresExactSourceAndConsent(t *testing.T) {
	o := messageOptions{conversation: 7, id: 4, agent: 12, confirm: true}
	m := &shared.MessageEnvelope{SenderId: 42, ConversationId: 7, MessageId: 4, Body: &shared.MessageBody{Type: shared.MessageType_MESSAGE_TYPE_FILE, Content: &shared.MessageBody_File{File: &shared.FileContent{FileId: "selected"}}}}
	c := new(accessClient)
	run := func(ok bool) {
		t.Helper()
		err := o.access(t.Context(), "grant", sourceClient{message: m}, c, io.Discard)
		if (err == nil) != ok || (c.shared != nil) != ok {
			t.Fatal("incorrect grant decision")
		}
	}
	run(false)
	o.include = true
	m.ConversationId = 8
	run(false)
	m.ConversationId = 7
	m.Body.Type = shared.MessageType_MESSAGE_TYPE_RECALLED
	run(false)
	m.Body.Type = shared.MessageType_MESSAGE_TYPE_FILE
	run(true)
	if !c.shared.IncludeAttachment || c.shared.AgentId != 12 || c.shared.TtlSeconds != 3600 || c.shared.MessageId != 4 || c.shared.ConversationId != 7 {
		t.Fatal("wrong scope")
	}
	c.wrongSource = true
	var out bytes.Buffer
	if o.access(t.Context(), "grant", sourceClient{message: m}, c, &out) == nil || out.Len() != 0 {
		t.Fatal("unverified consent returned to the caller")
	}
}

func TestRevokeMatchesConversationAndMessageAcrossPages(t *testing.T) {
	o := messageOptions{conversation: 7, id: 4, grantID: 51}
	c := new(accessClient)
	var out bytes.Buffer
	if err := o.access(t.Context(), "grants", nil, c, &out); err != nil || strings.Count(out.String(), "grant_id") != 1 {
		t.Fatal("wrong grant page")
	}
	for _, pair := range [][2]int64{{4, 51}, {3, 1}, {4, 100}} {
		o.id, o.grantID = pair[0], pair[1]
		if o.access(t.Context(), "revoke", nil, c, io.Discard) == nil || c.revoked != 0 {
			t.Fatal("unrelated or inactive grant revoked")
		}
	}
	o.id, o.grantID = 4, 1
	if err := o.access(t.Context(), "revoke", nil, c, io.Discard); err != nil || c.revoked != 1 {
		t.Fatal("matching grant not revoked")
	}
	c.repeat = true
	if o.access(t.Context(), "grants", nil, c, io.Discard) == nil {
		t.Fatal("accepted repeated page")
	}
}
