package notification

import (
	"context"
	"testing"

	"epsgen/internal/adapter/postgres/pgtest"
	domainnotification "epsgen/internal/domain/notification"
)

func TestNotificationLifecycleAndReleaseDeduplication(t *testing.T) {
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "user_notifications")
	repo := NewRepository(db)
	ctx := context.Background()
	adminID := pgtest.User(t, db, "notification-admin")
	operatorID := pgtest.User(t, db, "notification-operator")
	if _, err := db.ExecContext(ctx, `UPDATE app_users SET roles = ARRAY['admin'] WHERE id = $1`, adminID); err != nil {
		t.Fatal(err)
	}
	item := domainnotification.Notification{
		Type: domainnotification.TypeUpdateAvailable, Title: "Update", Message: "Version 1.0.2",
		Data: map[string]any{"version": "1.0.2"},
	}
	created, err := repo.CreateForAdmins(ctx, item)
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 2 {
		t.Fatalf("created = %+v", created)
	}
	var notificationID int64
	for _, createdItem := range created {
		if createdItem.RecipientID == adminID {
			notificationID = createdItem.ID
		}
		if createdItem.RecipientID == operatorID {
			t.Fatal("operator received an admin notification")
		}
	}
	if notificationID == 0 {
		t.Fatalf("new admin did not receive a notification: %+v", created)
	}
	duplicate, err := repo.CreateForAdmins(ctx, item)
	if err != nil {
		t.Fatal(err)
	}
	if len(duplicate) != 0 {
		t.Fatal("duplicate release notification was inserted")
	}
	list, err := repo.List(ctx, adminID, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, err = %v", list, err)
	}
	unread, err := repo.Unread(ctx, adminID)
	if err != nil || unread != 1 {
		t.Fatalf("unread = %d, err = %v", unread, err)
	}
	read, err := repo.MarkRead(ctx, adminID, notificationID)
	if err != nil || read.ReadAt == nil {
		t.Fatalf("read = %+v, err = %v", read, err)
	}
	otherList, err := repo.List(ctx, operatorID, 10)
	if err != nil || len(otherList) != 0 {
		t.Fatalf("operator list = %+v, err = %v", otherList, err)
	}
}
