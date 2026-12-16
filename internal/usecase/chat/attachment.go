package chat

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"time"

	"epsgen/internal/attachmentstore"
	"epsgen/internal/cleanup"
	"epsgen/internal/domain"
	domainchat "epsgen/internal/domain/chat"
	"epsgen/internal/filekind"
	"epsgen/internal/imaging"
)

const headBytes = 512

var errTooLarge = errors.New("usecase/chat: attachment exceeds the configured limit")

type unavailableBlobs struct{}

func (unavailableBlobs) Ready() error {
	return attachmentstore.ErrUnavailable
}

func (unavailableBlobs) Put(io.Reader) (attachmentstore.Blob, error) {
	return attachmentstore.Blob{}, attachmentstore.ErrUnavailable
}

func (unavailableBlobs) Open(string) (io.ReadCloser, error) {
	return nil, attachmentstore.ErrUnavailable
}

func (unavailableBlobs) Remove(string) error {
	return nil
}

func (unavailableBlobs) List() ([]attachmentstore.BlobInfo, error) {
	return nil, nil
}

func (unavailableBlobs) RemoveTempBefore(time.Time) (int, error) {
	return 0, nil
}

func (s *Service) StartCleanup(ctx context.Context, source cleanup.Source) {
	if s == nil {
		return
	}
	cleanup.Start(ctx, source, s.Prune)
}

func (s *Service) SetLimits(limits domainchat.Limits) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.attachmentLimits = normalizeLimits(limits)
	s.mu.Unlock()
}

func (s *Service) Upload(ctx context.Context, name string, content io.Reader) (domainchat.Attachment, error) {
	caller, err := s.readyCaller(ctx)
	if err != nil {
		return domainchat.Attachment{}, err
	}
	if err := s.blobs.Ready(); err != nil {
		return domainchat.Attachment{}, domainchat.ErrStorageUnavailable
	}
	if content == nil {
		return domainchat.Attachment{}, domainchat.ErrAttachmentEmpty
	}
	limits := s.currentLimits()
	fileName := domainchat.CleanName(name)
	if fileName == "" {
		fileName = "file"
	}
	mime, body, err := readHead(content)
	if err != nil {
		return domainchat.Attachment{}, domain.Internal(err)
	}
	if domainchat.IsImageMIME(mime) {
		return s.storeImage(ctx, caller.ID, fileName, mime, body, limits)
	}
	return s.storeFile(ctx, caller.ID, fileName, mime, body, limits)
}

func (s *Service) Attachment(ctx context.Context, id int64) (domainchat.Attachment, io.ReadCloser, error) {
	item, err := s.visibleAttachment(ctx, id)
	if err != nil {
		return domainchat.Attachment{}, nil, err
	}
	file, err := s.open(item.Digest)
	if err != nil {
		return domainchat.Attachment{}, nil, err
	}
	return item, file, nil
}

func (s *Service) Preview(ctx context.Context, id int64) (domainchat.Attachment, io.ReadCloser, error) {
	item, err := s.visibleAttachment(ctx, id)
	if err != nil {
		return domainchat.Attachment{}, nil, err
	}
	if item.PreviewDigest == "" {
		return domainchat.Attachment{}, nil, domainchat.ErrAttachmentNotFound
	}
	file, err := s.open(item.PreviewDigest)
	if err != nil {
		return domainchat.Attachment{}, nil, err
	}
	return item, file, nil
}

func (s *Service) Cancel(ctx context.Context, id int64) error {
	caller, err := s.readyCaller(ctx)
	if err != nil {
		return err
	}
	if id <= 0 {
		return domainchat.ErrAttachmentNotFound
	}
	removed, err := s.repo.DeletePending(ctx, id, caller.ID)
	if err != nil {
		return err
	}
	if removed == 0 {
		return domainchat.ErrAttachmentNotFound
	}
	return nil
}

func (s *Service) Prune(ctx context.Context, ttl time.Duration) {
	if s == nil || s.repo == nil {
		return
	}
	if ttl <= 0 {
		ttl = domainchat.DefaultPendingTTL
	}
	if err := s.repo.Ready(); err == nil {
		removed, err := s.repo.DeletePendingBefore(ctx, time.Now().UTC().Add(-ttl))
		switch {
		case err != nil:
			log.Printf("chat: drop stale pending attachments: %v", err)
		case removed > 0:
			log.Printf("chat: removed %d stale pending attachment(s)", removed)
		}
	}
	s.collectBlobs(ctx)
}

