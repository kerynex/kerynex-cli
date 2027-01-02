package cmd

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/kerynex/kerynex-cli/internal/config"
	"github.com/kerynex/kerynex-cli/internal/service"
	kxerr "github.com/kerynex/kerynex-proto/errors"
	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
	shared "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func init() { rootCmd.AddCommand(newMessageCommand()) }

type messageOptions struct {
	mention                                                  int32
	account                                                  string
	conversation, id, reply, clientID, thread, before, after int64
	limit, sn                                                int32
	bodyJSON, once, include, confirm                         bool
	grantID                                                  int64
	agent                                                    int32
}

func newMessageCommand() *cobra.Command {
	root := &cobra.Command{Use: "message", Short: "Send, read or follow messages without the terminal UI"}
	root.SetFlagErrorFunc(func(*cobra.Command, error) error { return errors.New("invalid message flag; see --help") })
	for _, spec := range []struct{ name, help string }{
		{"send", "Read text or a MessageBody from stdin and send it"},
		{"get", "Read a single visible message"},
		{"source", "Read the visible direct source of a reply"},
		{"grants", "List active grants for one of your messages"},
		{"grant", "Share one of your messages for one hour (requires --confirm)"},
		{"revoke", "Stop a matching grant; existing downloads and links may remain usable"},
		{"history", "Read one page of conversation or thread history"},
		{"cursor", "Print the current user sync cursor"},
		{"watch", "Follow message events from an exclusive user cursor (JSONL)"},
	} {
		o := new(messageOptions)
		c := &cobra.Command{Use: spec.name, Short: spec.help, Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return errors.New("unexpected argument; pass message content on stdin")
			}
			return nil
		}, RunE: o.run}
		f := c.Flags()
		f.StringVar(&o.account, "account", "", "saved account to read without switching the active account")
		if spec.name != "cursor" {
			f.Int64Var(&o.conversation, "conversation", 0, "conversation ID (optional filter for watch)")
		}
		switch spec.name {
		case "send":
			f.Int64Var(&o.reply, "reply-to", 0, "direct parent ID in this conversation")
			f.Int64Var(&o.clientID, "client-id", 0, "positive idempotency ID to reuse on retry")
			f.Int32Var(&o.mention, "mention", 0, "prepend a member or agent mention by ID")
			f.BoolVar(&o.bodyJSON, "json", false, "read a protobuf JSON MessageBody instead of text")
		case "get", "source", "grants", "grant", "revoke":
			f.Int64Var(&o.id, "id", 0, "message ID")
			if spec.name == "grant" {
				f.Int32Var(&o.agent, "agent", 0, "recipient agent user ID")
				f.BoolVar(&o.include, "include-attachment", false, "allow access to the attachment and thumbnail")
				f.BoolVar(&o.confirm, "confirm", false, "authorize this agent and its operator for one hour; external copies may persist")
			}
			if spec.name == "revoke" {
				f.Int64Var(&o.grantID, "grant", 0, "grant ID for this message")
			}
		case "history":
			f.Int64Var(&o.thread, "thread", 0, "thread root ID")
			f.Int64Var(&o.before, "before", 0, "exclusive backward message cursor")
			f.Int64Var(&o.after, "after", 0, "exclusive forward message cursor (0 for oldest)")
			f.Int32Var(&o.limit, "limit", 50, "page size from 1 to 200")
			c.MarkFlagsMutuallyExclusive("before", "after")
		case "watch":
			f.Int32Var(&o.sn, "sn", 0, "exclusive cursor from message cursor or the last JSONL record")
			f.BoolVar(&o.once, "once", false, "drain pending pages and exit")
		}
		root.AddCommand(c)
	}
	return root
}

