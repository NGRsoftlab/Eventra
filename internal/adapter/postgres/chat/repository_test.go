package chat

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"epsgen/internal/adapter/postgres/pgdb"
	domainchat "epsgen/internal/domain/chat"
)

type plainCipher struct{}

func (plainCipher) Seal(plaintext []byte) ([]byte, error) {
	return plaintext, nil
}

func (plainCipher) Open(sealed []byte) ([]byte, error) {
	return sealed, nil
}

func testRepository(t *testing.T) *Repository {
	t.Helper()
	url := os.Getenv("EPSGEN_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("EPSGEN_TEST_DATABASE_URL is not set")
	}
	db, err := sql.Open("postgres", url)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.PingContext(context.Background()); err != nil {
		t.Fatalf("ping: %v", err)
	}
	source, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "deploy", "postgres", "init", "001_schema.sql"))
	if err != nil {
		t.Fatalf("read schema source: %v", err)
	}
	path := filepath.Join(t.TempDir(), "001_schema.sql")
	if err := os.WriteFile(path, source, 0o644); err != nil {
		t.Fatalf("write schema copy: %v", err)
	}
	t.Setenv("EPSGEN_SCHEMA_FILE", path)
	t.Setenv("EPSGEN_SCHEMA_FORCE_APPLY", "1")
	if err := pgdb.ApplySchema(context.Background(), db); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	return NewRepository(db, plainCipher{})
}

func createChatUser(t *testing.T, repo *Repository, username string) int64 {
	t.Helper()
	ctx := context.Background()
	_, _ = repo.db.ExecContext(ctx, `DELETE FROM app_users WHERE username = $1`, username)
	var id int64
	err := repo.db.QueryRowContext(ctx, `
INSERT INTO app_users (username, password_hash, roles, active)
VALUES ($1, 'x', ARRAY['operator'], true)
RETURNING id
`, username).Scan(&id)
	if err != nil {
		t.Fatalf("create user %s: %v", username, err)
	}
	return id
}

func TestChatMessagesRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	alice := createChatUser(t, repo, "chat-alice")
	bob := createChatUser(t, repo, "chat-bob")
	carol := createChatUser(t, repo, "chat-carol")
	t.Cleanup(func() {
		_, _ = repo.db.ExecContext(ctx, `DELETE FROM app_users WHERE username LIKE 'chat-%'`)
	})

	first, _, err := repo.Insert(ctx, domainchat.Message{SenderID: alice, RecipientID: bob, Body: "привет"}, nil)
	if err != nil {
		t.Fatalf("insert first: %v", err)
	}
	if first.ID == 0 || first.Read() {
		t.Fatalf("unexpected first message: %+v", first)
	}
	if _, _, err := repo.Insert(ctx, domainchat.Message{SenderID: bob, RecipientID: alice, Body: "здоров"}, nil); err != nil {
		t.Fatalf("insert reply: %v", err)
	}
	if _, _, err := repo.Insert(ctx, domainchat.Message{SenderID: alice, RecipientID: bob, Body: "как дела"}, nil); err != nil {
		t.Fatalf("insert third: %v", err)
	}
	if _, _, err := repo.Insert(ctx, domainchat.Message{SenderID: carol, RecipientID: bob, Body: "эй"}, nil); err != nil {
		t.Fatalf("insert from carol: %v", err)
	}

	messages, err := repo.History(ctx, alice, bob, 0, 50)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	if len(messages) != 3 {
		t.Fatalf("expected 3 messages between alice and bob, got %d", len(messages))
	}
	if messages[0].Body != "привет" || messages[2].Body != "как дела" {
		t.Fatalf("messages out of order: %+v", messages)
	}

	conversations, err := repo.Conversations(ctx, bob)
	if err != nil {
		t.Fatalf("list conversations: %v", err)
	}
	if len(conversations) != 2 {
		t.Fatalf("expected 2 conversations for bob, got %d", len(conversations))
	}
	unreadByPartner := map[int64]int{}
	for _, conversation := range conversations {
		unreadByPartner[conversation.PartnerID] = conversation.Unread
	}
	if unreadByPartner[alice] != 2 {
		t.Fatalf("expected 2 unread from alice, got %d", unreadByPartner[alice])
	}
	if unreadByPartner[carol] != 1 {
		t.Fatalf("expected 1 unread from carol, got %d", unreadByPartner[carol])
	}

	affected, readAt, err := repo.MarkRead(ctx, bob, alice)
	if err != nil {
		t.Fatalf("mark read: %v", err)
	}
	if affected != 2 {
		t.Fatalf("expected to mark 2 messages read, got %d", affected)
	}
	if readAt.IsZero() {
		t.Fatalf("mark read should return the read timestamp")
	}

	conversations, err = repo.Conversations(ctx, bob)
	if err != nil {
		t.Fatalf("list conversations after read: %v", err)
	}
	for _, conversation := range conversations {
		if conversation.PartnerID == alice && conversation.Unread != 0 {
			t.Fatalf("alice conversation still unread: %d", conversation.Unread)
		}
	}
}

func TestChatAttachmentsRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	alice := createChatUser(t, repo, "chat-att-alice")
	bob := createChatUser(t, repo, "chat-att-bob")
	t.Cleanup(func() {
		_, _ = repo.db.ExecContext(ctx, `DELETE FROM app_users WHERE username LIKE 'chat-att-%'`)
	})

	pending, err := repo.InsertAttachment(ctx, domainchat.Attachment{
		SenderID: alice, Kind: domainchat.KindImage, MIME: "image/jpeg", Name: "снимок экрана.png",
		Size: 2048, Digest: strings.Repeat("a", 64), Width: 2048, Height: 1024,
		PreviewMIME: "image/jpeg", PreviewSize: 512, PreviewDigest: strings.Repeat("b", 64),
		PreviewWidth: 320, PreviewHeight: 160,
	})
	if err != nil {
		t.Fatalf("insert attachment: %v", err)
	}
	if pending.ID == 0 || !pending.Pending() || pending.Name != "снимок экрана.png" {
		t.Fatalf("unexpected attachment: %+v", pending)
	}

	used, err := repo.UsedBytes(ctx, alice)
	if err != nil {
		t.Fatalf("used bytes: %v", err)
	}
	if used != 2560 {
		t.Fatalf("used bytes = %d, want 2560", used)
	}
	other, err := repo.UsedBytes(ctx, bob)
	if err != nil {
		t.Fatalf("used bytes for bob: %v", err)
	}
	if other != 0 {
		t.Fatalf("bob used bytes = %d, want 0", other)
	}

	message, linked, err := repo.Insert(ctx, domainchat.Message{SenderID: alice, RecipientID: bob, Body: "вот скрин"}, []int64{pending.ID})
	if err != nil {
		t.Fatalf("insert message with attachment: %v", err)
	}
	if len(linked) != 1 || linked[0].MessageID != message.ID || linked[0].RecipientID != bob {
		t.Fatalf("attachment was not linked: %+v", linked)
	}
	if !linked[0].VisibleTo(bob) || linked[0].VisibleTo(0) {
		t.Fatalf("visibility is wrong: %+v", linked[0])
	}
	if _, _, err := repo.Insert(ctx, domainchat.Message{SenderID: alice, RecipientID: bob, Body: "again"}, []int64{pending.ID}); !errors.Is(err, domainchat.ErrAttachmentUsed) {
		t.Fatalf("reused attachment error = %v, want used", err)
	}

	history, err := repo.History(ctx, alice, bob, 0, 50)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(history) != 1 || len(history[0].Attachments) != 1 || history[0].Attachments[0].ID != pending.ID {
		t.Fatalf("history did not carry attachments: %+v", history)
	}

	conversations, err := repo.Conversations(ctx, bob)
	if err != nil {
		t.Fatalf("conversations: %v", err)
	}
	if len(conversations) != 1 || conversations[0].LastAttachment != domainchat.KindImage {
		t.Fatalf("conversation lost the attachment kind: %+v", conversations)
	}

	digests, err := repo.Digests(ctx)
	if err != nil {
		t.Fatalf("digests: %v", err)
	}
	if len(digests) != 2 {
		t.Fatalf("digests = %+v, want the blob and the preview", digests)
	}

	pendingOnly, err := repo.PendingAttachments(ctx, alice, []int64{pending.ID})
	if err != nil {
		t.Fatalf("pending attachments: %v", err)
	}
	if len(pendingOnly) != 0 {
		t.Fatalf("linked attachment is still pending: %+v", pendingOnly)
	}

	removed, err := repo.DeleteConversation(ctx, alice, bob)
	if err != nil {
		t.Fatalf("delete conversation: %v", err)
	}
	if removed != 1 {
		t.Fatalf("deleted messages = %d, want 1", removed)
	}
	if _, err := repo.Attachment(ctx, pending.ID); !errors.Is(err, domainchat.ErrAttachmentNotFound) {
		t.Fatalf("attachment survived the conversation cleanup: %v", err)
	}
}