func (s *Service) collectBlobs(ctx context.Context) {
	if s.blobs == nil || s.blobs.Ready() != nil {
		return
	}
	referenced, err := s.repo.Digests(ctx)
	if err != nil {
		log.Printf("chat: list referenced attachment blobs: %v", err)
		return
	}
	keep := make(map[string]bool, len(referenced))
	for _, digest := range referenced {
		keep[digest] = true
	}
	items, err := s.blobs.List()
	if err != nil {
		log.Printf("chat: list stored attachment blobs: %v", err)
		return
	}
	cutoff := time.Now().Add(-domainchat.AttachmentGracePeriod)
	removed := 0
	for _, item := range items {
		if keep[item.Digest] || item.ModTime.After(cutoff) {
			continue
		}
		if err := s.blobs.Remove(item.Digest); err != nil {
			log.Printf("chat: remove orphan attachment blob: %v", err)
			continue
		}
		removed++
	}
	if removed > 0 {
		log.Printf("chat: removed %d orphan attachment blob(s)", removed)
	}
	if _, err := s.blobs.RemoveTempBefore(cutoff); err != nil {
		log.Printf("chat: remove stale attachment uploads: %v", err)
	}
}

func (s *Service) storeImage(ctx context.Context, senderID int64, name string, mime string, content io.Reader,
	limits domainchat.Limits) (domainchat.Attachment, error) {
	data, err := readLimited(content, limits.MaxFileBytes)
	switch {
	case errors.Is(err, errTooLarge):
		return domainchat.Attachment{}, domainchat.AttachmentTooLarge(limits.MaxFileBytes)
	case err != nil:
		return domainchat.Attachment{}, domain.Internal(err)
	}
	if len(data) == 0 {
		return domainchat.Attachment{}, domainchat.ErrAttachmentEmpty
	}
	if err := s.checkQuota(ctx, senderID, limits, int64(len(data))); err != nil {
		return domainchat.Attachment{}, err
	}
	result, err := imaging.Compress(data, imaging.Options{
		MaxDimension:   domainchat.PreviewMaxDimension,
		ThumbSize:      domainchat.PreviewThumbSize,
		Quality:        imaging.DefaultImageQuality,
		RecompressOver: domainchat.PreviewRecompressOver,
	})
	if err != nil {
		if errors.Is(err, imaging.ErrUnsupported) {
			return s.storeFile(ctx, senderID, name, filekind.Detect(data), bytes.NewReader(data), limits)
		}
		return domainchat.Attachment{}, domainchat.ErrImageUnsupported
	}
	blob, err := s.blobs.Put(bytes.NewReader(result.Image))
	if err != nil {
		return domainchat.Attachment{}, domain.Internal(err)
	}
	var preview attachmentstore.Blob
	if len(result.Thumb) > 0 {
		preview, err = s.blobs.Put(bytes.NewReader(result.Thumb))
		if err != nil {
			_ = s.blobs.Remove(blob.Digest)
			return domainchat.Attachment{}, domain.Internal(err)
		}
	}
	item := domainchat.Attachment{
		SenderID:      senderID,
		Kind:          domainchat.KindImage,
		MIME:          result.MIME,
		Name:          name,
		Size:          blob.Size,
		Digest:        blob.Digest,
		Width:         result.Width,
		Height:        result.Height,
		PreviewMIME:   result.ThumbMIME,
		PreviewSize:   preview.Size,
		PreviewDigest: preview.Digest,
		PreviewWidth:  result.ThumbWidth,
		PreviewHeight: result.ThumbHeight,
	}
	stored, err := s.repo.InsertAttachment(ctx, item)
	if err != nil {
		_ = s.blobs.Remove(blob.Digest)
		if preview.Digest != "" {
			_ = s.blobs.Remove(preview.Digest)
		}
		return domainchat.Attachment{}, err
	}
	return stored, nil
}