// Never mix a token from one server with the address of another.
func (o *messageOptions) credentials() (string, string, error) {
	server, external := os.LookupEnv("KERYNEX_SERVER")
	token, provided := os.LookupEnv("KERYNEX_TOKEN")
	if external || provided {
		if !provided || !external || strings.TrimSpace(token) == "" || o.account != "" || envName != "" || cfgFile != "" {
			return "", "", errors.New("set both KERYNEX_SERVER and KERYNEX_TOKEN without account or configuration overrides")
		}
	} else {
		cfg, err := loadConfig()
		if err != nil {
			return "", "", errors.New("cannot load server configuration")
		}
		if o.account != "" {
			cfg.OverrideActiveAccount(o.account)
		}
		server = cfg.ServerAddr()
		token, err = service.SavedAccessToken(cfg)
		if err != nil {
			return "", "", errors.New("no matching session; sign in using the terminal UI first")
		}
	}
	if config.ValidateServer(server) != nil {
		return "", "", errors.New("invalid server address")
	}
	endpoint, _ := url.Parse(server)
	if endpoint.Scheme == "http" && endpoint.Hostname() != "localhost" && endpoint.Hostname() != "127.0.0.1" && endpoint.Hostname() != "::1" {
		return "", "", errors.New("use HTTPS for a remote message server")
	}
	return strings.TrimRight(server, "/"), token, nil
}

func (o *messageOptions) run(cmd *cobra.Command, _ []string) error {
	changed := cmd.Flags().Changed
	if (cmd.Name() != "cursor" && (cmd.Name() != "watch" || changed("conversation")) && o.conversation <= 0) ||
		(cmd.Flags().Lookup("id") != nil && o.id <= 0) || (cmd.Name() == "revoke" && o.grantID <= 0) ||
		(cmd.Name() == "grant" && (o.agent <= 0 || !o.confirm)) || (cmd.Name() == "history" && (o.limit < 1 || o.limit > 200)) ||
		(changed("reply-to") && o.reply <= 0) || (changed("client-id") && o.clientID <= 0) ||
		(changed("thread") && o.thread <= 0) || (changed("before") && o.before <= 0) || o.after < 0 ||
		(cmd.Name() == "watch" && (!changed("sn") || o.sn < 0)) {
		return errors.New("invalid or missing ID, confirmation, cursor or limit; see --help")
	}
	server, token, err := o.credentials()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer stop()
	httpClient, auth := automationTransport(token)
	out := cmd.OutOrStdout()
	if cmd.Name() == "watch" || cmd.Name() == "cursor" {
		syncClient := apiv1connect.NewSyncServiceClient(httpClient, server, auth)
		if cmd.Name() == "watch" {
			return o.watch(ctx, syncClient, out, cmd.ErrOrStderr())
		}
		result, e := syncClient.GetCurrentState(ctx, connect.NewRequest(&api.GetCurrentStateRequest{}))
		if e != nil {
			return rpcError(e)
		}
		if result.Msg.State == nil {
			return errors.New("missing sync state")
		}
		return json.NewEncoder(out).Encode(map[string]int32{"sn": result.Msg.State.LatestSn})
	}
	messages := apiv1connect.NewMessageServiceClient(httpClient, server, auth)
	switch cmd.Name() {
	case "send":
		req, e := o.sendRequest(cmd.InOrStdin())
		if e != nil {
			return e
		}
		result, e := messages.SendMessage(ctx, connect.NewRequest(req))
		if e != nil {
			return rpcError(e)
		}
		return writeJSON(out, result.Msg)
	case "grants", "grant", "revoke":
		return o.access(ctx, cmd.Name(), messages, apiv1connect.NewSafetyServiceClient(httpClient, server, auth), out)
	case "get", "source":
		result, e := messages.GetMessage(ctx, connect.NewRequest(&api.GetMessageRequest{ConversationId: o.conversation, MessageId: o.id}))
		if e != nil {
			return rpcError(e)
		}
		if cmd.Name() == "source" {
			reply := result.Msg.Message
			source := reply.GetReplyTo().GetMessageId()
			if reply.GetConversationId() != o.conversation || reply.GetMessageId() != o.id || source <= 0 || source >= o.id || reply.GetThreadRootId() <= 0 {
				return errors.New("no visible source")
			}
			result, e = messages.GetMessage(ctx, connect.NewRequest(&api.GetMessageRequest{ConversationId: o.conversation, MessageId: source}))
			if e != nil {
				return rpcError(e)
			}
			parent := result.Msg.Message
			root := parent.GetThreadRootId()
			if root == 0 {
				root = source
			}
			if parent.GetConversationId() != o.conversation || parent.GetMessageId() != source || parent.GetBody().GetContent() == nil || parent.GetBody().GetRecalled() != nil || parent.GetBody().GetType() == shared.MessageType_MESSAGE_TYPE_RECALLED || root != reply.GetThreadRootId() {
				return errors.New("source unavailable")
			}
		}
		return writeJSON(out, result.Msg)
	case "history":
		if o.thread > 0 {
			q := &api.GetThreadHistoryRequest{ConversationId: o.conversation, ThreadRootId: o.thread, Limit: o.limit}
			if changed("before") {
				q.Cursor = &api.GetThreadHistoryRequest_BeforeMessageId{BeforeMessageId: o.before}
			}
			if changed("after") {
				q.Cursor = &api.GetThreadHistoryRequest_AfterMessageId{AfterMessageId: o.after}
			}
			result, e := messages.GetThreadHistory(ctx, connect.NewRequest(q))
			if e != nil {
				return rpcError(e)
			}
			result.Msg.RelatedUsers = nil
			return writeJSON(out, result.Msg)
		}
		q := &api.GetMessageHistoryRequest{ConversationId: o.conversation, Limit: o.limit}
		if changed("before") {
			q.BeforeMessageId = &o.before
		}
		if changed("after") {
			q.AfterMessageId = &o.after
		}
		result, e := messages.GetMessageHistory(ctx, connect.NewRequest(q))
		if e != nil {
			return rpcError(e)
		}
		result.Msg.RelatedUsers = nil
		return writeJSON(out, result.Msg)
	}
	return errors.New("unknown operation")
}

