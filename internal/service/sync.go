package service

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/kerynex/kerynex-cli/internal/net"
	"github.com/kerynex/kerynex-cli/internal/store"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
	"google.golang.org/protobuf/proto"
)

// SyncEngine manages local state synchronization with the server.
// It handles cold start (full sync), warm start (incremental), real-time
// updates via WebSocket, and streaming message disconnect recovery.
type SyncEngine struct {
	rpc    *net.RPCClient
	db     *store.Store
	userID int32

	mu              sync.Mutex
	catchUpInFlight bool

	// OnSyncComplete is called when initial sync finishes.
	OnSyncComplete func()
	// OnCatchUpDone is called when a background gap catch-up finishes,
	// so the UI layer can refresh. Runs on a background goroutine.
	OnCatchUpDone func()
}

// NewSyncEngine creates a SyncEngine with the given RPC client and store.
func NewSyncEngine(rpc *net.RPCClient, db *store.Store) *SyncEngine {
	return &SyncEngine{rpc: rpc, db: db}
}

// SetDB replaces the database (used when switching accounts).
func (s *SyncEngine) SetDB(db *store.Store) { s.db = db }

// SetUserID sets the current user ID for conversation ID computation.
func (s *SyncEngine) SetUserID(userID int32) { s.userID = userID }

// Start chooses cold start or warm start based on local state.
// localSN == 0 → cold start; localSN > 0 → warm start.
func (s *SyncEngine) Start(ctx context.Context) error {
	localSN, err := s.db.GetLocalSN(ctx)
	if err != nil || localSN == 0 {
		return s.coldStart(ctx)
	}
	return s.WarmStart(ctx)
}

// coldStart performs a full initial sync.
func (s *SyncEngine) coldStart(ctx context.Context) error {
	// Phase 1: GetCurrentState — establish baseline SN.
	stateResp, err := s.rpc.Sync.GetCurrentState(ctx, connect.NewRequest(&apiv1.GetCurrentStateRequest{}))
	if err != nil {
		return fmt.Errorf("get current state: %w", err)
	}
	baseSN := stateResp.Msg.GetState().GetLatestSn()
	if err := s.db.SetLocalSN(ctx, baseSN); err != nil {
		return fmt.Errorf("set base SN: %w", err)
	}

	// Phase 2: Fetch initial data in parallel.
	type fetchResult struct {
		name string
		err  error
	}
	ch := make(chan fetchResult, 6)

	go func() { ch <- fetchResult{"profile", s.fetchProfile(ctx)} }()
	go func() { ch <- fetchResult{"conversations", s.fetchConversations(ctx)} }()
	go func() { ch <- fetchResult{"contacts", s.fetchContacts(ctx)} }()
	go func() { ch <- fetchResult{"groups", s.fetchGroups(ctx)} }()
	go func() { ch <- fetchResult{"blocked", s.fetchBlocked(ctx)} }()
	go func() { ch <- fetchResult{"pending_requests", s.fetchPendingRequests(ctx)} }()

	var firstErr error
	for range 6 {
		r := <-ch
		if r.err != nil {
			slog.Warn("sync cold start fetch failed", "source", r.name, "error", r.err)
			if firstErr == nil {
				firstErr = fmt.Errorf("fetch %s: %w", r.name, r.err)
			}
		}
	}
	if firstErr != nil {
		return firstErr
	}

	// Phase 3: Catch up any updates that happened during snapshot.
	if _, err := s.runCatchUp(ctx); err != nil {
		return fmt.Errorf("cold start catch up: %w", err)
	}

	return nil
}

// WarmStart performs incremental sync after reconnect.
// Exported because the UI layer calls it on WebSocket reconnection.
func (s *SyncEngine) WarmStart(ctx context.Context) error {
	if _, err := s.runCatchUp(ctx); err != nil {
		return err
	}
	// Incremental updates do not include the group directory.
	if err := s.fetchGroups(ctx); err != nil {
		slog.Warn("refresh group directory after reconnect", "error", err)
	}
	return s.RecoverIncompleteStreams(ctx)
}

func (s *SyncEngine) beginCatchUp() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.catchUpInFlight {
		return false
	}
	s.catchUpInFlight = true
	return true
}

func (s *SyncEngine) endCatchUp() {
	s.mu.Lock()
	s.catchUpInFlight = false
	s.mu.Unlock()
}

func (s *SyncEngine) runCatchUp(ctx context.Context) (bool, error) {
	if !s.beginCatchUp() {
		return false, nil
	}
	defer s.endCatchUp()
	return true, s.catchUp(ctx)
}

