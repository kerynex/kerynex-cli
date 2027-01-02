package cmd

import (
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
	"github.com/spf13/cobra"
)

func init() { rootCmd.AddCommand(newWorkspaceCommand()) }

func newWorkspaceCommand() *cobra.Command {
	root := &cobra.Command{Use: "workspace", Short: "Search messages, compare drafts and manage scoped memory"}
	root.SetFlagErrorFunc(func(*cobra.Command, error) error { return errors.New("invalid workspace flag, see --help") })
	var account string
	var chat, task, thread, version int64
	var agent, sender int32
	var query, view string
	var from, until, before int64
	registerChatTools(root, &account)
	root.AddCommand(followCommand(&account), publishFollowCommand(&account))
	var files, unread bool
	root.PersistentFlags().StringVar(&account, "account", "", "saved account")
	run := func(c *cobra.Command, _ []string) error {
		if c.Name() == "find" && (thread < 0 || chat < 0 || sender < 0 || thread > 0 && chat == 0) {
			return errors.New("use positive IDs and include --chat with --thread")
		}
		if c.Name() == "find" && (from < 0 || until < 0 || until != 0 && until <= from || before < 0 || before != 0 && chat == 0) {
			return errors.New("use a valid time window and include --chat with --before")
		}
		if c.Name() == "revisions" && task <= 0 {
			return errors.New("provide a positive task --id")
		}
		server, token, err := (&messageOptions{account: account}).credentials()
		if err != nil {
			return err
		}
		client, auth := automationTransport(token)
		w := apiv1connect.NewWorkspaceServiceClient(client, server, auth)
		ctx := c.Context()
		out := c.OutOrStdout()
		switch c.Name() {
		case "find":
			res, e := w.FindSources(ctx, connect.NewRequest(&api.FindSourcesRequest{ConversationId: chat, Query: query, View: view, FromAt: from, UntilAt: until, BeforeId: before, SenderId: sender, ThreadRootId: thread, FilesOnly: files, UnreadOnly: unread}))
			if e != nil {
				return rpcError(e)
			}
			return writeJSON(out, res.Msg)
		case "revisions":
			res, e := w.ListRevisions(ctx, connect.NewRequest(&api.ListRevisionsRequest{TaskId: task}))
			if e != nil {
				return rpcError(e)
			}
			return writeJSON(out, res.Msg)
		case "memories":
			res, e := w.ListMemories(ctx, connect.NewRequest(&api.ListMemoriesRequest{}))
			if e != nil {
				return rpcError(e)
			}
			return writeJSON(out, res.Msg)
		default:
			if chat <= 0 || agent <= 0 || version < 0 {
				return errors.New("specify a conversation, agent and valid version")
			}
			text := ""
			if c.Name() == "remember" {
				data, e := io.ReadAll(io.LimitReader(c.InOrStdin(), 2051))
				if e != nil || !utf8.Valid(data) || len(data) > 2050 || strings.TrimSpace(string(data)) == "" {
					return errors.New("provide one non-empty preference on stdin")
				}
				text = strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
			} else if version == 0 {
				return errors.New("forget requires the latest memory version")
			}
			res, e := w.SetMemory(ctx, connect.NewRequest(&api.SetMemoryRequest{ConversationId: chat, AgentId: agent, Version: version, Text: text}))
			if e != nil {
				return rpcError(e)
			}
			if !res.Msg.Applied {
				return errors.New("memory changed, reload with workspace memories")
			}
			return writeJSON(out, res.Msg)
		}
	}
	for name, desc := range map[string]string{
		"find":      "Search recent messages or extract unread citations",
		"revisions": "Show owner-only draft history and differences",
		"memories":  "List private preferences",
		"remember":  "Share stdin with one agent for authorized tasks in this conversation",
		"forget":    "Clear a saved preference",
	} {
		c := &cobra.Command{Use: name, Short: desc, Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return errors.New("unexpected argument, provide preference text on stdin")
			}
			return nil
		}, RunE: run}
		f := c.Flags()
		if name == "find" || name == "remember" || name == "forget" {
			f.Int64Var(&chat, "chat", 0, "conversation ID")
		}
		switch name {
		case "find":
			f.StringVar(&view, "view", "", "saved, pin, later, media, image, video, audio, file, mentions, inbox or threads")
			f.Int64Var(&from, "from", 0, "inclusive Unix milliseconds")
			f.Int64Var(&until, "until", 0, "exclusive Unix milliseconds")
			f.Int64Var(&before, "before", 0, "next_before_id for this chat")
			f.Int32Var(&sender, "sender", 0, "sender ID")
			f.Int64Var(&thread, "thread", 0, "root ID within --chat")
			f.StringVar(&query, "query", "", "text or filename")
			f.BoolVar(&files, "files", false, "files only")
			f.BoolVar(&unread, "unread", false, "unread digest")
		case "revisions":
			f.Int64Var(&task, "id", 0, "task ID")
		case "remember", "forget":
			f.Int32Var(&agent, "agent", 0, "agent ID")
			f.Int64Var(&version, "version", 0, "current memory version, zero only for creation")
		}
		root.AddCommand(c)
	}
	return root
}
