package httpclient

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"epsgen/internal/cleanup"
	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	domainauth "epsgen/internal/domain/auth"
	domainhttp "epsgen/internal/domain/httpclient"
	"epsgen/internal/domain/identity"
	"epsgen/internal/httpclient"
)

type Service struct {
	repo      domainhttp.Repository
	users     domainhttp.Directory
	exchange  domainhttp.Exchange
	audit     audit.Recorder
	shareName *regexp.Regexp
}

func New(repo domainhttp.Repository, users domainhttp.Directory, exchange domainhttp.Exchange,
	recorder audit.Recorder) *Service {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	return &Service{
		repo:      repo,
		users:     users,
		exchange:  exchange,
		audit:     recorder,
		shareName: regexp.MustCompile(`\s*\(от [^()]*\)$`),
	}
}

func (s *Service) Profile(ctx context.Context) (domainhttp.Profile, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return domainhttp.Profile{}, err
	}
	return s.repo.Profile(ctx, owner)
}

func (s *Service) SaveRequests(ctx context.Context, items []domainhttp.SavedRequest) (domainhttp.Profile, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return domainhttp.Profile{}, err
	}
	seen := map[string]struct{}{}
	for index := range items {
		clientID := strings.TrimSpace(items[index].ClientID)
		if clientID == "" {
			return domainhttp.Profile{}, domain.Invalid("every saved request needs a client_id")
		}
		if _, exists := seen[clientID]; exists {
			return domainhttp.Profile{}, domain.Invalid("duplicate client_id %s", clientID)
		}
		seen[clientID] = struct{}{}
		if len(items[index].Payload) == 0 {
			return domainhttp.Profile{}, domain.Invalid("saved request %s has an empty payload", clientID)
		}
		items[index].ClientID = clientID
		items[index].SortOrder = index
	}
	if err := s.repo.ReplaceRequests(ctx, owner, items); err != nil {
		s.audit.RecordFailure(ctx, audit.Event{Action: "http.profile.requests.save", EntityType: "http_profile"}, err)
		return domainhttp.Profile{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "http.profile.requests.save",
		EntityType: "http_profile",
		Details:    map[string]any{"count": len(items)},
	})
	return s.repo.Profile(ctx, owner)
}

func (s *Service) SaveVariables(ctx context.Context, items []domainhttp.Variable) (domainhttp.Profile, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return domainhttp.Profile{}, err
	}
	if len(items) > domainhttp.MaxVariables {
		return domainhttp.Profile{}, domainhttp.ErrTooManyVariables
	}
	kept := make([]domainhttp.Variable, 0, len(items))
	names := make([]string, 0, len(items))
	for index, item := range items {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			continue
		}
		item.Name = name
		item.SortOrder = index
		kept = append(kept, item)
		names = append(names, name)
	}
	if err := s.repo.ReplaceVariables(ctx, owner, kept); err != nil {
		s.audit.RecordFailure(ctx, audit.Event{Action: "http.profile.variables.save", EntityType: "http_profile"}, err)
		return domainhttp.Profile{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "http.profile.variables.save",
		EntityType: "http_profile",
		Details:    map[string]any{"count": len(kept), "names": names},
	})
	return s.repo.Profile(ctx, owner)
}

func (s *Service) ShareTargets(ctx context.Context) ([]domainhttp.ShareTarget, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return nil, err
	}
	users, err := s.users.List(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]domainhttp.ShareTarget, 0, len(users))
	for _, user := range users {
		if user.ID == owner || !user.Active || !canUseClient(user) {
			continue
		}
		items = append(items, domainhttp.ShareTarget{ID: user.ID, Username: user.Username})
	}
	sort.Slice(items, func(i, j int) bool {
		return strings.ToLower(items[i].Username) < strings.ToLower(items[j].Username)
	})
	return items, nil
}

type ShareResult struct {
	Shared    int
	Skipped   int
	Recipient string
}