func (o *messageOptions) sendRequest(in io.Reader) (*api.SendMessageRequest, error) {
	const maxInput = 1 << 20
	data, err := io.ReadAll(io.LimitReader(in, maxInput+1))
	if err != nil || len(data) == 0 || len(data) > maxInput || !utf8.Valid(data) {
		return nil, errors.New("expected UTF-8 input up to 1 MiB")
	}
	body := new(shared.MessageBody)
	if o.bodyJSON {
		if protojson.Unmarshal(data, body) != nil || body.Content == nil {
			return nil, errors.New("invalid MessageBody JSON")
		}
	} else {
		body.Type = shared.MessageType_MESSAGE_TYPE_TEXT
		body.Content = &shared.MessageBody_Text{Text: &shared.TextContent{Text: string(data)}}
	}
	if o.mention < 0 || o.mention > 0 && o.bodyJSON {
		return nil, errors.New("mention requires plain text and a positive ID")
	}
	if o.mention > 0 {
		label := fmt.Sprintf("@%d", o.mention)
		value := body.GetText()
		value.Text = label + " " + value.Text
		value.Entities = []*shared.MessageEntity{{Type: shared.MessageEntityType_MESSAGE_ENTITY_TYPE_MENTION, Length: int32(len(label)), Data: &shared.MessageEntity_Mention{Mention: &shared.MentionEntity{UserId: o.mention}}}}
	}
	if o.clientID == 0 {
		id, err := rand.Int(rand.Reader, big.NewInt(1<<63-1))
		if err != nil {
			return nil, errors.New("cannot generate client ID")
		}
		o.clientID = id.Int64() + 1
	}
	q := &api.SendMessageRequest{ClientMessageId: o.clientID, ConversationId: o.conversation, Body: body}
	if o.reply > 0 {
		q.ReplyToMessageId = &o.reply
	}
	return q, nil
}

// Server text, headers and request bodies are never diagnostics.
func rpcError(err error) error {
	if detail := kxerr.Parse(err); detail != nil && detail.Code > 0 {
		return fmt.Errorf("message RPC failed (%s, code %d)", connect.CodeOf(err), detail.Code)
	}
	return fmt.Errorf("message RPC failed (%s)", connect.CodeOf(err))
}

func writeJSON(w io.Writer, msg proto.Message) error {
	data, err := (protojson.MarshalOptions{UseProtoNames: true, EmitDefaultValues: true}).Marshal(msg)
	if err != nil {
		return errors.New("cannot encode response")
	}
	return json.NewEncoder(w).Encode(json.RawMessage(data))
}

func automationTransport(token string) (*http.Client, connect.ClientOption) {
	httpClient := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	auth := connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, r connect.AnyRequest) (connect.AnyResponse, error) {
			r.Header().Set("Authorization", "Bearer "+token)
			return next(ctx, r)
		}
	}))
	return httpClient, auth
}
