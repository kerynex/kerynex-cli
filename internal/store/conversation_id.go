package store

// MakePrivateConversationID encodes a private conversation ID from two user IDs.
// The encoding is commutative: MakePrivateConversationID(a, b) == MakePrivateConversationID(b, a).
// Layout: int64(max(a,b))<<32 | int64(min(a,b)).
func MakePrivateConversationID(a, b int32) int64 {
	hi, lo := a, b
	if lo > hi {
		hi, lo = lo, hi
	}
	return int64(hi)<<32 | int64(lo)
}

// MakeGroupConversationID encodes a group conversation ID from a group ID.
func MakeGroupConversationID(groupID int32) int64 {
	return int64(groupID)
}

// ParseConversationID decodes a conversation ID into its type and component IDs.
// If the high 32 bits are zero, it is a GROUP conversation (low = groupID).
// If the high 32 bits are non-zero and low 32 bits are non-zero, it is PRIVATE (hi, lo = userIDs).
func ParseConversationID(id int64) (ConversationType, int32, int32) {
	hi := int32(id >> 32)        //nolint:gosec // G115: intentional bit extraction, overflow is expected behavior
	lo := int32(id & 0xFFFFFFFF) //nolint:gosec // G115: intentional bit extraction, overflow is expected behavior
	if hi == 0 {
		return ConversationTypeGroup, lo, 0
	}
	return ConversationTypePrivate, hi, lo
}