func (s *Service) Share(ctx context.Context, recipientID int64, clientIDs []string) (ShareResult, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return ShareResult{}, err
	}
	if recipientID == owner {
		return ShareResult{}, domainhttp.ErrShareSelf
	}
	if len(clientIDs) == 0 {
		return ShareResult{}, domainhttp.ErrShareEmpty
	}
	if len(clientIDs) > domainhttp.MaxShareRequests {
		return ShareResult{}, domainhttp.ErrShareTooMany
	}
	recipient, err := s.users.ByID(ctx, recipientID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ShareResult{}, domainhttp.ErrRecipientMissing
		}
		return ShareResult{}, err
	}
	if !recipient.Active || !canUseClient(recipient) {
		return ShareResult{}, domainhttp.ErrShareRecipient
	}
	mine, err := s.repo.ListRequests(ctx, owner)
	if err != nil {
		return ShareResult{}, err
	}
	wanted := map[string]struct{}{}
	for _, id := range clientIDs {
		wanted[strings.TrimSpace(id)] = struct{}{}
	}
	sender, _ := identity.UserFrom(ctx)
	copies := make([]domainhttp.SavedRequest, 0, len(wanted))
	for _, item := range mine {
		if _, want := wanted[item.ClientID]; !want {
			continue
		}
		clientID, err := newShareClientID()
		if err != nil {
			return ShareResult{}, domain.Internal(err)
		}
		copies = append(copies, domainhttp.SavedRequest{
			ClientID: clientID,
			Name:     s.copyName(item.Name, sender.Username),
			Payload:  item.Payload,
		})
	}
	if len(copies) == 0 {
		return ShareResult{}, domainhttp.ErrShareNothing
	}
	added, err := s.repo.AppendRequests(ctx, recipient.ID, copies)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "http.profile.share",
			EntityType: "http_profile",
			EntityName: recipient.Username,
		}, err)
		return ShareResult{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "http.profile.share",
		EntityType: "http_profile",
		EntityName: recipient.Username,
		Details:    map[string]any{"recipient": recipient.Username, "count": added},
	})
	return ShareResult{Shared: added, Skipped: len(clientIDs) - added, Recipient: recipient.Username}, nil
}

func (s *Service) History(ctx context.Context) (domainhttp.HistoryPage, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return domainhttp.HistoryPage{}, err
	}
	return s.repo.History(ctx, owner, domainhttp.HistoryLimit)
}

func (s *Service) HistoryEntry(ctx context.Context, clientID string) (domainhttp.HistoryEntry, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return domainhttp.HistoryEntry{}, err
	}
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return domainhttp.HistoryEntry{}, domainhttp.ErrClientIDRequired
	}
	return s.repo.HistoryEntry(ctx, owner, clientID)
}

func (s *Service) AppendHistory(ctx context.Context, entry domainhttp.HistoryEntry) (domainhttp.HistoryEntry, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return domainhttp.HistoryEntry{}, err
	}
	entry.ClientID = strings.TrimSpace(entry.ClientID)
	if entry.ClientID == "" {
		return domainhttp.HistoryEntry{}, domainhttp.ErrClientIDRequired
	}
	if len(entry.Summary) == 0 {
		return domainhttp.HistoryEntry{}, domainhttp.ErrSummaryRequired
	}
	if len(entry.Request) == 0 {
		return domainhttp.HistoryEntry{}, domainhttp.ErrRequestRequired
	}
	if entry.SentAt.IsZero() {
		entry.SentAt = time.Now().UTC()
	}
	entry.SentAt = entry.SentAt.UTC()
	return s.repo.AppendHistory(ctx, owner, entry, domainhttp.HistoryLimit)
}

func (s *Service) DeleteHistoryEntry(ctx context.Context, clientID string) error {
	owner, err := s.owner(ctx)
	if err != nil {
		return err
	}
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return domainhttp.ErrClientIDRequired
	}
	return s.repo.DeleteHistoryEntry(ctx, owner, clientID)
}

func (s *Service) ClearHistory(ctx context.Context) (int64, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return 0, err
	}
	deleted, err := s.repo.ClearHistory(ctx, owner)
	if err != nil {
		return 0, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "http.history.clear",
		EntityType: "http_history",
		Details:    map[string]any{"deleted": deleted},
	})
	return deleted, nil
}

func (s *Service) StripResponses(ctx context.Context) (int64, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return 0, err
	}
	stripped, err := s.repo.StripResponses(ctx, owner)
	if err != nil {
		return 0, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "http.history.strip_responses",
		EntityType: "http_history",
		Details:    map[string]any{"stripped": stripped},
	})
	return stripped, nil
}

func (s *Service) Drafts(ctx context.Context) (domainhttp.Drafts, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return domainhttp.Drafts{}, err
	}
	return s.repo.Drafts(ctx, owner)
}

