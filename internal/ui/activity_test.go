package ui

import (
	"testing"
	"time"

	api "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	shared "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

func TestReceiptEvidence(t *testing.T) {
	for _, tc := range []struct {
		group, delivered bool
		read             int32
		want             string
	}{
		{false, false, 0, ""}, {false, true, 0, " ✓"}, {false, false, 1, " ✓✓"}, {false, true, 1, " ✓✓"}, {true, false, 9, " · 9 read"},
	} {
		if got := receiptText(tc.group, &api.MessageReceipt{Delivered: tc.delivered, ReadCount: tc.read}); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}
func TestTypingEventOrdering(t *testing.T) {
	m := AppModel{}
	m.chat.conversationID = 3
	now := time.Now()
	send := func(chat, root, rev, expiry int64) string {
		e := &shared.TypingEvent{ConversationId: chat, ThreadRootId: root, UserId: 2, Name: "A", Revision: now.UnixMicro() + rev, ExpiresAt: expiry}
		next, _ := m.Update(wsUpdateMsg{update: &api.Update{Update: &api.Update_NonSnUpdate{NonSnUpdate: &shared.NonSnUpdate{Update: &shared.NonSnUpdate_Typing{Typing: e}}}}})
		m = next.(AppModel)
		return m.chat.typingLabel
	}
	end := now.Add(6 * time.Second).UnixMilli()
	if send(4, 0, 1, end) != "" || send(3, 2, 2, end) != "" || send(3, 0, 3, end) == "" {
		t.Fatal("incorrect scope")
	}
	if m.withTyping(now.Add(7*time.Second)).chat.typingLabel != "" {
		t.Fatal("lost stop did not expire")
	}
	if send(3, 0, 5, 0) != "" || send(3, 0, 4, end) != "" {
		t.Fatal("stale event restored typing")
	}
}
