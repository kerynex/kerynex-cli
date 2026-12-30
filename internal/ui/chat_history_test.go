package ui

import (
	"path/filepath"
	"testing"

	"github.com/kerynex/kerynex-cli/internal/store"
)

func TestHistoryRefreshesPartialCacheInOrder(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "messages.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	row := func(id int64) *store.Message {
		return &store.Message{ConversationID: 7, MessageID: id, MsgType: 1, Content: "test"}
	}
	if err := db.InsertMessage(t.Context(), row(2)); err != nil {
		t.Fatal(err)
	}
	chat := NewChatModel(db, 1)
	cmd := chat.SetConversation(&store.Conversation{ConversationID: 7, LastMessageID: 3})
	if cmd == nil || cmd().(LoadHistoryMsg).BeforeMsgID != 0 {
		t.Fatal("missing latest page")
	}
	chat, _ = chat.Update(MessagesLoadedMsg{ConversationID: 7, epoch: chat.historyEpoch, Messages: []*store.Message{row(3), row(2), row(1)}})
	if len(chat.messages) != 3 || chat.messages[0].MessageID != 1 || chat.messages[2].MessageID != 3 {
		t.Fatal("history is out of order or duplicated")
	}
}
