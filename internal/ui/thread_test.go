package ui

import (
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/kerynex/kerynex-cli/internal/store"
)

func TestThreadNavigation(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "thread.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	chat := NewChatModel(db, 1)
	chat.SetConversation(&store.Conversation{ConversationID: 42, LastMessageID: 300, LastReadMessageID: 100})
	chat.SetFocused(true)
	root := &store.Message{ConversationID: 42, MessageID: 101, SenderID: 2, Content: "root"}
	child := &store.Message{ConversationID: 42, MessageID: 102, ThreadRootID: 101, ReplyToMsgID: 101, SenderID: 2, Content: "first"}
	nested := &store.Message{ConversationID: 42, MessageID: 104, ThreadRootID: 101, ReplyToMsgID: 102, SenderID: 2, Content: "second"}
	unrelated := &store.Message{ConversationID: 42, MessageID: 103, SenderID: 2, Content: "unrelated"}
	history := []*store.Message{root, child, unrelated, nested}
	chat, _ = chat.Update(MessagesLoadedMsg{ConversationID: 42, epoch: chat.historyEpoch, Messages: history})
	app := AppModel{chat: chat, userID: 1, db: db, ctx: t.Context()}
	if app.markCurrentChatRead() == nil || app.lastMarkedMsgID != 300 {
		t.Fatal("opening must read the snapshot even with partial history")
	}
	enter := func(s string) tea.Msg {
		chat.input.SetValue(s)
		var cmd tea.Cmd
		chat, cmd = chat.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if cmd == nil {
			return nil
		}
		return cmd()
	}
	old := chat.historyEpoch
	if req := enter("/thread 104").(LoadHistoryMsg); req.Root != 101 {
		t.Fatal("wrong root")
	}
	chat, _ = chat.Update(MessagesLoadedMsg{ConversationID: 42, epoch: old, Messages: history})
	if len(chat.messages) != 0 {
		t.Fatal("stale page")
	}
	chat, _ = chat.Update(MessagesLoadedMsg{ConversationID: 42, epoch: chat.historyEpoch, Messages: history})
	chat.ReloadMessages()
	if len(chat.messages) != 3 || chat.messages[2].ReplyToMsgID != 102 {
		t.Fatal("invalid thread")
	}
	app.chat = chat
	if app.markCurrentChatRead() != nil {
		t.Fatal("thread query advanced read position")
	}
	if enter("/reply 102 /file notes").(SendMessageMsg).ReplyTo != 102 || enter("text").(SendMessageMsg).ReplyTo != 101 {
		t.Fatal("reply parent")
	}
	if _, ok := enter("/reply 103 stray").(SendMessageMsg); ok {
		t.Fatal("unrelated parent")
	}
	enter("/back")
	if chat.threadRoot != 0 || len(chat.messages) != 4 {
		t.Fatal("main history not restored")
	}
}
