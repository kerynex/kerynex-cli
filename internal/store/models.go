package store

import sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"

// ConversationType aligns with sharedv1.ConversationType enum.
type ConversationType int

const (
	ConversationTypeUnspecified ConversationType = 0
	ConversationTypePrivate     ConversationType = 1
	ConversationTypeGroup       ConversationType = 2
)

// SendState represents the local message send lifecycle.
type SendState int

const (
	SendStateSending SendState = 0
	SendStateSent    SendState = 1
	SendStateFailed  SendState = 2
)

// GroupLocalStatus extends proto GroupStatus with local-only states.
// Proto values: NORMAL=1, DISSOLVED=2.
// Local extension: KICKED=100 (avoids proto enum collision).
type GroupLocalStatus int

const (
	GroupStatusNormal    GroupLocalStatus = 1
	GroupStatusDissolved GroupLocalStatus = 2
	GroupStatusKicked    GroupLocalStatus = 100
)

// Conversation aligns with sharedv1.ConversationInfo and the local conversations table.
// Proto uses a single PeerId field; locally we split into PeerUserID / GroupID for queries.
type Conversation struct {
	ConversationID    int64
	ConversationType  ConversationType
	PeerUserID        int32 // PRIVATE: peer user_id; GROUP: 0
	GroupID           int32 // GROUP: group_id; PRIVATE: 0
	LastMessageTime   int64 // Unix ms
	LastMessageID     int64
	LastReadMessageID int64
	IsMuted           bool
	Draft             string // local-only field
}

// UnreadCount returns the approximate unread message count.
// Calculated as last_message_id - last_read_message_id.
// Deleted messages still occupy ID slots, so the result may overcount by 0-1.
func (c *Conversation) UnreadCount() int64 {
	if c.LastMessageID <= c.LastReadMessageID {
		return 0
	}
	return c.LastMessageID - c.LastReadMessageID
}

// Message aligns with sharedv1.MessageEnvelope and the local messages table.
type Message struct {
	ConversationID  int64
	MessageID       int64
	SenderID        int32
	MsgType         int    // sharedv1.MessageType enum value
	Content         string // extracted text for search
	Body            []byte // proto-serialized sharedv1.MessageBody
	ThreadRootID    int64
	ReplyToMsgID    int64  // 0 = no reply
	ReplyContext    []byte // proto-serialized sharedv1.ReplyContext
	EditedAt        int64  // 0 = not edited
	Edited          bool
	CreatedAt       int64 // Unix ms
	SendState       SendState
	ClientMessageID int64 // idempotency key
}

// MyProfile aligns with apiv1.User (GetProfileResponse.profile) and the local my_profile table.
type MyProfile struct {
	UserID            int32
	Username          string
	Phone             string
	Email             string
	Nickname          string
	AvatarURL         string
	Signature         string
	HasPassword       bool
	CanChangeUsername bool
	CreatedAt         int64 // Unix ms
}

// Contact aligns with the local contacts table.
// Display info is fetched from users_cache; contacts only stores the relationship.
type Contact struct {
	UserID      int32
	Alias       string
	AccountType int   // sharedv1.AccountType: USER=1, AGENT=2
	AddedAt     int64 // Unix ms
}

// UserCache aligns with sharedv1.UserInfo and the local users_cache table.
type UserCache struct {
	UserID      int32
	Username    string
	Nickname    string
	AvatarURL   string
	Signature   string
	AccountType int   // sharedv1.AccountType: USER=1, AGENT=2
	UpdatedAt   int64 // local cache update time
}

// GroupCache aligns with sharedv1.GroupInfo and the local groups_cache table.
// No member_count field (confirmed decision #8).
type GroupCache struct {
	GroupID     int32
	Name        string
	AvatarURL   string
	Description string
	OwnerID     int32
	Status      GroupLocalStatus
	UpdatedAt   int64 // local cache update time
}

// AgentCache aligns with the local agents_cache table.
type AgentCache struct {
	AgentUserID int32
	Description string
	Commands    string // JSON-serialized agent commands
	CreatorID   int32
	Status      int   // sharedv1.AgentStatus: ACTIVE=1, DELETED=2
	CreatedAt   int64 // Unix ms
	UpdatedAt   int64 // Unix ms
}

// GroupMemberCache aligns with the local group_members_cache table.
// Composite primary key: (GroupID, UserID).
type GroupMemberCache struct {
	GroupID  int32
	UserID   int32
	Role     int   // sharedv1.GroupMemberRole: MEMBER=1, ADMIN=2, OWNER=3
	JoinedAt int64 // Unix ms
	CachedAt int64 // local cache time
}

// IncompleteStream tracks in-progress streaming messages for disconnect recovery.
type IncompleteStream struct {
	ConversationID int64
	MessageID      int64
	StartedAt      int64 // Unix ms, when the stream START phase was received
}

// Group represents a joined group in the local groups table.
type Group struct {
	GroupID        int32
	ConversationID int64 // = int64(group_id)
	JoinedAt       int64
}

// PendingRequest aligns with the local pending_friend_requests table.
// FromNickname and FromAvatarURL come from Update.users or ListPendingRequestsResponse.users.
type PendingRequest struct {
	RequestID     int64
	FromUserID    int32
	FromNickname  string
	FromAvatarURL string
	Message       string
	CreatedAt     int64 // Unix ms
}

// FromConversationInfo converts a proto ConversationInfo to a local Conversation.
// Proto uses a single PeerId field; locally we split into PeerUserID / GroupID.
func FromConversationInfo(info *sharedv1.ConversationInfo) *Conversation {
	conv := &Conversation{
		ConversationID:    info.GetConversationId(),
		ConversationType:  ConversationType(info.GetType()),
		LastMessageTime:   info.GetLastMessageTime(),
		LastMessageID:     info.GetLastMessageId(),
		LastReadMessageID: info.GetLastReadMessageId(),
		IsMuted:           info.GetIsMuted(),
	}
	switch conv.ConversationType {
	case ConversationTypePrivate:
		conv.PeerUserID = info.GetPeerId()
	case ConversationTypeGroup:
		conv.GroupID = info.GetPeerId()
	case ConversationTypeUnspecified:
		// No peer assignment for unspecified type.
	}
	return conv
}
