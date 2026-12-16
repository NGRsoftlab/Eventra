package chat

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"testing"
	"time"

	"epsgen/internal/attachmentstore"
	"epsgen/internal/domain"
	domainchat "epsgen/internal/domain/chat"
	"epsgen/internal/domain/identity"
	"epsgen/internal/secrets"
)

type fakeRepo struct {
	ready            error
	messages         []domainchat.Message
	attachments      []domainchat.Attachment
	nextID           int64
	nextAttachmentID int64
	readCall         [2]int64
	affected         int64
	readAt           time.Time
	deleteCall       [2]int64
	deleted          int64
	deleteError      error
}

func (f *fakeRepo) Ready() error {
	return f.ready
}

func (f *fakeRepo) Insert(_ context.Context, message domainchat.Message, attachmentIDs []int64) (domainchat.Message, []domainchat.Attachment, error) {
	f.nextID++
	message.ID = f.nextID
	message.CreatedAt = time.Unix(0, 0).UTC()
	linked := []domainchat.Attachment{}
	for index := range f.attachments {
		item := &f.attachments[index]
		if item.MessageID != 0 || item.SenderID != message.SenderID {
			continue
		}
		for _, id := range attachmentIDs {
			if id != item.ID {
				continue
			}
			item.MessageID = message.ID
			item.RecipientID = message.RecipientID
			linked = append(linked, *item)
		}
	}
	if len(linked) != len(attachmentIDs) {
		return domainchat.Message{}, nil, domainchat.ErrAttachmentUsed
	}
	message.Attachments = linked
	f.messages = append(f.messages, message)
	return message, linked, nil
}

func (f *fakeRepo) InsertAttachment(_ context.Context, item domainchat.Attachment) (domainchat.Attachment, error) {
	f.nextAttachmentID++
	item.ID = f.nextAttachmentID
	item.CreatedAt = time.Unix(0, 0).UTC()
	f.attachments = append(f.attachments, item)
	return item, nil
}

func (f *fakeRepo) Attachment(_ context.Context, id int64) (domainchat.Attachment, error) {
	for _, item := range f.attachments {
		if item.ID == id {
			return item, nil
		}
	}
	return domainchat.Attachment{}, domainchat.ErrAttachmentNotFound
}

func (f *fakeRepo) PendingAttachments(_ context.Context, senderID int64, ids []int64) ([]domainchat.Attachment, error) {
	items := []domainchat.Attachment{}
	for _, item := range f.attachments {
		if item.SenderID != senderID || item.MessageID != 0 {
			continue
		}
		for _, id := range ids {
			if id == item.ID {
				items = append(items, item)
			}
		}
	}
	return items, nil
}

func (f *fakeRepo) DeletePending(_ context.Context, id int64, senderID int64) (int64, error) {
	for index, item := range f.attachments {
		if item.ID != id || item.SenderID != senderID || item.MessageID != 0 {
			continue
		}
		f.attachments = append(f.attachments[:index], f.attachments[index+1:]...)
		return 1, nil
	}
	return 0, nil
}

func (f *fakeRepo) UsedBytes(_ context.Context, senderID int64) (int64, error) {
	var used int64
	for _, item := range f.attachments {
		if item.SenderID == senderID {
			used += item.Bytes()
		}
	}
	return used, nil
}

func (f *fakeRepo) DeletePendingBefore(_ context.Context, before time.Time) (int64, error) {
	kept := f.attachments[:0]
	var removed int64
	for _, item := range f.attachments {
		if item.MessageID == 0 && item.CreatedAt.Before(before) {
			removed++
			continue
		}
		kept = append(kept, item)
	}
	f.attachments = kept
	return removed, nil
}

func (f *fakeRepo) Digests(context.Context) ([]string, error) {
	digests := []string{}
	for _, item := range f.attachments {
		digests = append(digests, item.Digest)
		if item.PreviewDigest != "" {
			digests = append(digests, item.PreviewDigest)
		}
	}
	return digests, nil
}

func (f *fakeRepo) History(context.Context, int64, int64, int64, int) ([]domainchat.Message, error) {
	return f.messages, nil
}

func (f *fakeRepo) Conversations(context.Context, int64) ([]domainchat.Conversation, error) {
	return []domainchat.Conversation{{PartnerID: 2, LastBody: "hi"}}, nil
}

func (f *fakeRepo) MarkRead(_ context.Context, readerID int64, partnerID int64) (int64, time.Time, error) {
	f.readCall = [2]int64{readerID, partnerID}
	if f.affected == 0 {
		return 0, time.Time{}, nil
	}
	return f.affected, f.readAt, nil
}

func (f *fakeRepo) DeleteConversation(_ context.Context, userID int64, partnerID int64) (int64, error) {
	f.deleteCall = [2]int64{userID, partnerID}
	if f.deleteError != nil {
		return 0, f.deleteError
	}
	f.messages = nil
	return f.deleted, nil
}

