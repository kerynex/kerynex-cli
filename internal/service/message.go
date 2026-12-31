package service

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/kerynex/kerynex-cli/internal/net"
	"github.com/kerynex/kerynex-cli/internal/store"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
	"google.golang.org/protobuf/proto"
)

// MessageService handles message sending, history, and local message operations.
type MessageService struct {
	replyTo *int64
	rpc     *net.RPCClient
	db      *store.Store
	userID  int32
}

// NewMessageService creates a MessageService with the given dependencies.
func NewMessageService(rpc *net.RPCClient, db *store.Store, userID int32) *MessageService {
	return &MessageService{rpc: rpc, db: db, userID: userID}
}

// SetDB replaces the database (used when switching accounts).
func (m *MessageService) SetDB(db *store.Store) { m.db = db }

// SetUserID updates the current user ID (used when login state changes).
func (m *MessageService) SetUserID(userID int32) { m.userID = userID }

// ReplyTo binds only this send to the chosen parent, including media uploads.
func (m MessageService) ReplyTo(id int64) *MessageService {
	if id > 0 {
		m.replyTo = &id
	}
	return &m
}

func (m *MessageService) GetThreadHistory(ctx context.Context, conv, root, before int64) (*apiv1.GetThreadHistoryResponse, error) {
	req := &apiv1.GetThreadHistoryRequest{ConversationId: conv, ThreadRootId: root, Limit: 30}
	if before > 0 {
		req.Cursor = &apiv1.GetThreadHistoryRequest_BeforeMessageId{BeforeMessageId: before}
	}
	resp, err := m.rpc.Message.GetThreadHistory(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, fmt.Errorf("get thread: %w", err)
	}
	return resp.Msg, nil
}

// SendTextMessage sends a text message with optimistic local insert.
// Idempotency key: clientMsgID = time.Now().UnixNano().
// Sender auto-read is NOT handled here; it is applied in applySnUpdate.
func (m *MessageService) SendTextMessage(ctx context.Context, convID int64, text string) (int64, error) {
	return m.sendBody(ctx, convID, &sharedv1.MessageBody{Type: sharedv1.MessageType_MESSAGE_TYPE_TEXT, Content: &sharedv1.MessageBody_Text{Text: &sharedv1.TextContent{Text: text}}})
}

func (m *MessageService) SendFileMessage(ctx context.Context, convID int64, f *sharedv1.MediaFileInfo) (int64, error) {
	return m.sendBody(ctx, convID, &sharedv1.MessageBody{Type: sharedv1.MessageType_MESSAGE_TYPE_FILE, Content: &sharedv1.MessageBody_File{File: &sharedv1.FileContent{FileId: f.FileId, Filename: f.FileName, SizeBytes: f.Size, MimeType: f.ContentType}}})
}

func (m *MessageService) SendMarkdownMessage(ctx context.Context, convID int64, markdown string) (int64, error) {
	return m.sendBody(ctx, convID, &sharedv1.MessageBody{Type: sharedv1.MessageType_MESSAGE_TYPE_MARKDOWN, Content: &sharedv1.MessageBody_Markdown{Markdown: &sharedv1.MarkdownContent{RawMarkdown: markdown}}})
}

// SendMediaMessage sends a playable attachment. /file always preserves the original filename.
func (m *MessageService) SendMediaMessage(ctx context.Context, convID int64, f *sharedv1.MediaFileInfo) (int64, error) {
	body := mediaBody(f)
	if body == nil {
		return m.SendFileMessage(ctx, convID, f)
	}
	return m.sendBody(ctx, convID, body)
}

func mediaBody(f *sharedv1.MediaFileInfo) *sharedv1.MessageBody {
	duration := int32(min(max(f.DurationMs, 0), math.MaxInt32))
	switch {
	case strings.HasPrefix(f.ContentType, "image/"):
		return &sharedv1.MessageBody{Type: sharedv1.MessageType_MESSAGE_TYPE_IMAGE, Content: &sharedv1.MessageBody_Image{Image: &sharedv1.ImageContent{
			FileId: f.FileId, SizeBytes: f.Size, Format: f.ContentType, Width: f.Width, Height: f.Height, ThumbnailFileId: f.ThumbnailFileId}}}
	case strings.HasPrefix(f.ContentType, "audio/"):
		return &sharedv1.MessageBody{Type: sharedv1.MessageType_MESSAGE_TYPE_AUDIO, Content: &sharedv1.MessageBody_Audio{Audio: &sharedv1.AudioContent{
			FileId: f.FileId, SizeBytes: f.Size, DurationMs: duration}}}
	case strings.HasPrefix(f.ContentType, "video/"):
		return &sharedv1.MessageBody{Type: sharedv1.MessageType_MESSAGE_TYPE_VIDEO, Content: &sharedv1.MessageBody_Video{Video: &sharedv1.VideoContent{
			FileId: f.FileId, SizeBytes: f.Size, DurationMs: duration, Width: f.Width, Height: f.Height, ThumbnailFileId: f.ThumbnailFileId}}}
	default:
		return nil
	}
}

