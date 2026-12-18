package notification

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"epsgen/internal/domain"
	domainnotification "epsgen/internal/domain/notification"
)

type Service struct {
	repo domainnotification.Repository
	hub  domainnotification.Broadcaster
}

func New(repo domainnotification.Repository, hub domainnotification.Broadcaster) *Service {
	return &Service{repo: repo, hub: hub}
}

func (s *Service) NotifyAdmins(ctx context.Context, item domainnotification.Notification) error {
	item.Type = strings.TrimSpace(item.Type)
	item.Title = strings.TrimSpace(item.Title)
	item.Message = strings.TrimSpace(item.Message)
	if item.Type == "" || item.Title == "" || item.Message == "" {
		return domain.Invalid("notification type, title and message are required")
	}
	items, err := s.repo.CreateForAdmins(ctx, item)
	if err != nil {
		return err
	}
	if s.hub == nil {
		return nil
	}
	for _, created := range items {
		payload, err := json.Marshal(created)
		if err != nil {
			continue
		}
		s.hub.Send(created.RecipientID, payload)
	}
	return nil
}

func (s *Service) List(ctx context.Context, recipientID int64, limit int) (domainnotification.List, error) {
	if limit <= 0 {
		limit = domainnotification.DefaultLimit
	}
	if limit > domainnotification.MaxLimit {
		limit = domainnotification.MaxLimit
	}
	items, err := s.repo.List(ctx, recipientID, limit)
	if err != nil {
		return domainnotification.List{}, err
	}
	unread, err := s.repo.Unread(ctx, recipientID)
	if err != nil {
		return domainnotification.List{}, err
	}
	return domainnotification.List{Items: items, Unread: unread}, nil
}

func (s *Service) MarkRead(ctx context.Context, recipientID, id int64) (domainnotification.Notification, error) {
	return s.repo.MarkRead(ctx, recipientID, id)
}

func (s *Service) NotifyAdminsBackground(item domainnotification.Notification) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.NotifyAdmins(ctx, item); err != nil {
		log.Printf("api: persist admin notification: %v", err)
	}
}
