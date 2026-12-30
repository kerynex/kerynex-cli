package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestGroupConversationRecovery(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	const id = 21
	for _, mid := range []int64{18, 17} {
		if err = db.InsertMessage(ctx, &Message{ConversationID: id, MessageID: mid, CreatedAt: mid + 100}); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.EnsureGroupConversation(ctx, id); err != nil {
		t.Fatal(err)
	}
	conv, err := db.GetConversation(ctx, id)
	if err != nil || conv.GroupID != id || conv.ConversationType != ConversationTypeGroup || conv.LastMessageID != 18 || conv.LastMessageTime != 118 {
		t.Fatal("group not recovered", err)
	}
	conv.Draft = "draft"
	conv.LastReadMessageID = 17
	if err = db.UpsertConversation(ctx, conv); err != nil {
		t.Fatal(err)
	}
	if err = db.EnsureGroupConversation(ctx, id); err != nil {
		t.Fatal(err)
	}
	after, err := db.GetConversation(ctx, id)
	if err != nil || after.Draft != "draft" || after.LastReadMessageID != 17 {
		t.Fatal("existing state overwritten", err)
	}
}

func TestDeleteGroupPurgesOnlyDepartedConversations(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "groups.db")
	db, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	for id, status := range map[int32]GroupLocalStatus{10: GroupStatusNormal, 11: GroupStatusDissolved, 12: GroupStatusKicked} {
		if err = db.UpsertGroupCache(ctx, &GroupCache{GroupID: id, Status: status}); err != nil {
			t.Fatal(err)
		}
		if err = db.InsertMessage(ctx, &Message{ConversationID: int64(id), MessageID: 3}); err != nil {
			t.Fatal(err)
		}
		if err = db.EnsureGroupConversation(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int32{11, 12} {
		if err = db.DeleteGroup(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if closeErr := db.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	convs, err := db.ListConversations(ctx)
	if err != nil || len(convs) != 1 || convs[0].ConversationID != 10 {
		t.Fatal("unexpected retained conversations", err)
	}
	for _, id := range []int64{11, 12} {
		rows, err := db.GetMessages(ctx, id, 0, 1)
		if err != nil || len(rows) > 0 {
			t.Fatal("group messages retained", err)
		}
	}
}