// catchUp fetches and applies missed SnUpdates using a two-phase approach:
// Phase 1: Collect all pages of SnUpdates.
// Phase 2: Apply all collected updates at once.
// Phase 3: Update localSN to the server's latest.
func (s *SyncEngine) catchUp(ctx context.Context) error {
	localSN, err := s.db.GetLocalSN(ctx)
	if err != nil {
		return fmt.Errorf("get local SN: %w", err)
	}

	// Phase 1: Collect all pages.
	var allUpdates []*sharedv1.SnUpdate
	var latestSN int32
	currentSN := localSN

	for {
		resp, err := s.rpc.Sync.GetDifference(ctx, connect.NewRequest(&apiv1.GetDifferenceRequest{
			Sn: currentSN,
		}))
		if err != nil {
			return fmt.Errorf("get difference from SN %d: %w", currentSN, err)
		}

		if resp.Msg.GetUpdateTooLong() {
			slog.Warn("sync update too long, falling back to cold start")
			if err := s.db.ClearAll(ctx); err != nil {
				return fmt.Errorf("clear all for cold start fallback: %w", err)
			}
			return s.coldStart(ctx)
		}

		allUpdates = append(allUpdates, resp.Msg.GetUpdates()...)
		latestSN = resp.Msg.GetSn()

		if !resp.Msg.GetHasMore() {
			break
		}
		// Advance cursor for next page.
		if latestSN > currentSN {
			currentSN = latestSN
		}
	}

	// Phase 2: Apply all collected updates.
	for _, u := range allUpdates {
		if err := s.applySnUpdate(ctx, u); err != nil {
			return fmt.Errorf("apply sync update %d: %w", u.GetSn(), err)
		}
	}

	// Phase 3: Update localSN.
	if latestSN > localSN {
		if err := s.db.SetLocalSN(ctx, latestSN); err != nil {
			return fmt.Errorf("set local SN to %d: %w", latestSN, err)
		}
	}

	return nil
}

// HandleUpdate processes a real-time pushed update from WebSocket.
func (s *SyncEngine) HandleUpdate(update *apiv1.Update) {
	ctx := context.Background()

	// Cache related users from the update wrapper.
	for _, u := range update.GetUsers() {
		s.cacheUserInfo(ctx, u)
	}
	// Cache related groups from the update wrapper.
	for _, g := range update.GetGroups() {
		s.cacheGroupInfo(ctx, g)
	}

	if sn := update.GetSnUpdate(); sn != nil {
		localSN, err := s.db.GetLocalSN(ctx)
		if err != nil {
			slog.Warn("sync get local SN for update", "error", err)
			return
		}

		if sn.GetSn() <= localSN {
			// Duplicate or old — discard.
			return
		}

		if sn.GetSn() > localSN+1 {
			// Gap detected — trigger background catch-up.
			go func() {
				catchCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				ran, err := s.runCatchUp(catchCtx)
				if err != nil {
					slog.Warn("sync background catch up failed", "error", err)
					return
				}
				if ran && s.OnCatchUpDone != nil {
					s.OnCatchUpDone()
				}
			}()
			return
		}

		// Contiguous update (sn == localSN + 1): apply directly.
		if err := s.applySnUpdate(ctx, sn); err != nil {
			slog.Warn("sync apply sn update", "sn", sn.GetSn(), "error", err)
			return
		}
		if err := s.db.SetLocalSN(ctx, sn.GetSn()); err != nil {
			slog.Warn("sync set local SN", "sn", sn.GetSn(), "error", err)
		}
	}

	if nonSn := update.GetNonSnUpdate(); nonSn != nil {
		if err := s.applyNonSnUpdate(ctx, nonSn); err != nil {
			slog.Warn("sync apply non-sn update", "error", err)
		}
	}
}

// applySnUpdate dispatches a sequenced update to the appropriate handler.
// Covers all 18 SnUpdate oneof types.
func (s *SyncEngine) applySnUpdate(ctx context.Context, sn *sharedv1.SnUpdate) error {
	switch u := sn.GetUpdate().(type) {
	case *sharedv1.SnUpdate_MessageEnvelope:
		return s.handleMessageEnvelope(ctx, u.MessageEnvelope)

	case *sharedv1.SnUpdate_FriendRequestReceived:
		return s.handleFriendRequestReceived(ctx, u.FriendRequestReceived)

	case *sharedv1.SnUpdate_FriendRequestAccepted:
		return s.handleFriendRequestAccepted(ctx, u.FriendRequestAccepted)

	case *sharedv1.SnUpdate_FriendRequestRejected:
		// No local persistence. Online toast only.
		slog.Info("sync friend request rejected",
			"request_id", u.FriendRequestRejected.GetRequestId(),
			"rejector_id", u.FriendRequestRejected.GetRejectorId())
		return nil

	case *sharedv1.SnUpdate_ContactDeleted:
		return s.db.DeleteContact(ctx, u.ContactDeleted.GetPeerUserId())

	case *sharedv1.SnUpdate_UserBlockToggled:
		evt := u.UserBlockToggled
		if evt.GetIsBlocked() {
			return s.db.UpsertBlocked(ctx, evt.GetTargetUserId(), time.Now().UnixMilli())
		}
		return s.db.DeleteBlocked(ctx, evt.GetTargetUserId())

	case *sharedv1.SnUpdate_UserProfileUpdated:
		return s.handleUserProfileUpdated(ctx, u.UserProfileUpdated)

	case *sharedv1.SnUpdate_ConversationAction:
		return s.handleConversationAction(ctx, u.ConversationAction)

	case *sharedv1.SnUpdate_ReadReceipt:
		return s.db.UpdateReadWatermark(ctx, u.ReadReceipt.GetConversationId(), u.ReadReceipt.GetLastReadMessageId())

	case *sharedv1.SnUpdate_AgentStatusChanged:
		return s.handleAgentStatusChanged(ctx, u.AgentStatusChanged)

	case *sharedv1.SnUpdate_FriendRequestSent:
		// Multi-device sync: no local action needed.
		return nil

	case *sharedv1.SnUpdate_ContactAliasUpdated:
		return s.db.UpdateAlias(ctx, u.ContactAliasUpdated.GetContactUserId(), u.ContactAliasUpdated.GetNewAlias())

	case *sharedv1.SnUpdate_UsernameChanged:
		return s.handleUsernameChanged(ctx, u.UsernameChanged)

	case *sharedv1.SnUpdate_GroupDissolved:
		return s.db.DeleteGroup(ctx, u.GroupDissolved.GetGroupId())

	case *sharedv1.SnUpdate_RemovedFromGroup:
		return s.db.DeleteGroup(ctx, u.RemovedFromGroup.GetGroupId())

	case *sharedv1.SnUpdate_MessageDeleted:
		return s.handleMessageDeleted(ctx, u.MessageDeleted)

	case *sharedv1.SnUpdate_ContactAdded:
		return s.handleContactAdded(ctx, u.ContactAdded)

	default:
		slog.Warn("sync unknown sn update type", "sn", sn.GetSn())
		return nil
	}
}

