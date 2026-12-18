package notification

import (
	"context"
	"encoding/json"
	"testing"

	domainnotification "epsgen/internal/domain/notification"
)

type fakeRepo struct {
	created []domainnotification.Notification
}

func (r *fakeRepo) CreateForAdmins(_ context.Context, item domainnotification.Notification) ([]domainnotification.Notification, error) {
	r.created = append(r.created, item)
	return []domainnotification.Notification{{ID: 1, RecipientID: 10, Type: item.Type, Message: item.Message}}, nil
}
func (r *fakeRepo) List(context.Context, int64, int) ([]domainnotification.Notification, error) {
	return []domainnotification.Notification{}, nil
}
func (r *fakeRepo) Unread(context.Context, int64) (int, error) { return 0, nil }
func (r *fakeRepo) MarkRead(context.Context, int64, int64) (domainnotification.Notification, error) {
	return domainnotification.Notification{}, nil
}

type fakeHub struct {
	userID  int64
	payload []byte
}

func (h *fakeHub) Send(userID int64, payload []byte) int {
	h.userID = userID
	h.payload = payload
	return 1
}

func TestNotifyAdminsPersistsAndBroadcasts(t *testing.T) {
	repo := &fakeRepo{}
	hub := &fakeHub{}
	service := New(repo, hub)
	err := service.NotifyAdmins(context.Background(), domainnotification.Notification{
		Type: domainnotification.TypeUpdateAvailable, Title: "Update", Message: "Eventra 1.0.2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(repo.created) != 1 || hub.userID != 10 {
		t.Fatalf("created = %d, recipient = %d", len(repo.created), hub.userID)
	}
	var delivered domainnotification.Notification
	if err := json.Unmarshal(hub.payload, &delivered); err != nil {
		t.Fatal(err)
	}
	if delivered.ID != 1 || delivered.Type != domainnotification.TypeUpdateAvailable {
		t.Fatalf("delivered = %+v", delivered)
	}
}
