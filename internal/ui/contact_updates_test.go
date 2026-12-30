package ui

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/kerynex/kerynex-cli/internal/store"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

func TestOpenContactDirectoryFollowsSync(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	m := AppModel{ctx: ctx, db: db, page: pageContacts, contacts: NewContactListModel(db)}
	m.contacts.page = contactPagePending
	if err := db.UpsertPendingRequest(ctx, &store.PendingRequest{RequestID: 9, FromUserID: 11, FromNickname: "Sender"}); err != nil {
		t.Fatal(err)
	}
	m.refreshContactUpdate(&sharedv1.SnUpdate{Update: &sharedv1.SnUpdate_FriendRequestReceived{}})
	if len(m.contacts.pendingList.Items()) != 1 || m.statusBar.pendingReqs != 1 || m.contacts.page != contactPagePending {
		t.Fatal("pending view did not update in place")
	}
	if err := db.DeletePendingRequest(ctx, 9); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertContact(ctx, &store.Contact{UserID: 11}); err != nil {
		t.Fatal(err)
	}
	m.refreshContactUpdate(&sharedv1.SnUpdate{Update: &sharedv1.SnUpdate_FriendRequestAccepted{}})
	if len(m.contacts.contactList.Items()) != 1 || len(m.contacts.pendingList.Items()) != 0 || m.statusBar.pendingReqs != 0 {
		t.Fatal("acceptance left the directory stale")
	}
	m.refreshContactUpdate(nil)
}

func TestFriendRequestUpdatesBadgeOutsideContacts(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	m := AppModel{ctx: ctx, db: db, page: pageMain}
	if err := db.UpsertPendingRequest(ctx, &store.PendingRequest{RequestID: 1, FromUserID: 2}); err != nil {
		t.Fatal(err)
	}
	m.refreshContactUpdate(&sharedv1.SnUpdate{Update: &sharedv1.SnUpdate_FriendRequestReceived{}})
	if m.statusBar.pendingReqs != 1 {
		t.Fatal("pending badge not refreshed")
	}
}

func TestGroupExitClearsOpenChatAndRejectsStaleHistory(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(filepath.Join(t.TempDir(), "group.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	group := &store.Conversation{ConversationID: 21, GroupID: 21, ConversationType: store.ConversationTypeGroup}
	if err := db.UpsertConversation(ctx, group); err != nil {
		t.Fatal(err)
	}
	m := AppModel{ctx: ctx, db: db, userID: 12, page: pageGroupInfo, compactShowChat: true, sidebar: NewSidebarModel(db, 12), chat: NewChatModel(db, 12)}
	m.chat.SetConversation(group)
	late := MessagesLoadedMsg{ConversationID: 21, epoch: m.chat.historyEpoch, Messages: []*store.Message{{ConversationID: 21, MessageID: 2}}}
	m.refreshAfterSync()
	if m.chat.ConversationID() != 21 {
		t.Fatal("active chat closed")
	}
	if err := db.DeleteGroup(ctx, 21); err != nil {
		t.Fatal(err)
	}
	m.refreshAfterSync()
	if m.chat.ConversationID() != 0 || m.compactShowChat || !m.sidebar.Focused() || m.page != pageMain {
		t.Fatal("inactive chat still open")
	}
	if err := db.UpsertConversation(ctx, group); err != nil {
		t.Fatal(err)
	}
	m.chat.SetConversation(group)
	m.chat, _ = m.chat.Update(late)
	cached, err := db.GetMessages(ctx, 21, 0, 50)
	if err != nil || len(cached) != 0 || len(m.chat.messages) != 0 {
		t.Fatal("stale history restored", err)
	}
}