func (s *SyncEngine) handleMessageEnvelope(ctx context.Context, msg *sharedv1.MessageEnvelope) error {
	var bodyBytes []byte
	if msg.GetBody() != nil {
		var err error
		bodyBytes, err = proto.Marshal(msg.GetBody())
		if err != nil {
			return fmt.Errorf("marshal message body: %w", err)
		}
	}
	var replyCtxBytes []byte
	if msg.GetReplyTo() != nil {
		var err error
		replyCtxBytes, err = proto.Marshal(msg.GetReplyTo())
		if err != nil {
			return fmt.Errorf("marshal reply context: %w", err)
		}
	}

	if err := s.db.InsertMessage(ctx, &store.Message{
		ConversationID: msg.GetConversationId(),
		MessageID:      msg.GetMessageId(),
		SenderID:       msg.GetSenderId(),
		MsgType:        int(msg.GetBody().GetType()),
		Content:        ExtractTextContent(msg),
		Body:           bodyBytes,
		ReplyContext:   replyCtxBytes,
		CreatedAt:      msg.GetCreatedAt(),
		EditedAt:       msg.GetUpdatedAt(),
		Edited:         msg.GetEdited(),
		SendState:      store.SendStateSent,
	}); err != nil {
		return fmt.Errorf("insert message %d: %w", msg.GetMessageId(), err)
	}

	if kind, groupID, _ := store.ParseConversationID(msg.GetConversationId()); kind == store.ConversationTypeGroup && groupID > 0 {
		if err := s.db.EnsureGroupConversation(ctx, groupID); err != nil {
			return err
		}
	}
	if err := s.db.UpdateLastMessage(ctx, msg.GetConversationId(), msg.GetMessageId(), msg.GetCreatedAt()); err != nil {
		return fmt.Errorf("update last message for conversation %d: %w", msg.GetConversationId(), err)
	}

	// Sender auto-read: when sender_id == self, update last_read_message_id.
	if msg.GetSenderId() == s.userID {
		if err := s.db.UpdateReadWatermark(ctx, msg.GetConversationId(), msg.GetMessageId()); err != nil {
			return fmt.Errorf("sender auto-read for conversation %d: %w", msg.GetConversationId(), err)
		}
	}

	// Handle GROUP type messages: parse GroupContent events to update groups_cache.
	if msg.GetBody().GetType() == sharedv1.MessageType_MESSAGE_TYPE_GROUP {
		if gc, ok := msg.GetBody().GetContent().(*sharedv1.MessageBody_Group); ok && gc.Group != nil {
			s.handleGroupContentEvent(ctx, msg.GetConversationId(), gc.Group)
		}
	}

	return nil
}

// handleGroupContentEvent processes group system events embedded in messages.
func (s *SyncEngine) handleGroupContentEvent(_ context.Context, convID int64, gc *sharedv1.GroupContent) {
	// GroupInfoChanged events mean the group metadata was updated.
	// The actual new values come from Update.groups (already cached by HandleUpdate).
	// Other events (MemberJoined, MemberLeft, etc.) are informational system messages.
	switch gc.GetEvent().(type) {
	case *sharedv1.GroupContent_GroupInfoChanged:
		// Already handled by caching Update.groups in HandleUpdate.
		slog.Debug("sync group info changed event", "conversation_id", convID)
	default:
		// MemberJoined, MemberLeft, MemberKicked, AgentAdded, AgentRemoved
		// are informational — the message itself is already inserted.
	}
}

func (s *SyncEngine) handleFriendRequestReceived(ctx context.Context, evt *sharedv1.FriendRequestReceivedEvent) error {
	r := evt.GetRequest()
	cached, _ := s.db.GetUserCache(ctx, r.GetFromUserId())
	nick, avatar := "", ""
	if cached != nil {
		nick = cached.Nickname
		avatar = cached.AvatarURL
	}
	return s.db.UpsertPendingRequest(ctx, &store.PendingRequest{
		RequestID:     r.GetRequestId(),
		FromUserID:    r.GetFromUserId(),
		FromNickname:  nick,
		FromAvatarURL: avatar,
		Message:       r.GetMessage(),
		CreatedAt:     r.GetCreatedAt(),
	})
}

