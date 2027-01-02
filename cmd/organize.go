package cmd

import (
	"connectrpc.com/connect"
	"errors"
	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
	"github.com/spf13/cobra"
	"io"
	"strings"
	"unicode/utf8"
)

func registerChatTools(root *cobra.Command, account *string) {
	for name, help := range map[string]string{
		"forward":  "Forward selected text in order. Reuse the batch ID only for an identical retry",
		"mark":     "Set or remove a private message mark",
		"state":    "Read draft and anchor. Use --save with stdin and the current version to replace",
		"settings": "Inspect or change inbox keywords and presence visibility",
		"presence": "Check a mutual contact's shared presence",
		"admin":    "Set group administrator role (owner only)",
		"invite":   "Rotate or revoke the current 24-hour group invite. Keep the output private",
		"join":     "Read an invitation link or token from stdin",
	} {
		var chat, id, to, batch, version, thread, anchor int64
		var user, group int32
		var kind string
		var ids []int64
		var merge, remove, save, share, keywords bool
		c := &cobra.Command{Use: name, Short: help, Args: cobra.NoArgs}
		f := c.Flags()
		switch name {
		case "forward", "mark", "state":
			f.Int64Var(&chat, "chat", 0, "source conversation ID")
		case "admin", "invite":
			f.Int32Var(&group, "group", 0, "group ID")
		}
		if name == "admin" || name == "presence" {
			f.Int32Var(&user, "user", 0, "user ID")
		}
		if name == "mark" || name == "admin" || name == "invite" {
			f.BoolVar(&remove, "remove", false, "remove instead of create")
		}
		switch name {
		case "forward":
			f.Int64SliceVar(&ids, "ids", nil, "selected message IDs, separated by commas")
			f.Int64Var(&to, "to", 0, "destination conversation ID")
			f.Int64Var(&batch, "batch", 0, "positive base ID, reserve the next 20 IDs")
			f.BoolVar(&merge, "merge", false, "combine into one message")
		case "mark":
			f.Int64Var(&id, "id", 0, "message ID")
			f.StringVar(&kind, "kind", "saved", "saved, pin or later")
		case "state":
			f.Int64Var(&thread, "thread", 0, "thread root ID")
			f.Int64Var(&anchor, "anchor", 0, "reading position")
			f.Int64Var(&version, "version", 0, "expected version")
			f.BoolVar(&save, "save", false, "write UTF-8 stdin, empty input clears the draft")
		case "settings":
			f.BoolVar(&share, "share-presence", false, "show presence to mutual contacts")
			f.BoolVar(&keywords, "keywords", false, "read comma-separated keywords from stdin")
		}
		c.RunE = func(cmd *cobra.Command, _ []string) error {
			server, token, err := (&messageOptions{account: *account}).credentials()
			if err != nil {
				return err
			}
			client, auth := automationTransport(token)
			w := apiv1connect.NewWorkspaceServiceClient(client, server, auth)
			g := apiv1connect.NewGroupServiceClient(client, server, auth)
			ctx := cmd.Context()
			var value string
			if save || keywords || name == "join" {
				b, e := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 40001))
				if e != nil || len(b) > 40000 || !utf8.Valid(b) {
					return errors.New("invalid input")
				}
				value = string(b)
			}
			switch name {
			case "forward":
				q := &api.ForwardMessagesRequest{ConversationId: chat, DestinationId: to, MessageIds: ids, BatchId: batch, Merge: merge}
				r, e := w.ForwardMessages(ctx, connect.NewRequest(q))
				if e != nil {
					return rpcError(e)
				}
				return writeJSON(cmd.OutOrStdout(), r.Msg)
			case "mark":
				q := &api.SetMessageMarkRequest{ConversationId: chat, MessageId: id, Kind: kind, Enabled: !remove}
				r, e := w.SetMessageMark(ctx, connect.NewRequest(q))
				if e != nil {
					return rpcError(e)
				}
				return writeJSON(cmd.OutOrStdout(), r.Msg)
			case "state":
				q := &api.ChatStateRequest{ConversationId: chat, ThreadRootId: thread, Version: version, AnchorId: anchor}
				if save {
					q.Draft = &value
				}
				r, e := w.ChatState(ctx, connect.NewRequest(q))
				if e != nil {
					return rpcError(e)
				}
				if r.Msg.Conflict {
					return errors.New("draft changed on another device, read state before retrying")
				}
				return writeJSON(cmd.OutOrStdout(), r.Msg)
			case "settings":
				q := &api.InboxSettingsRequest{}
				if keywords {
					q.Keywords = &value
				}
				if f.Changed("share-presence") {
					q.SharePresence = &share
				}
				r, e := w.InboxSettings(ctx, connect.NewRequest(q))
				if e != nil {
					return rpcError(e)
				}
				return writeJSON(cmd.OutOrStdout(), r.Msg)
			case "presence":
				q := &api.GetPresenceRequest{UserId: user}
				r, e := w.GetPresence(ctx, connect.NewRequest(q))
				if e != nil {
					return rpcError(e)
				}
				return writeJSON(cmd.OutOrStdout(), r.Msg)
			case "admin":
				q := &api.SetGroupAdminRequest{GroupId: group, UserId: user, Admin: !remove}
				r, e := g.SetGroupAdmin(ctx, connect.NewRequest(q))
				if e != nil {
					return rpcError(e)
				}
				return writeJSON(cmd.OutOrStdout(), r.Msg)
			case "invite":
				q := &api.GroupInviteRequest{GroupId: group, Revoke: remove}
				r, e := g.GroupInvite(ctx, connect.NewRequest(q))
				if e != nil {
					return rpcError(e)
				}
				if remove {
					return nil
				}
				_, e = io.WriteString(cmd.OutOrStdout(), "kerynex://join/"+r.Msg.Token+"\n")
				return e
			case "join":
				q := &api.JoinByInviteRequest{Token: strings.TrimPrefix(strings.TrimSpace(value), "kerynex://join/")}
				r, e := g.JoinByInvite(ctx, connect.NewRequest(q))
				if e != nil {
					return rpcError(e)
				}
				return writeJSON(cmd.OutOrStdout(), r.Msg)
			}
			return errors.New("unknown workspace action")
		}
		root.AddCommand(c)
	}
}