func TestChatPendingAttachmentsLifecycle(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	alice := createChatUser(t, repo, "chat-pending-alice")
	bob := createChatUser(t, repo, "chat-pending-bob")
	t.Cleanup(func() {
		_, _ = repo.db.ExecContext(ctx, `DELETE FROM app_users WHERE username LIKE 'chat-pending-%'`)
	})

	first, err := repo.InsertAttachment(ctx, domainchat.Attachment{
		SenderID: alice, Kind: domainchat.KindFile, MIME: "text/plain", Name: "one.txt",
		Size: 10, Digest: strings.Repeat("c", 64),
	})
	if err != nil {
		t.Fatalf("insert first: %v", err)
	}
	second, err := repo.InsertAttachment(ctx, domainchat.Attachment{
		SenderID: alice, Kind: domainchat.KindFile, MIME: "text/plain", Name: "two.txt",
		Size: 20, Digest: strings.Repeat("d", 64),
	})
	if err != nil {
		t.Fatalf("insert second: %v", err)
	}
	if _, err := repo.db.ExecContext(ctx, `UPDATE chat_attachments SET created_at = now() - interval '3 hours' WHERE id = $1`, first.ID); err != nil {
		t.Fatalf("age attachment: %v", err)
	}

	pending, err := repo.PendingAttachments(ctx, alice, []int64{first.ID, second.ID})
	if err != nil {
		t.Fatalf("pending attachments: %v", err)
	}
	if len(pending) != 2 {
		t.Fatalf("pending = %+v, want both", pending)
	}
	if items, err := repo.PendingAttachments(ctx, bob, []int64{first.ID}); err != nil || len(items) != 0 {
		t.Fatalf("another user sees pending attachments: %+v %v", items, err)
	}

	removed, err := repo.DeletePendingBefore(ctx, time.Now().UTC().Add(-time.Hour))
	if err != nil {
		t.Fatalf("delete pending: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := repo.Attachment(ctx, first.ID); !errors.Is(err, domainchat.ErrAttachmentNotFound) {
		t.Fatalf("stale attachment survived: %v", err)
	}

	dropped, err := repo.DeletePending(ctx, second.ID, alice)
	if err != nil {
		t.Fatalf("delete pending by id: %v", err)
	}
	if dropped != 1 {
		t.Fatalf("dropped = %d, want 1", dropped)
	}
	if dropped, err := repo.DeletePending(ctx, second.ID, bob); err != nil || dropped != 0 {
		t.Fatalf("another user dropped an attachment: %d %v", dropped, err)
	}
	if _, err := repo.Attachment(ctx, 999999); !errors.Is(err, domainchat.ErrAttachmentNotFound) {
		t.Fatalf("missing attachment error = %v, want not found", err)
	}
}

func TestChatDeleteConversationRemovesBothDirections(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	alice := createChatUser(t, repo, "chat-clear-alice")
	bob := createChatUser(t, repo, "chat-clear-bob")
	carol := createChatUser(t, repo, "chat-clear-carol")
	t.Cleanup(func() {
		_, _ = repo.db.ExecContext(ctx, `DELETE FROM app_users WHERE username LIKE 'chat-clear-%'`)
	})

	for _, message := range []domainchat.Message{
		{SenderID: alice, RecipientID: bob, Body: "привет"},
		{SenderID: bob, RecipientID: alice, Body: "здоров"},
		{SenderID: alice, RecipientID: carol, Body: "не трогай"},
	} {
		if _, _, err := repo.Insert(ctx, message, nil); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}

	deleted, err := repo.DeleteConversation(ctx, bob, alice)
	if err != nil {
		t.Fatalf("delete conversation: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("expected 2 deleted messages, got %d", deleted)
	}

	messages, err := repo.History(ctx, alice, bob, 0, 50)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(messages) != 0 {
		t.Fatalf("expected empty history, got %+v", messages)
	}

	conversations, err := repo.Conversations(ctx, alice)
	if err != nil {
		t.Fatalf("conversations: %v", err)
	}
	if len(conversations) != 1 || conversations[0].PartnerID != carol {
		t.Fatalf("only the carol thread should survive: %+v", conversations)
	}

	repeated, err := repo.DeleteConversation(ctx, alice, bob)
	if err != nil {
		t.Fatalf("repeat delete: %v", err)
	}
	if repeated != 0 {
		t.Fatalf("expected 0 deleted on repeat, got %d", repeated)
	}
}
