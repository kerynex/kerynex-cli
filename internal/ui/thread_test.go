package ui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/kerynex/kerynex-cli/internal/store"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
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
	chat.messages[0].MsgType = int(sharedv1.MessageType_MESSAGE_TYPE_RECALLED)
	for _, draft := range []string{"draft", "/reply 101 /file notes"} {
		if _, ok := enter(draft).(SendMessageMsg); ok || chat.input.Value() != draft {
			t.Fatal("a recalled root must reject the send and retain the draft")
		}
	}
	if enter("/reply 102 continue").(SendMessageMsg).ReplyTo != 102 {
		t.Fatal("visible replies must stay usable after root recall")
	}
	enter("/back")
	if chat.threadRoot != 0 || len(chat.messages) != 4 {
		t.Fatal("main history not restored")
	}
}

func TestThreadPagingAfterWrappedInput(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "thread.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app := AppModel{page: pageMain, db: db, ctx: t.Context(), sidebar: NewSidebarModel(db, 1), chat: NewChatModel(db, 1)}
	app.sidebar.SetFocused(true)
	for _, width := range []int{136, 72} {
		next, _ := app.Update(tea.WindowSizeMsg{Width: width, Height: 38})
		app = next.(AppModel)
		chat := &app.chat
		want := ChatContentHeight(ContentHeight(38), 1)
		if width == 72 {
			want += 2
		}
		chat.input.SetValue("/reply 3 /file " + strings.Repeat("x", 150))
		chat.adjustInputHeight()
		if chat.viewport.Height >= want || chat.viewport.Height <= 1 {
			t.Fatalf("wrapped input height = %d", chat.viewport.Height)
		}
		chat.input.Reset()
		chat.adjustInputHeight()
		if chat.viewport.Height != want || chat.width != ChatWidth(width) {
			t.Fatalf("chat width %d, viewport height %d, want %d x %d", chat.width, chat.viewport.Height, ChatWidth(width), want)
		}
	}
}