func (s *SyncEngine) handleFriendRequestAccepted(ctx context.Context, evt *sharedv1.FriendRequestAcceptedEvent) error {
	r := evt.GetRequest()
	if err := s.db.DeletePendingRequest(ctx, r.GetRequestId()); err != nil {
		return fmt.Errorf("delete pending request %d: %w", r.GetRequestId(), err)
	}

	peerID := r.GetFromUserId()
	if peerID == s.userID {
		peerID = r.GetToUserId()
	}

	if err := s.db.UpsertContact(ctx, &store.Contact{
		UserID:  peerID,
		AddedAt: time.Now().UnixMilli(),
	}); err != nil {
		return fmt.Errorf("upsert contact %d: %w", peerID, err)
	}

	return s.db.UpsertConversation(ctx, &store.Conversation{
		ConversationID:   store.MakePrivateConversationID(s.userID, peerID),
		ConversationType: store.ConversationTypePrivate,
		PeerUserID:       peerID,
	})
}

func (s *SyncEngine) handleUserProfileUpdated(ctx context.Context, evt *sharedv1.UserProfileUpdatedEvent) error {
	existing, err := s.db.GetUserCache(ctx, evt.GetUserId())
	if err != nil {
		existing = &store.UserCache{UserID: evt.GetUserId()}
	}
	if evt.NewNickname != nil {
		existing.Nickname = *evt.NewNickname
	}
	if evt.NewAvatarUrl != nil {
		existing.AvatarURL = *evt.NewAvatarUrl
	}
	if evt.NewSignature != nil {
		existing.Signature = *evt.NewSignature
	}
	existing.UpdatedAt = time.Now().UnixMilli()
	if err := s.db.UpsertUserCache(ctx, existing); err != nil {
		return fmt.Errorf("upsert user cache %d: %w", evt.GetUserId(), err)
	}

	// If this is the current user, also update my_profile.
	if evt.GetUserId() == s.userID {
		profile, err := s.db.GetMyProfile(ctx)
		if err != nil {
			return nil //nolint:nilerr // profile not yet saved locally, skip update
		}
		if evt.NewNickname != nil {
			profile.Nickname = *evt.NewNickname
		}
		if evt.NewAvatarUrl != nil {
			profile.AvatarURL = *evt.NewAvatarUrl
		}
		if evt.NewSignature != nil {
			profile.Signature = *evt.NewSignature
		}
		if err := s.db.UpsertMyProfile(ctx, profile); err != nil {
			return fmt.Errorf("update my profile: %w", err)
		}
	}
	return nil
}

func (s *SyncEngine) handleConversationAction(ctx context.Context, evt *sharedv1.ConversationActionEvent) error {
	switch evt.GetAction() {
	case sharedv1.ConversationActionType_CONVERSATION_ACTION_TYPE_MUTE:
		return s.db.SetMuted(ctx, evt.GetConversationId(), true)
	case sharedv1.ConversationActionType_CONVERSATION_ACTION_TYPE_UNMUTE:
		return s.db.SetMuted(ctx, evt.GetConversationId(), false)
	case sharedv1.ConversationActionType_CONVERSATION_ACTION_TYPE_DELETE:
		if err := s.db.DeleteConversation(ctx, evt.GetConversationId()); err != nil {
			return fmt.Errorf("delete conversation %d: %w", evt.GetConversationId(), err)
		}
		// clear_messages is an independent flag: when true, also clear local messages.
		if evt.GetClearMessages() {
			if err := s.db.DeleteMessagesUpTo(ctx, evt.GetConversationId(), maxInt64); err != nil {
				return fmt.Errorf("clear messages for conversation %d: %w", evt.GetConversationId(), err)
			}
		}
		return nil
	case sharedv1.ConversationActionType_CONVERSATION_ACTION_TYPE_UNSPECIFIED:
		return nil
	default:
		slog.Warn("sync unknown conversation action", "action", evt.GetAction())
		return nil
	}
}

func (s *SyncEngine) handleAgentStatusChanged(ctx context.Context, evt *sharedv1.AgentStatusChangedEvent) error {
	// Update users_cache with the agent's new status.
	existing, err := s.db.GetUserCache(ctx, evt.GetAgentUserId())
	if err != nil {
		// Agent not in cache — create a minimal entry.
		existing = &store.UserCache{UserID: evt.GetAgentUserId()}
	}
	existing.AccountType = int(sharedv1.AccountType_ACCOUNT_TYPE_AGENT)
	existing.UpdatedAt = time.Now().UnixMilli()
	if err := s.db.UpsertUserCache(ctx, existing); err != nil {
		return fmt.Errorf("upsert agent user cache %d: %w", evt.GetAgentUserId(), err)
	}

	// Update agents_cache status.
	agentCache, err := s.db.GetAgentCache(ctx, evt.GetAgentUserId())
	if err != nil {
		agentCache = &store.AgentCache{AgentUserID: evt.GetAgentUserId()}
	}
	agentCache.Status = int(evt.GetNewStatus())
	agentCache.UpdatedAt = time.Now().UnixMilli()
	return s.db.UpsertAgentCache(ctx, agentCache)
}