type fakeDirectory struct {
	users []identity.User
}

func (f fakeDirectory) List(context.Context) ([]identity.User, error) {
	return f.users, nil
}

func (f fakeDirectory) ByID(_ context.Context, id int64) (identity.User, error) {
	for _, user := range f.users {
		if user.ID == id {
			return user, nil
		}
	}
	return identity.User{}, domain.ErrNotFound
}

type fakePresence map[int64]bool

func (f fakePresence) Online(userID int64) bool {
	return f[userID]
}

type fakeNotifier struct {
	messages map[int64]int
	reads    []domainchat.ReadEvent
	cleared  map[int64]domainchat.ClearedEvent
}

func newFakeNotifier() *fakeNotifier {
	return &fakeNotifier{messages: map[int64]int{}, cleared: map[int64]domainchat.ClearedEvent{}}
}

func (f *fakeNotifier) Message(userID int64, _ domainchat.MessageEvent) int {
	f.messages[userID]++
	return f.messages[userID]
}

func (f *fakeNotifier) Read(_ int64, event domainchat.ReadEvent) {
	f.reads = append(f.reads, event)
}

func (f *fakeNotifier) Cleared(userID int64, event domainchat.ClearedEvent) {
	f.cleared[userID] = event
}

func newService(t *testing.T) (*Service, *fakeRepo, *fakeNotifier) {
	service, repo, notifier, _ := newServiceWithStore(t)
	return service, repo, notifier
}

func newServiceWithStore(t *testing.T) (*Service, *fakeRepo, *fakeNotifier, *attachmentstore.Store) {
	t.Helper()
	repo := &fakeRepo{}
	notifier := newFakeNotifier()
	directory := fakeDirectory{users: []identity.User{
		{ID: 1, Username: "alice", Active: true},
		{ID: 2, Username: "bob", Active: true},
		{ID: 3, Username: "carol", Active: false},
	}}
	presence := fakePresence{2: true}
	store := newTestStore(t)
	service := New(repo, directory, presence, notifier, store, Options{Limits: domainchat.DefaultLimits()})
	return service, repo, notifier, store
}

func newTestStore(t *testing.T) *attachmentstore.Store {
	t.Helper()
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		t.Fatalf("read key: %v", err)
	}
	keyring, err := secrets.NewForTesting(key)
	if err != nil {
		t.Fatalf("new keyring: %v", err)
	}
	store, err := attachmentstore.New(t.TempDir(), keyring)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	return store
}

func callerContext(id int64, username string) context.Context {
	return identity.WithActor(context.Background(), identity.Actor{
		User: identity.User{ID: id, Username: username, Active: true},
	})
}

func TestParticipantsSkipsCallerAndInactive(t *testing.T) {
	service, _, _ := newService(t)

	participants, err := service.Participants(callerContext(1, "alice"))
	if err != nil {
		t.Fatalf("participants: %v", err)
	}
	if len(participants) != 1 || participants[0].ID != 2 || !participants[0].Online {
		t.Fatalf("unexpected participants: %+v", participants)
	}
}

func TestParticipantsRequiresCaller(t *testing.T) {
	service, _, _ := newService(t)

	if _, err := service.Participants(context.Background()); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected unauthorized, got %v", err)
	}
}

func TestConversationsReportEncryptionOutage(t *testing.T) {
	service, repo, _ := newService(t)
	repo.ready = domainchat.ErrEncryptionUnavailable

	_, err := service.Conversations(callerContext(1, "alice"))
	if !errors.Is(err, domainchat.ErrEncryptionUnavailable) {
		t.Fatalf("expected encryption error, got %v", err)
	}
	if domain.KindOf(err) != domain.KindUnavailable {
		t.Fatalf("expected unavailable kind, got %s", domain.KindOf(err))
	}
}

func TestSendRejectsSelfAndEmptyBody(t *testing.T) {
	service, _, _ := newService(t)
	ctx := callerContext(1, "alice")

	if _, _, err := service.Send(ctx, 1, "hi", nil); !errors.Is(err, domainchat.ErrSelfMessage) {
		t.Fatalf("expected self message error, got %v", err)
	}
	if _, _, err := service.Send(ctx, 2, "   ", nil); !errors.Is(err, domainchat.ErrEmptyBody) {
		t.Fatalf("expected empty body error, got %v", err)
	}
}