func (s *Service) storeFile(ctx context.Context, senderID int64, name string, mime string, content io.Reader,
	limits domainchat.Limits) (domainchat.Attachment, error) {
	used, err := s.repo.UsedBytes(ctx, senderID)
	if err != nil {
		return domainchat.Attachment{}, err
	}
	if limits.UserQuotaBytes > 0 && used >= limits.UserQuotaBytes {
		return domainchat.Attachment{}, domainchat.ErrQuotaExceeded
	}
	limited := &io.LimitedReader{R: content, N: limits.MaxFileBytes + 1}
	blob, err := s.blobs.Put(limited)
	if err != nil {
		return domainchat.Attachment{}, domain.Internal(err)
	}
	if blob.Size == 0 {
		_ = s.blobs.Remove(blob.Digest)
		return domainchat.Attachment{}, domainchat.ErrAttachmentEmpty
	}
	if limited.N <= 0 {
		_ = s.blobs.Remove(blob.Digest)
		return domainchat.Attachment{}, domainchat.AttachmentTooLarge(limits.MaxFileBytes)
	}
	if limits.UserQuotaBytes > 0 && used+blob.Size > limits.UserQuotaBytes {
		_ = s.blobs.Remove(blob.Digest)
		return domainchat.Attachment{}, domainchat.ErrQuotaExceeded
	}
	stored, err := s.repo.InsertAttachment(ctx, domainchat.Attachment{
		SenderID: senderID,
		Kind:     domainchat.KindFile,
		MIME:     mime,
		Name:     name,
		Size:     blob.Size,
		Digest:   blob.Digest,
	})
	if err != nil {
		_ = s.blobs.Remove(blob.Digest)
		return domainchat.Attachment{}, err
	}
	return stored, nil
}

func (s *Service) checkQuota(ctx context.Context, senderID int64, limits domainchat.Limits, expected int64) error {
	if limits.UserQuotaBytes <= 0 {
		return nil
	}
	used, err := s.repo.UsedBytes(ctx, senderID)
	if err != nil {
		return err
	}
	if used+expected > limits.UserQuotaBytes {
		return domainchat.ErrQuotaExceeded
	}
	return nil
}

func (s *Service) visibleAttachment(ctx context.Context, id int64) (domainchat.Attachment, error) {
	caller, err := s.readyCaller(ctx)
	if err != nil {
		return domainchat.Attachment{}, err
	}
	if err := s.blobs.Ready(); err != nil {
		return domainchat.Attachment{}, domainchat.ErrStorageUnavailable
	}
	if id <= 0 {
		return domainchat.Attachment{}, domainchat.ErrAttachmentNotFound
	}
	item, err := s.repo.Attachment(ctx, id)
	if err != nil {
		return domainchat.Attachment{}, err
	}
	if !item.VisibleTo(caller.ID) {
		return domainchat.Attachment{}, domainchat.ErrAttachmentDenied
	}
	return item, nil
}

func (s *Service) open(digest string) (io.ReadCloser, error) {
	file, err := s.blobs.Open(digest)
	if err != nil {
		if errors.Is(err, attachmentstore.ErrNotFound) {
			return nil, domainchat.ErrAttachmentNotFound
		}
		return nil, domain.Internal(err)
	}
	return file, nil
}

func (s *Service) pendingFor(ctx context.Context, senderID int64, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	if err := s.blobs.Ready(); err != nil {
		return domainchat.ErrStorageUnavailable
	}
	pending, err := s.repo.PendingAttachments(ctx, senderID, ids)
	if err != nil {
		return err
	}
	if len(pending) != len(ids) {
		return domainchat.ErrAttachmentNotFound
	}
	return nil
}

func (s *Service) currentLimits() domainchat.Limits {
	if s == nil {
		return domainchat.DefaultLimits()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.attachmentLimits.MaxFileBytes <= 0 {
		return domainchat.DefaultLimits()
	}
	return s.attachmentLimits
}

func normalizeLimits(limits domainchat.Limits) domainchat.Limits {
	defaults := domainchat.DefaultLimits()
	if limits.MaxFileBytes <= 0 {
		limits.MaxFileBytes = defaults.MaxFileBytes
	}
	if limits.MaxPerMessage <= 0 {
		limits.MaxPerMessage = defaults.MaxPerMessage
	}
	if limits.UserQuotaBytes <= 0 {
		limits.UserQuotaBytes = defaults.UserQuotaBytes
	}
	if limits.PendingTTL <= 0 {
		limits.PendingTTL = defaults.PendingTTL
	}
	return limits
}

func uniqueIDs(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	unique := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	return unique
}

func readHead(content io.Reader) (string, io.Reader, error) {
	head := make([]byte, headBytes)
	read, err := io.ReadFull(content, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", nil, err
	}
	head = head[:read]
	return filekind.Detect(head), io.MultiReader(bytes.NewReader(head), content), nil
}

func readLimited(content io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(content, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errTooLarge
	}
	return data, nil
}

func attachmentIDs(attachments []domainchat.Attachment) []int64 {
	ids := make([]int64, 0, len(attachments))
	for _, item := range attachments {
		ids = append(ids, item.ID)
	}
	return ids
}