func (s *SyncEngine) handleUsernameChanged(ctx context.Context, evt *sharedv1.UsernameChangedEvent) error {
	existing, err := s.db.GetUserCache(ctx, evt.GetUserId())
	if err != nil {
		existing = &store.UserCache{UserID: evt.GetUserId()}
	}
	existing.Username = evt.GetNewUsername()
	existing.UpdatedAt = time.Now().UnixMilli()
	if err := s.db.UpsertUserCache(ctx, existing); err != nil {
		return fmt.Errorf("upsert user cache %d: %w", evt.GetUserId(), err)
	}

	// If this is the current user, also update my_profile.
	if evt.GetUserId() == s.userID {
		profile, err := s.db.GetMyProfile(ctx)
		if err != nil {
			return nil //nolint:nilerr // profile not yet saved locally, skip update
		}
		profile.Username = evt.GetNewUsername()
		if err := s.db.UpsertMyProfile(ctx, profile); err != nil {
			return fmt.Errorf("update my profile username: %w", err)
		}
	}
	return nil
}

func (s *SyncEngine) handleMessageDeleted(ctx context.Context, evt *sharedv1.MessageDeletedEvent) error {
	for _, msgID := range evt.GetMessageIds() {
		if err := s.db.DeleteMessage(ctx, evt.GetConversationId(), msgID); err != nil {
			return fmt.Errorf("delete message %d: %w", msgID, err)
		}
	}
	if evt.GetUpToMessageId() > 0 {
		if err := s.db.DeleteMessagesUpTo(ctx, evt.GetConversationId(), evt.GetUpToMessageId()); err != nil {
			return fmt.Errorf("delete messages up to %d: %w", evt.GetUpToMessageId(), err)
		}
	}
	return nil
}

func (s *SyncEngine) handleContactAdded(ctx context.Context, evt *sharedv1.ContactAddedEvent) error {
	if err := s.db.UpsertContact(ctx, &store.Contact{
		UserID:  evt.GetPeerUserId(),
		AddedAt: time.Now().UnixMilli(),
	}); err != nil {
		return fmt.Errorf("upsert contact %d: %w", evt.GetPeerUserId(), err)
	}
	return s.db.UpsertConversation(ctx, &store.Conversation{
		ConversationID:   store.MakePrivateConversationID(s.userID, evt.GetPeerUserId()),
		ConversationType: store.ConversationTypePrivate,
		PeerUserID:       evt.GetPeerUserId(),
	})
}

// applyNonSnUpdate handles non-sequenced updates (streaming messages, callback answers).
func (s *SyncEngine) applyNonSnUpdate(ctx context.Context, nsn *sharedv1.NonSnUpdate) error {
	switch u := nsn.GetUpdate().(type) {
	case *sharedv1.NonSnUpdate_MessageEnvelope:
		return s.handleStreamingMessage(ctx, u.MessageEnvelope)
	case *sharedv1.NonSnUpdate_CardActionAnswer:
		// Card action answers are handled at the UI layer as notifications.
		slog.Debug("sync card action answer",
			"action_id", u.CardActionAnswer.GetActionId(),
			"text", u.CardActionAnswer.GetText())
		return nil
	default:
		slog.Warn("sync unknown non-sn update type")
		return nil
	}
}

// handleStreamingMessage processes streaming message phases (START/DELTA/END/ERROR).
func (s *SyncEngine) handleStreamingMessage(ctx context.Context, msg *sharedv1.MessageEnvelope) error {
	body := msg.GetBody()
	if body == nil {
		return nil
	}

	sc, ok := body.GetContent().(*sharedv1.MessageBody_Stream)
	if !ok {
		// Non-streaming NonSnUpdate message — insert normally.
		return s.insertNonStreamMessage(ctx, msg)
	}

	stream := sc.Stream
	convID := msg.GetConversationId()
	msgID := msg.GetMessageId()

	switch stream.GetPhase() {
	case sharedv1.StreamPhase_STREAM_PHASE_START:
		// Create placeholder message and track in incomplete_streams.
		if err := s.db.InsertMessage(ctx, &store.Message{
			ConversationID: convID,
			MessageID:      msgID,
			SenderID:       msg.GetSenderId(),
			MsgType:        int(body.GetType()),
			Content:        "",
			CreatedAt:      msg.GetCreatedAt(),
			SendState:      store.SendStateSent,
		}); err != nil {
			return fmt.Errorf("insert stream start message %d: %w", msgID, err)
		}
		if err := s.db.UpdateLastMessage(ctx, convID, msgID, msg.GetCreatedAt()); err != nil {
			return fmt.Errorf("update last message for stream start: %w", err)
		}
		return s.db.InsertIncompleteStream(ctx, &store.IncompleteStream{
			ConversationID: convID,
			MessageID:      msgID,
			StartedAt:      time.Now().UnixMilli(),
		})

	case sharedv1.StreamPhase_STREAM_PHASE_DELTA:
		// Append delta text using UpsertStreamMessage.
		content := stream.GetAccumulatedText()
		if content == "" {
			content = stream.GetDelta()
		}
		bodyBytes, err := proto.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal stream delta body: %w", err)
		}
		return s.db.UpsertStreamMessage(ctx, &store.Message{
			ConversationID: convID,
			MessageID:      msgID,
			SenderID:       msg.GetSenderId(),
			MsgType:        int(body.GetType()),
			Content:        content,
			Body:           bodyBytes,
			CreatedAt:      msg.GetCreatedAt(),
			SendState:      store.SendStateSent,
		})

	case sharedv1.StreamPhase_STREAM_PHASE_END:
		// Persist final content and remove from incomplete_streams.
		bodyBytes, err := proto.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal stream end body: %w", err)
		}
		if err := s.db.UpsertStreamMessage(ctx, &store.Message{
			ConversationID: convID,
			MessageID:      msgID,
			SenderID:       msg.GetSenderId(),
			MsgType:        int(body.GetType()),
			Content:        stream.GetAccumulatedText(),
			Body:           bodyBytes,
			CreatedAt:      msg.GetCreatedAt(),
			SendState:      store.SendStateSent,
		}); err != nil {
			return fmt.Errorf("upsert stream end message %d: %w", msgID, err)
		}
		return s.db.DeleteIncompleteStream(ctx, convID, msgID)

	case sharedv1.StreamPhase_STREAM_PHASE_ERROR:
		// Mark as failed and remove from incomplete_streams.
		bodyBytes, err := proto.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal stream error body: %w", err)
		}
		if err := s.db.UpsertStreamMessage(ctx, &store.Message{
			ConversationID: convID,
			MessageID:      msgID,
			SenderID:       msg.GetSenderId(),
			MsgType:        int(body.GetType()),
			Content:        stream.GetAccumulatedText(),
			Body:           bodyBytes,
			CreatedAt:      msg.GetCreatedAt(),
			SendState:      store.SendStateFailed,
		}); err != nil {
			return fmt.Errorf("upsert stream error message %d: %w", msgID, err)
		}
		return s.db.DeleteIncompleteStream(ctx, convID, msgID)

	default:
		slog.Warn("sync unknown stream phase", "phase", stream.GetPhase(), "message_id", msgID)
		return nil
	}
}

