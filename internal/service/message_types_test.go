package service

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kerynex/kerynex-cli/internal/store"
	s "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
	"google.golang.org/protobuf/proto"
)

func TestMediaHistory(t *testing.T) {
	for ext, want := range map[string]int{"PNG": 2, "m4a": 3, "mp4": 4} {
		f := &s.MediaFileInfo{FileId: "sample", ContentType: detectContentType("file." + ext), Size: 100, DurationMs: 800}
		b := mediaBody(f)
		row, err := StoredMessage(&s.MessageEnvelope{Body: b, ReplyTo: &s.ReplyContext{MessageId: 42}})
		if err != nil || row.MsgType != want || row.ReplyToMsgID != 42 || !strings.Contains(row.Content, "/download sample") {
			t.Fatal(ext, err, row)
		}
		var decoded s.MessageBody
		if proto.Unmarshal(row.Body, &decoded) != nil || !proto.Equal(&decoded, b) {
			t.Fatal("body lost", ext)
		}
	}
}

func TestStreamFragments(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "stream.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	engine := NewSyncEngine(nil, db)
	ctx := t.Context()
	if err := db.EnsureGroupConversation(ctx, 10); err != nil {
		t.Fatal(err)
	}
	push := func(phase s.StreamPhase, seq int32, delta, text, want string) {
		t.Helper()
		stream := &s.StreamContent{Phase: phase, Seq: seq, Delta: delta, AccumulatedText: text}
		env := &s.MessageEnvelope{ConversationId: 10, MessageId: 1, SenderId: 7, CreatedAt: 1, Body: &s.MessageBody{Type: s.MessageType_MESSAGE_TYPE_STREAM, Content: &s.MessageBody_Stream{Stream: stream}}}
		if err := engine.handleStreamingMessage(ctx, env); err != nil {
			t.Fatal(err)
		}
		rows, err := db.GetMessages(ctx, 10, 0, 2)
		if err != nil || len(rows) != 1 || rows[0].Content != want {
			t.Fatalf("unexpected stream at %d/%d: %v", phase, seq, err)
		}
	}
	push(1, 0, "", "", "")
	push(2, 1, "a", "", "a")
	push(2, 2, "b", "", "ab")
	push(2, 2, "b", "", "ab")
	push(3, 0, "", "abc", "abc")
	push(2, 3, "x", "", "abc")
}