func (m *MessageService) sendBody(ctx context.Context, convID int64, body *sharedv1.MessageBody) (int64, error) {
	encoded, err := proto.Marshal(body)
	if err != nil {
		return 0, fmt.Errorf("encode outgoing message: %w", err)
	}
	text := ExtractTextContent(&sharedv1.MessageEnvelope{Body: body})
	clientMsgID := time.Now().UnixNano()

	// Optimistic insert with negative messageID as placeholder.
	localMsg := &store.Message{
		ConversationID:  convID,
		MessageID:       -clientMsgID,
		SenderID:        m.userID,
		MsgType:         int(body.Type),
		Content:         text,
		Body:            encoded,
		CreatedAt:       time.Now().UnixMilli(),
		SendState:       store.SendStateSending,
		ClientMessageID: clientMsgID,
	}
	if m.replyTo != nil {
		localMsg.ReplyToMsgID = *m.replyTo
	}
	if err := m.db.InsertMessage(ctx, localMsg); err != nil {
		slog.Warn("optimistic insert failed", "error", err, "conv_id", convID)
	}

	resp, err := m.rpc.Message.SendMessage(ctx, connect.NewRequest(&apiv1.SendMessageRequest{
		ReplyToMessageId: m.replyTo,
		ConversationId:   convID,
		ClientMessageId:  clientMsgID,
		Body:             body,
	}))
	if err != nil {
		if dbErr := m.db.UpdateSendState(ctx, convID, -clientMsgID, store.SendStateFailed); dbErr != nil {
			slog.Warn("mark message failed", "error", dbErr, "conv_id", convID)
		}
		return 0, fmt.Errorf("send message: %w", err)
	}

	// Replace optimistic message with server-confirmed message.
	if err := m.db.DeleteMessage(ctx, convID, -clientMsgID); err != nil {
		slog.Warn("delete optimistic message", "error", err, "conv_id", convID)
	}
	localMsg.MessageID = resp.Msg.GetMessageId()
	localMsg.ThreadRootID = resp.Msg.GetThreadRootId()
	localMsg.CreatedAt = resp.Msg.GetCreatedAt()
	localMsg.SendState = store.SendStateSent
	if err := m.db.InsertMessage(ctx, localMsg); err != nil {
		return localMsg.MessageID, fmt.Errorf("insert confirmed message: %w", err)
	}
	if err := m.db.UpdateLastMessage(ctx, convID, localMsg.MessageID, localMsg.CreatedAt); err != nil {
		slog.Warn("update last message", "error", err, "conv_id", convID)
	}

	return localMsg.MessageID, nil
}

// GetHistory fetches message history from the server.
func (m *MessageService) GetHistory(ctx context.Context, convID int64, beforeMsgID int64, limit int32) ([]*sharedv1.MessageEnvelope, error) {
	req := &apiv1.GetMessageHistoryRequest{ConversationId: convID, Limit: limit}
	// A present zero cursor would exclude all messages on the initial page.
	if beforeMsgID > 0 {
		req.BeforeMessageId = &beforeMsgID
	}
	resp, err := m.rpc.Message.GetMessageHistory(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, fmt.Errorf("get message history: %w", err)
	}
	return resp.Msg.GetMessages(), nil
}

// LoadLocalMessages loads messages from the local DB.
func (m *MessageService) LoadLocalMessages(convID int64, beforeMsgID int64, limit int) ([]*store.Message, error) {
	msgs, err := m.db.GetMessages(context.Background(), convID, beforeMsgID, limit)
	if err != nil {
		return nil, fmt.Errorf("load local messages: %w", err)
	}
	return msgs, nil
}

// EditMessage edits a previously sent message.
func (m *MessageService) EditMessage(ctx context.Context, convID, msgID int64, newText string) error {
	_, err := m.rpc.Message.EditMessage(ctx, connect.NewRequest(&apiv1.EditMessageRequest{
		ConversationId: convID,
		MessageId:      msgID,
		NewBody: &sharedv1.MessageBody{
			Type: sharedv1.MessageType_MESSAGE_TYPE_TEXT,
			Content: &sharedv1.MessageBody_Text{
				Text: &sharedv1.TextContent{Text: newText},
			},
		},
	}))
	if err != nil {
		return fmt.Errorf("edit message: %w", err)
	}
	return nil
}

// RecallMessage recalls a sent message.
func (m *MessageService) RecallMessage(ctx context.Context, convID, msgID int64) error {
	_, err := m.rpc.Message.RecallMessage(ctx, connect.NewRequest(&apiv1.RecallMessageRequest{
		ConversationId: convID,
		MessageId:      msgID,
	}))
	if err != nil {
		return fmt.Errorf("recall message: %w", err)
	}
	return nil
}

// MarkAsRead marks messages as read up to the given message ID.
func (m *MessageService) MarkAsRead(ctx context.Context, convID, upToMsgID int64) error {
	_, err := m.rpc.Conversation.MarkAsRead(ctx, connect.NewRequest(&apiv1.MarkAsReadRequest{
		ConversationId: convID,
		UpToMessageId:  upToMsgID,
	}))
	if err != nil {
		return fmt.Errorf("mark as read: %w", err)
	}
	if err := m.db.UpdateReadWatermark(ctx, convID, upToMsgID); err != nil {
		return fmt.Errorf("update read watermark: %w", err)
	}
	return nil
}

// SubmitCardAction submits an Adaptive Card Action.Submit for a card interaction.
func (m *MessageService) SubmitCardAction(ctx context.Context, convID, msgID int64, actionData, verb string) error {
	_, err := m.rpc.Message.SubmitCardAction(ctx, connect.NewRequest(&apiv1.SubmitCardActionRequest{
		ConversationId: convID,
		MessageId:      msgID,
		ActionData:     actionData,
		Verb:           verb,
	}))
	if err != nil {
		return fmt.Errorf("submit card action: %w", err)
	}
	return nil
}