func (s *SyncEngine) insertNonStreamMessage(ctx context.Context, msg *sharedv1.MessageEnvelope) error {
	var bodyBytes []byte
	if msg.GetBody() != nil {
		var err error
		bodyBytes, err = proto.Marshal(msg.GetBody())
		if err != nil {
			return fmt.Errorf("marshal non-stream body: %w", err)
		}
	}
	return s.db.InsertMessage(ctx, &store.Message{
		ConversationID: msg.GetConversationId(),
		MessageID:      msg.GetMessageId(),
		SenderID:       msg.GetSenderId(),
		MsgType:        int(msg.GetBody().GetType()),
		Content:        ExtractTextContent(msg),
		Body:           bodyBytes,
		CreatedAt:      msg.GetCreatedAt(),
		SendState:      store.SendStateSent,
	})
}

// RecoverIncompleteStreams checks the incomplete_streams table after reconnection
// and fetches the latest state for each incomplete streaming message via GetMessage RPC.
func (s *SyncEngine) RecoverIncompleteStreams(ctx context.Context) error {
	streams, err := s.db.ListIncompleteStreams(ctx)
	if err != nil {
		return fmt.Errorf("list incomplete streams: %w", err)
	}
	if len(streams) == 0 {
		return nil
	}

	slog.Info("sync recovering incomplete streams", "count", len(streams))

	for _, is := range streams {
		resp, err := s.rpc.Message.GetMessage(ctx, connect.NewRequest(&apiv1.GetMessageRequest{
			ConversationId: is.ConversationID,
			MessageId:      is.MessageID,
		}))
		if err != nil {
			slog.Warn("sync recover stream: get message failed",
				"conversation_id", is.ConversationID,
				"message_id", is.MessageID,
				"error", err)
			// Clean up the incomplete stream record even on error to avoid infinite retries.
			if delErr := s.db.DeleteIncompleteStream(ctx, is.ConversationID, is.MessageID); delErr != nil {
				slog.Warn("sync recover stream: delete incomplete stream failed", "error", delErr)
			}
			continue
		}

		msg := resp.Msg.GetMessage()
		if msg == nil {
			if delErr := s.db.DeleteIncompleteStream(ctx, is.ConversationID, is.MessageID); delErr != nil {
				slog.Warn("sync recover stream: delete incomplete stream failed", "error", delErr)
			}
			continue
		}

		// Update local message with server-side content.
		var bodyBytes []byte
		if msg.GetBody() != nil {
			bodyBytes, err = proto.Marshal(msg.GetBody())
			if err != nil {
				slog.Warn("sync recover stream: marshal body failed", "error", err)
			}
		}

		content := ExtractTextContent(msg)
		if err := s.db.UpsertStreamMessage(ctx, &store.Message{
			ConversationID: is.ConversationID,
			MessageID:      is.MessageID,
			SenderID:       msg.GetSenderId(),
			MsgType:        int(msg.GetBody().GetType()),
			Content:        content,
			Body:           bodyBytes,
			CreatedAt:      msg.GetCreatedAt(),
			SendState:      store.SendStateSent,
		}); err != nil {
			slog.Warn("sync recover stream: upsert message failed",
				"message_id", is.MessageID, "error", err)
		}

		// Clear the incomplete stream record.
		if err := s.db.DeleteIncompleteStream(ctx, is.ConversationID, is.MessageID); err != nil {
			slog.Warn("sync recover stream: delete incomplete stream failed", "error", err)
		}
	}

	slog.Info("sync incomplete stream recovery complete")
	return nil
}