func TestSendUnknownRecipient(t *testing.T) {
	service, _, _ := newService(t)

	if _, _, err := service.Send(callerContext(1, "alice"), 42, "hi", nil); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestSendStoresAndNotifies(t *testing.T) {
	service, repo, notifier := newService(t)

	message, delivered, err := service.Send(callerContext(1, "alice"), 2, "  привет  ", nil)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if message.Body != "привет" {
		t.Fatalf("body not trimmed: %q", message.Body)
	}
	if delivered != 1 {
		t.Fatalf("expected 1 delivery, got %d", delivered)
	}
	if len(repo.messages) != 1 || repo.messages[0].RecipientID != 2 {
		t.Fatalf("unexpected stored messages: %+v", repo.messages)
	}
	if notifier.messages[2] != 1 || notifier.messages[1] != 1 {
		t.Fatalf("both sides should be notified: %+v", notifier.messages)
	}
}

func TestSendTruncatesLongBody(t *testing.T) {
	service, _, _ := newService(t)
	long := make([]rune, domainchat.MaxMessageLen+10)
	for i := range long {
		long[i] = 'x'
	}

	message, _, err := service.Send(callerContext(1, "alice"), 2, string(long), nil)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if len([]rune(message.Body)) != domainchat.MaxMessageLen {
		t.Fatalf("expected body truncated to %d runes, got %d", domainchat.MaxMessageLen, len([]rune(message.Body)))
	}
}

func TestHistoryMarksConversationRead(t *testing.T) {
	service, repo, notifier := newService(t)
	repo.affected = 2
	repo.readAt = time.Unix(1700000000, 0).UTC()

	if _, err := service.History(callerContext(1, "alice"), 2, 0, 50); err != nil {
		t.Fatalf("history: %v", err)
	}
	if repo.readCall != [2]int64{1, 2} {
		t.Fatalf("unexpected mark read call: %+v", repo.readCall)
	}
	if len(notifier.reads) != 1 || notifier.reads[0].ReaderID != 1 {
		t.Fatalf("author should be notified about read: %+v", notifier.reads)
	}
	if !notifier.reads[0].ReadAt.Equal(repo.readAt) {
		t.Fatalf("read notification should carry the read timestamp: %+v", notifier.reads[0])
	}
}

func TestHistoryRequiresPartner(t *testing.T) {
	service, _, _ := newService(t)

	if _, err := service.History(callerContext(1, "alice"), 0, 0, 0); !errors.Is(err, domainchat.ErrPartnerRequired) {
		t.Fatalf("expected partner required, got %v", err)
	}
}

func TestMarkReadSkipsNotificationWhenNothingChanged(t *testing.T) {
	service, repo, notifier := newService(t)
	repo.affected = 0

	if err := service.MarkRead(callerContext(1, "alice"), 2); err != nil {
		t.Fatalf("mark read: %v", err)
	}
	if len(notifier.reads) != 0 {
		t.Fatalf("no read notification expected: %+v", notifier.reads)
	}
}

func TestConversationsEnrichPartnerData(t *testing.T) {
	service, _, _ := newService(t)

	conversations, err := service.Conversations(callerContext(1, "alice"))
	if err != nil {
		t.Fatalf("conversations: %v", err)
	}
	if len(conversations) != 1 {
		t.Fatalf("unexpected conversations: %+v", conversations)
	}
	if conversations[0].PartnerName != "bob" || !conversations[0].PartnerOnline {
		t.Fatalf("partner data not enriched: %+v", conversations[0])
	}
}

func TestClearDeletesConversationAndNotifiesBoth(t *testing.T) {
	service, repo, notifier := newService(t)
	repo.deleted = 4

	deleted, err := service.Clear(callerContext(1, "alice"), 2)
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	if deleted != 4 {
		t.Fatalf("unexpected deleted count %d", deleted)
	}
	if repo.deleteCall != [2]int64{1, 2} {
		t.Fatalf("unexpected delete call: %+v", repo.deleteCall)
	}
	if notifier.cleared[1].PartnerID != 2 || notifier.cleared[2].PartnerID != 1 {
		t.Fatalf("both sides should be notified: %+v", notifier.cleared)
	}
	if notifier.cleared[2].Deleted != 4 {
		t.Fatalf("event should carry deleted count: %+v", notifier.cleared[2])
	}
}

func TestClearRejectsMissingAndSelfPartner(t *testing.T) {
	service, _, _ := newService(t)
	ctx := callerContext(1, "alice")

	if _, err := service.Clear(ctx, 0); !errors.Is(err, domainchat.ErrPartnerRequired) {
		t.Fatalf("expected partner required, got %v", err)
	}
	if _, err := service.Clear(ctx, 1); !errors.Is(err, domainchat.ErrSelfMessage) {
		t.Fatalf("expected self message error, got %v", err)
	}
	if _, err := service.Clear(ctx, 42); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestClearReportsEncryptionOutage(t *testing.T) {
	service, repo, notifier := newService(t)
	repo.ready = domainchat.ErrEncryptionUnavailable

	if _, err := service.Clear(callerContext(1, "alice"), 2); !errors.Is(err, domainchat.ErrEncryptionUnavailable) {
		t.Fatalf("expected encryption error, got %v", err)
	}
	if len(notifier.cleared) != 0 {
		t.Fatalf("no notification expected: %+v", notifier.cleared)
	}
}
