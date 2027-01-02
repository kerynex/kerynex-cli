package cmd

import (
	"errors"
	"os"
	"os/signal"
	"time"

	"connectrpc.com/connect"
	net "github.com/kerynex/kerynex-cli/internal/net"
	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/kerynex/kerynex-proto/gen/go/api/v1/apiv1connect"
	shared "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
	"github.com/spf13/cobra"
)

func init() { rootCmd.AddCommand(newActivityCommand()) }

func newActivityCommand() *cobra.Command {
	var account, device string
	var chat, root, through, list int64
	var ids []int64
	var after int32
	var typing, read, active bool
	cmd := &cobra.Command{Use: "activity", Short: "Inspect receipts, share activity or subscribe to online hints"}
	cmd.PersistentFlags().StringVar(&account, "account", "", "saved account")
	run := func(c *cobra.Command, _ []string) error {
		server, token, err := (&messageOptions{account: account}).credentials()
		if err != nil {
			return err
		}
		client, auth := automationTransport(token)
		svc := apiv1connect.NewActivityServiceClient(client, server, auth)
		ctx, out := c.Context(), c.OutOrStdout()
		if c.Name() != "settings" && chat <= 0 {
			return errors.New("provide --chat")
		}
		switch c.Name() {
		case "settings":
			q := &api.ActivitySettingsRequest{}
			if c.Flags().Changed("typing") {
				q.ShareTyping = &typing
			}
			if c.Flags().Changed("read") {
				q.ShareRead = &read
			}
			v, e := svc.ActivitySettings(ctx, connect.NewRequest(q))
			if e != nil {
				return rpcError(e)
			}
			return writeJSON(out, v.Msg)
		case "receipts":
			v, e := svc.GetReceipts(ctx, connect.NewRequest(&api.GetReceiptsRequest{ConversationId: chat, MessageIds: ids, ListForId: list, AfterUserId: after}))
			if e != nil {
				return rpcError(e)
			}
			return writeJSON(out, v.Msg)
		case "confirm":
			if through == 0 && len(ids) == 0 {
				return errors.New("provide --through or --ids")
			}
			v, e := svc.ConfirmActivity(ctx, connect.NewRequest(&api.ConfirmActivityRequest{ConversationId: chat, ReadThrough: through, DeliveredIds: ids}))
			if e != nil {
				return rpcError(e)
			}
			return writeJSON(out, v.Msg)
		case "typing":
			v, e := svc.SetTyping(ctx, connect.NewRequest(&api.SetTypingRequest{ConversationId: chat, ThreadRootId: root, Sequence: time.Now().UnixMicro(), Active: active}))
			if e != nil {
				return rpcError(e)
			}
			return writeJSON(out, v.Msg)
		default:
			if device == "" {
				return errors.New("provide --device for a dedicated authenticated session")
			}
			tokens := net.NewTokenStore()
			tokens.SetTokens(token, "")
			rpc := net.NewRPCClient(server, tokens, net.RPCCallbacks{})
			ctx, cancel := signal.NotifyContext(ctx, os.Interrupt)
			defer cancel()
			ws := net.NewWSClient("", tokens, &api.DeviceInput{DeviceId: device, DeviceType: shared.DeviceType_DEVICE_TYPE_CLI}, net.WSCallbacks{OnUpdate: func(u *api.Update) {
				n := u.GetNonSnUpdate()
				if n.GetTyping().GetConversationId() == chat || n.GetReceiptsChanged().GetConversationId() == chat {
					if writeJSON(out, n) != nil {
						cancel()
					}
				}
			}})
			ws.SetDiscovery(rpc)
			defer ws.Close()
			ws.Connect(ctx)
			if ctx.Err() == nil {
				return errors.New("activity subscription ended")
			}
			return nil
		}
	}
	for name, help := range map[string]string{"receipts": "Get private delivery, counts and readers", "confirm": "Confirm receipt of exact IDs or foreground entry", "typing": "Start, refresh or stop a typing lease", "settings": "Read or set sharing preferences", "watch": "Subscribe to ephemeral hints in a dedicated session"} {
		c := &cobra.Command{Use: name, Short: help, Args: cobra.NoArgs, RunE: run}
		f := c.Flags()
		if name != "settings" {
			f.Int64Var(&chat, "chat", 0, "conversation ID")
		}
		if name == "confirm" || name == "receipts" {
			f.Int64SliceVar(&ids, "ids", nil, "comma-separated message IDs")
		}
		switch name {
		case "watch":
			f.StringVar(&device, "device", "", "session device ID")
		case "confirm":
			f.Int64Var(&through, "through", 0, "foreground read position")
		case "settings":
			f.BoolVar(&typing, "typing", false, "share typing")
			f.BoolVar(&read, "read", false, "share read position")
		case "receipts":
			f.Int64Var(&list, "readers", 0, "include readers for this ID")
			f.Int32Var(&after, "after", 0, "reader cursor")
		case "typing":
			f.Int64Var(&root, "thread", 0, "thread root ID")
			f.BoolVar(&active, "active", true, "set false to stop")
		}
		cmd.AddCommand(c)
	}
	return cmd
}