// cacheUserInfo writes a UserInfo to the local users_cache.
func (s *SyncEngine) cacheUserInfo(ctx context.Context, u *sharedv1.UserInfo) {
	if u == nil {
		return
	}
	if err := s.db.UpsertUserCache(ctx, &store.UserCache{
		UserID:      u.GetUserId(),
		Username:    u.GetUsername(),
		Nickname:    u.GetNickname(),
		AvatarURL:   u.GetAvatarUrl(),
		Signature:   u.GetSignature(),
		AccountType: int(u.GetAccountType()),
		UpdatedAt:   time.Now().UnixMilli(),
	}); err != nil {
		slog.Warn("sync cache user info failed", "user_id", u.GetUserId(), "error", err)
	}
}

// cacheGroupInfo writes a GroupInfo to the local groups_cache.
func (s *SyncEngine) cacheGroupInfo(ctx context.Context, g *sharedv1.GroupInfo) {
	if g == nil {
		return
	}
	if err := s.db.UpsertGroupCache(ctx, &store.GroupCache{
		GroupID:     g.GetGroupId(),
		Name:        g.GetName(),
		AvatarURL:   g.GetAvatarUrl(),
		Description: g.GetDescription(),
		OwnerID:     g.GetOwnerId(),
		Status:      store.GroupLocalStatus(g.GetStatus()),
		UpdatedAt:   time.Now().UnixMilli(),
	}); err != nil {
		slog.Warn("sync cache group info failed", "group_id", g.GetGroupId(), "error", err)
	}
}

func (s *SyncEngine) fetchProfile(ctx context.Context) error {
	resp, err := s.rpc.User.GetProfile(ctx, connect.NewRequest(&apiv1.GetProfileRequest{}))
	if err != nil {
		return fmt.Errorf("get profile: %w", err)
	}
	return SaveProfileToStore(ctx, s.db, resp.Msg.GetProfile())
}

func (s *SyncEngine) fetchConversations(ctx context.Context) error {
	var beforeTime *int64
	for {
		req := &apiv1.ListConversationsRequest{Limit: 100}
		if beforeTime != nil {
			req.BeforeTime = beforeTime
		}
		resp, err := s.rpc.Conversation.ListConversations(ctx, connect.NewRequest(req))
		if err != nil {
			return fmt.Errorf("list conversations: %w", err)
		}

		for _, c := range resp.Msg.GetConversations() {
			conv := store.FromConversationInfo(c)
			if err := s.db.UpsertConversation(ctx, conv); err != nil {
				return fmt.Errorf("upsert conversation %d: %w", c.GetConversationId(), err)
			}
		}

		// Cache related users and groups.
		for _, u := range resp.Msg.GetRelatedUsers() {
			s.cacheUserInfo(ctx, u)
		}
		for _, g := range resp.Msg.GetRelatedGroups() {
			s.cacheGroupInfo(ctx, g)
		}

		if !resp.Msg.GetHasMore() || len(resp.Msg.GetConversations()) == 0 {
			break
		}
		last := resp.Msg.GetConversations()[len(resp.Msg.GetConversations())-1]
		t := last.GetLastMessageTime()
		beforeTime = &t
	}
	return nil
}

func (s *SyncEngine) fetchContacts(ctx context.Context) error {
	var afterID *int32
	for {
		req := &apiv1.ListContactsRequest{Limit: 200}
		if afterID != nil {
			req.AfterId = afterID
		}
		resp, err := s.rpc.Contact.ListContacts(ctx, connect.NewRequest(req))
		if err != nil {
			return fmt.Errorf("list contacts: %w", err)
		}

		for _, c := range resp.Msg.GetContacts() {
			alias := ""
			if c.Alias != nil {
				alias = *c.Alias
			}
			if err := s.db.UpsertContact(ctx, &store.Contact{
				UserID:      c.GetUser().GetUserId(),
				Alias:       alias,
				AccountType: int(c.GetUser().GetAccountType()),
				AddedAt:     c.GetCreatedAt(),
			}); err != nil {
				return fmt.Errorf("upsert contact %d: %w", c.GetUser().GetUserId(), err)
			}
			s.cacheUserInfo(ctx, c.GetUser())
		}

		if !resp.Msg.GetHasMore() || len(resp.Msg.GetContacts()) == 0 {
			break
		}
		last := resp.Msg.GetContacts()[len(resp.Msg.GetContacts())-1]
		id := last.GetUser().GetUserId()
		afterID = &id
	}
	return nil
}

func (s *SyncEngine) fetchGroups(ctx context.Context) error {
	var afterID *int32
	for {
		req := &apiv1.ListGroupsRequest{Limit: 200}
		if afterID != nil {
			req.AfterId = afterID
		}
		resp, err := s.rpc.Group.ListGroups(ctx, connect.NewRequest(req))
		// Direct-message-only servers do not expose the group directory.
		if afterID == nil && connect.CodeOf(err) == connect.CodeUnimplemented {
			return nil
		}
		if err != nil {
			return fmt.Errorf("list groups: %w", err)
		}

		for _, g := range resp.Msg.GetGroups() {
			if err := s.db.UpsertGroup(ctx, &store.Group{
				GroupID:        g.GetGroupId(),
				ConversationID: store.MakeGroupConversationID(g.GetGroupId()),
				JoinedAt:       g.GetCreatedAt(),
			}); err != nil {
				return fmt.Errorf("upsert group %d: %w", g.GetGroupId(), err)
			}
			s.cacheGroupInfo(ctx, g)
			if err := s.db.EnsureGroupConversation(ctx, g.GetGroupId()); err != nil {
				return err
			}
		}

		if !resp.Msg.GetHasMore() || len(resp.Msg.GetGroups()) == 0 {
			break
		}
		last := resp.Msg.GetGroups()[len(resp.Msg.GetGroups())-1]
		id := last.GetGroupId()
		afterID = &id
	}
	return nil
}