func (s *Service) SaveDrafts(ctx context.Context, drafts domainhttp.Drafts) error {
	owner, err := s.owner(ctx)
	if err != nil {
		return err
	}
	if len(drafts.Slots) > domainhttp.MaxDraftSlots {
		return domainhttp.ErrTooManySlots
	}
	seen := map[string]struct{}{}
	for index := range drafts.Slots {
		key := strings.TrimSpace(drafts.Slots[index].SlotKey)
		if key == "" {
			return domain.Invalid("every draft slot needs a slot_key")
		}
		if _, exists := seen[key]; exists {
			return domain.Invalid("duplicate slot_key %s", key)
		}
		seen[key] = struct{}{}
		if len(drafts.Slots[index].Payload) == 0 {
			return domain.Invalid("draft slot %s has an empty payload", key)
		}
		drafts.Slots[index].SlotKey = key
	}
	return s.repo.SaveDrafts(ctx, owner, drafts)
}

func (s *Service) DeleteDraftSlot(ctx context.Context, slotKey string) error {
	owner, err := s.owner(ctx)
	if err != nil {
		return err
	}
	slotKey = strings.TrimSpace(slotKey)
	if slotKey == "" {
		return domainhttp.ErrSlotKeyRequired
	}
	return s.repo.DeleteDraftSlot(ctx, owner, slotKey)
}

type ExchangeResult struct {
	Method     string
	URL        string
	Response   *httpclient.Response
	Error      string
	DurationMS float64
}

func (s *Service) Send(ctx context.Context, request httpclient.Request) (ExchangeResult, error) {
	exchange, err := s.exchange.Normalize(request)
	if err != nil {
		return ExchangeResult{}, domain.Invalid("%s", strings.TrimPrefix(err.Error(), "invalid request: "))
	}
	started := time.Now()
	response, err := s.exchange.Do(ctx, exchange)
	elapsed := float64(time.Since(started).Microseconds()) / 1000
	if err != nil {
		if errors.Is(err, httpclient.ErrInvalidRequest) {
			return ExchangeResult{}, domain.Invalid("%s", strings.TrimPrefix(err.Error(), "invalid request: "))
		}
		s.audit.Record(ctx, audit.Event{
			Action:     "http.send",
			EntityType: "http_request",
			EntityName: redactURL(exchange.URL),
			Details:    map[string]any{"method": exchange.Method, "error": err.Error()},
		})
		return ExchangeResult{Method: exchange.Method, URL: exchange.URL, Error: err.Error(), DurationMS: elapsed}, nil
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "http.send",
		EntityType: "http_request",
		EntityName: redactURL(exchange.URL),
		Details:    map[string]any{"method": exchange.Method, "status": response.Status},
	})
	return ExchangeResult{Method: exchange.Method, URL: exchange.URL, Response: response, DurationMS: elapsed}, nil
}

func (s *Service) StartHistoryCleanup(ctx context.Context, source cleanup.Source) {
	cleanup.Start(ctx, source, s.PruneHistory)
}

func (s *Service) PruneHistory(ctx context.Context, retention time.Duration) {
	if retention <= 0 {
		return
	}
	threshold := time.Now().UTC().Add(-retention)
	deleted, err := s.repo.DeleteHistoryOlderThan(ctx, threshold)
	if err != nil {
		if !errors.Is(err, domain.ErrUnavailable) {
			log.Printf("api: prune http history: %v", err)
		}
		return
	}
	if deleted > 0 {
		log.Printf("api: pruned %d http history entries older than %s", deleted, threshold.Format(time.RFC3339))
	}
}

func (s *Service) owner(ctx context.Context) (int64, error) {
	if err := s.repo.Ready(); err != nil {
		return 0, err
	}
	user, ok := identity.UserFrom(ctx)
	if !ok || user.ID == 0 {
		return 0, domainhttp.ErrProfileUnavailable
	}
	return user.ID, nil
}

func (s *Service) copyName(name string, sender string) string {
	name = strings.TrimSpace(s.shareName.ReplaceAllString(strings.TrimSpace(name), ""))
	if name == "" {
		name = domainhttp.ShareDefaultName
	}
	if sender == "" {
		return name
	}
	return fmt.Sprintf("%s (от %s)", name, sender)
}

func canUseClient(user identity.User) bool {
	return user.HasRole(domainauth.RoleAdmin) || user.HasRole(domainauth.RolePostman)
}

func newShareClientID() (string, error) {
	buf := make([]byte, 10)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate share id: %w", err)
	}
	return "shared-" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf)), nil
}

func redactURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User == nil {
		return raw
	}
	parsed.User = url.User("***")
	return parsed.String()
}
