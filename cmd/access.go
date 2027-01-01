package cmd

import (
	"context"
	"errors"
	"io"

	"connectrpc.com/connect"
	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
	shared "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

func (o *messageOptions) access(ctx context.Context, op string, messages apiv1connect.MessageServiceClient, safety apiv1connect.SafetyServiceClient, out io.Writer) error {
	if op == "grant" {
		current, err := messages.GetMessage(ctx, connect.NewRequest(&api.GetMessageRequest{ConversationId: o.conversation, MessageId: o.id}))
		if err != nil {
			return rpcError(err)
		}
		m := current.Msg.GetMessage()
		if m.GetConversationId() != o.conversation || m.GetMessageId() != o.id {
			return errors.New("message does not match the requested source")
		}
		body := m.GetBody()
		file := body.GetFile() != nil || body.GetImage() != nil || body.GetAudio() != nil || body.GetVideo() != nil
		if body.GetContent() == nil || body.GetRecalled() != nil || body.GetType() == shared.MessageType_MESSAGE_TYPE_RECALLED || file != o.include {
			return errors.New("check message and attachment consent before granting access")
		}
		res, err := safety.GrantAgentAccess(ctx, connect.NewRequest(&api.GrantAgentAccessRequest{ConversationId: o.conversation, MessageId: o.id, AgentId: o.agent, IncludeAttachment: file, TtlSeconds: 3600}))
		if err != nil {
			return rpcError(err)
		}
		g := res.Msg.GetGrant()
		if g.GetGrantId() <= 0 || g.GetConversationId() != o.conversation || g.GetMessageId() != o.id ||
			g.GetAgentId() != o.agent || g.GetOwnerId() != m.GetSenderId() || g.GetIncludeAttachment() != file {
			return errors.New("unverified grant result; check active grants before retrying")
		}
		return writeJSON(out, res.Msg)
	}
	// An owner may have multiple pages of grants for other conversations.
	result := new(api.ListAgentGrantsResponse)
	var before int64
	for {
		page, err := safety.ListAgentGrants(ctx, connect.NewRequest(&api.ListAgentGrantsRequest{BeforeId: before}))
		if err != nil {
			return rpcError(err)
		}
		for _, g := range page.Msg.Grants {
			if g.GetGrantId() <= 0 || before > 0 && g.GrantId >= before {
				return errors.New("inconsistent grant page")
			}
			before = g.GrantId
			if g.ConversationId != o.conversation || g.MessageId != o.id {
				continue
			}
			if op == "revoke" && g.GrantId == o.grantID {
				r, err := safety.RevokeAgentAccess(ctx, connect.NewRequest(&api.RevokeAgentAccessRequest{GrantId: g.GrantId}))
				if err != nil {
					return rpcError(err)
				}
				return writeJSON(out, r.Msg)
			}
			result.Grants = append(result.Grants, g)
		}
		if len(page.Msg.Grants) < 50 {
			break
		}
	}
	if op == "revoke" {
		return errors.New("grant inactive or does not match the source")
	}
	return writeJSON(out, result)
}
