package chat

import (
	"context"
	"strings"
	"sync"

	"epsgen/internal/domain"
	domainchat "epsgen/internal/domain/chat"
	"epsgen/internal/domain/identity"
)

type Options struct {
	Limits domainchat.Limits
}

type Service struct {
	repo     domainchat.Repository
	users    domainchat.Directory
	presence domainchat.Presence
	notifier domainchat.Notifier
	blobs    domainchat.BlobStore

	mu               sync.RWMutex
	attachmentLimits domainchat.Limits
}

func New(repo domainchat.Repository, users domainchat.Directory, presence domainchat.Presence,
	notifier domainchat.Notifier, blobs domainchat.BlobStore, options Options) *Service {
	if blobs == nil {
		blobs = unavailableBlobs{}
	}
	return &Service{
		repo:             repo,
		users:            users,
		presence:         presence,
		notifier:         notifier,
		blobs:            blobs,
		attachmentLimits: normalizeLimits(options.Limits),
	}
}

func (s *Service) Ready(ctx context.Context) error {
	_, err := s.readyCaller(ctx)
	return err
}

func (s *Service) Participants(ctx context.Context) ([]domainchat.Participant, error) {
	caller, ok := identity.UserFrom(ctx)
	if !ok {
		return nil, domain.ErrUnauthorized
	}
	users, err := s.users.List(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]domainchat.Participant, 0, len(users))
	for _, candidate := range users {
		if candidate.ID == caller.ID || !candidate.Active {
			continue
		}
		items = append(items, domainchat.Participant{
			ID:       candidate.ID,
			Username: candidate.Username,
			Online:   s.presence.Online(candidate.ID),
			AvatarAt: candidate.AvatarUpdatedAt,
		})
	}
	return items, nil
}

func (s *Service) Conversations(ctx context.Context) ([]domainchat.Conversation, error) {
	caller, err := s.readyCaller(ctx)
	if err != nil {
		return nil, err
	}
	conversations, err := s.repo.Conversations(ctx, caller.ID)
	if err != nil {
		return nil, err
	}
	partners, err := s.usersByID(ctx)
	if err != nil {
		return nil, err
	}
	for i := range conversations {
		partner := partners[conversations[i].PartnerID]
		conversations[i].PartnerName = partner.Username
		conversations[i].PartnerAvatarAt = partner.AvatarUpdatedAt
		conversations[i].PartnerOnline = s.presence.Online(conversations[i].PartnerID)
	}
	return conversations, nil
}

func (s *Service) History(ctx context.Context, partnerID int64, beforeID int64, limit int) ([]domainchat.Message, error) {
	caller, err := s.readyCaller(ctx)
	if err != nil {
		return nil, err
	}
	if partnerID <= 0 {
		return nil, domainchat.ErrPartnerRequired
	}
	messages, err := s.repo.History(ctx, caller.ID, partnerID, beforeID, limit)
	if err != nil {
		return nil, err
	}
	if err := s.markRead(ctx, caller.ID, partnerID); err != nil {
		return nil, err
	}
	return messages, nil
}

func (s *Service) MarkRead(ctx context.Context, partnerID int64) error {
	caller, ok := identity.UserFrom(ctx)
	if !ok {
		return domain.ErrUnauthorized
	}
	if partnerID <= 0 {
		return domainchat.ErrPartnerRequired
	}
	return s.markRead(ctx, caller.ID, partnerID)
}

func (s *Service) Send(ctx context.Context, recipientID int64, body string, attachments []int64) (domainchat.Message, int, error) {
	caller, err := s.readyCaller(ctx)
	if err != nil {
		return domainchat.Message{}, 0, err
	}
	if recipientID == caller.ID {
		return domainchat.Message{}, 0, domainchat.ErrSelfMessage
	}
	limits := s.currentLimits()
	attachmentIDs := uniqueIDs(attachments)
	if len(attachmentIDs) > limits.MaxPerMessage {
		return domainchat.Message{}, 0, domainchat.AttachmentLimitReached(limits.MaxPerMessage)
	}
	body = strings.TrimSpace(body)
	if body == "" && len(attachmentIDs) == 0 {
		return domainchat.Message{}, 0, domainchat.ErrEmptyBody
	}
	body = domainchat.TrimBody(body)
	recipient, err := s.users.ByID(ctx, recipientID)
	if err != nil {
		return domainchat.Message{}, 0, err
	}
	if err := s.pendingFor(ctx, caller.ID, attachmentIDs); err != nil {
		return domainchat.Message{}, 0, err
	}
	stored, _, err := s.repo.Insert(ctx, domainchat.Message{
		SenderID:    caller.ID,
		RecipientID: recipient.ID,
		Body:        body,
	}, attachmentIDs)
	if err != nil {
		return domainchat.Message{}, 0, err
	}
	event := domainchat.MessageEvent{Message: stored, SenderName: caller.Username}
	delivered := s.notifier.Message(recipient.ID, event)
	s.notifier.Message(caller.ID, event)
	return stored, delivered, nil
}

func (s *Service) Clear(ctx context.Context, partnerID int64) (int64, error) {
	caller, err := s.readyCaller(ctx)
	if err != nil {
		return 0, err
	}
	if partnerID <= 0 {
		return 0, domainchat.ErrPartnerRequired
	}
	if partnerID == caller.ID {
		return 0, domainchat.ErrSelfMessage
	}
	partner, err := s.users.ByID(ctx, partnerID)
	if err != nil {
		return 0, err
	}
	deleted, err := s.repo.DeleteConversation(ctx, caller.ID, partner.ID)
	if err != nil {
		return 0, err
	}
	s.notifier.Cleared(caller.ID, domainchat.ClearedEvent{PartnerID: partner.ID, Deleted: deleted})
	s.notifier.Cleared(partner.ID, domainchat.ClearedEvent{PartnerID: caller.ID, Deleted: deleted})
	return deleted, nil
}

func (s *Service) markRead(ctx context.Context, readerID int64, partnerID int64) error {
	affected, readAt, err := s.repo.MarkRead(ctx, readerID, partnerID)
	if err != nil {
		return err
	}
	if affected > 0 {
		s.notifier.Read(partnerID, domainchat.ReadEvent{ReaderID: readerID, ReadAt: readAt})
	}
	return nil
}

func (s *Service) readyCaller(ctx context.Context) (identity.User, error) {
	if err := s.repo.Ready(); err != nil {
		return identity.User{}, err
	}
	caller, ok := identity.UserFrom(ctx)
	if !ok {
		return identity.User{}, domain.ErrUnauthorized
	}
	return caller, nil
}

func (s *Service) usersByID(ctx context.Context) (map[int64]identity.User, error) {
	users, err := s.users.List(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]identity.User, len(users))
	for _, user := range users {
		byID[user.ID] = user
	}
	return byID, nil
}