func (s *SyncEngine) fetchBlocked(ctx context.Context) error {
	resp, err := s.rpc.Contact.ListBlocked(ctx, connect.NewRequest(&apiv1.ListBlockedRequest{}))
	if err != nil {
		return fmt.Errorf("list blocked: %w", err)
	}
	for _, b := range resp.Msg.GetBlocked() {
		if err := s.db.UpsertBlocked(ctx, b.GetUser().GetUserId(), b.GetBlockedAt()); err != nil {
			return fmt.Errorf("upsert blocked %d: %w", b.GetUser().GetUserId(), err)
		}
	}
	return nil
}

func (s *SyncEngine) fetchPendingRequests(ctx context.Context) error {
	if err := s.db.ClearPendingRequests(ctx); err != nil {
		return fmt.Errorf("clear pending requests: %w", err)
	}
	resp, err := s.rpc.Contact.ListPendingRequests(ctx, connect.NewRequest(&apiv1.ListPendingRequestsRequest{}))
	if err != nil {
		return fmt.Errorf("list pending requests: %w", err)
	}
	// Cache related users.
	for _, u := range resp.Msg.GetUsers() {
		s.cacheUserInfo(ctx, u)
	}
	for _, r := range resp.Msg.GetItems() {
		cached, _ := s.db.GetUserCache(ctx, r.GetFromUserId())
		nick, avatar := "", ""
		if cached != nil {
			nick = cached.Nickname
			avatar = cached.AvatarURL
		}
		if err := s.db.UpsertPendingRequest(ctx, &store.PendingRequest{
			RequestID:     r.GetRequestId(),
			FromUserID:    r.GetFromUserId(),
			FromNickname:  nick,
			FromAvatarURL: avatar,
			Message:       r.GetMessage(),
			CreatedAt:     r.GetCreatedAt(),
		}); err != nil {
			return fmt.Errorf("upsert pending request %d: %w", r.GetRequestId(), err)
		}
	}
	return nil
}

// maxInt64 is used as a sentinel for "delete all messages" in a conversation.
const maxInt64 = int64(1<<63 - 1)

// ExtractTextContent extracts a human-readable text representation from a message.
func ExtractTextContent(msg *sharedv1.MessageEnvelope) string {
	if msg.GetBody() == nil {
		return ""
	}
	switch c := msg.GetBody().GetContent().(type) {
	case *sharedv1.MessageBody_Text:
		return c.Text.GetText()
	case *sharedv1.MessageBody_Markdown:
		return c.Markdown.GetRawMarkdown()
	case *sharedv1.MessageBody_Image:
		return fmt.Sprintf("[Image: %s]", c.Image.GetFormat())
	case *sharedv1.MessageBody_Audio:
		return fmt.Sprintf("[Audio: %ds]", c.Audio.GetDurationMs()/1000)
	case *sharedv1.MessageBody_Video:
		return fmt.Sprintf("[Video: %ds]", c.Video.GetDurationMs()/1000)
	case *sharedv1.MessageBody_File:
		return fmt.Sprintf("[File: %s] /download %s", c.File.GetFilename(), c.File.FileId)
	case *sharedv1.MessageBody_Card:
		ft := c.Card.GetFallbackText()
		if ft == "" {
			return "[Card]"
		}
		return fmt.Sprintf("[Card: %s]", ft)
	case *sharedv1.MessageBody_Stream:
		return c.Stream.GetAccumulatedText()
	case *sharedv1.MessageBody_Group:
		return FormatGroupEvent(c.Group)
	case *sharedv1.MessageBody_Recalled:
		return "[Message recalled]"
	default:
		return "[" + msg.GetBody().GetType().String() + "]"
	}
}

// FormatGroupEvent returns a human-readable description of a group system event.
func FormatGroupEvent(gc *sharedv1.GroupContent) string {
	if gc == nil {
		return "[Group event]"
	}
	switch evt := gc.GetEvent().(type) {
	case *sharedv1.GroupContent_MemberJoined:
		e := evt.MemberJoined
		members := e.GetMembers()
		if len(members) == 0 {
			return "[Group event]"
		}
		label := fmt.Sprintf("%d member(s)", len(members))
		if e.GetInviter() != nil {
			return fmt.Sprintf("%s invited to the group", label)
		}
		return fmt.Sprintf("%s joined the group", label)
	case *sharedv1.GroupContent_MemberLeft:
		m := evt.MemberLeft.GetMember()
		if m != nil {
			return fmt.Sprintf("User %d left the group", m.GetUserId())
		}
		return "A member left the group"
	case *sharedv1.GroupContent_MemberRemoved:
		m := evt.MemberRemoved.GetMember()
		if m != nil {
			return fmt.Sprintf("User %d was removed from the group", m.GetUserId())
		}
		return "A member was removed from the group"
	case *sharedv1.GroupContent_GroupInfoChanged:
		return fmt.Sprintf("Group %s was updated", evt.GroupInfoChanged.GetField())
	default:
		return "[Group event]"
	}
}
