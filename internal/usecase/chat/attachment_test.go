package chat

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"epsgen/internal/attachmentstore"
	"epsgen/internal/domain"
	domainchat "epsgen/internal/domain/chat"
	"epsgen/internal/domain/identity"
)

func newServiceWithLimits(t *testing.T, limits domainchat.Limits) (*Service, *fakeRepo, *attachmentstore.Store) {
	t.Helper()
	repo := &fakeRepo{}
	notifier := newFakeNotifier()
	directory := fakeDirectory{users: []identity.User{
		{ID: 1, Username: "alice", Active: true},
		{ID: 2, Username: "bob", Active: true},
	}}
	store := newTestStore(t)
	service := New(repo, directory, fakePresence{2: true}, notifier, store, Options{Limits: limits})
	return service, repo, store
}

func pngImage(t *testing.T, width int, height int) []byte {
	t.Helper()
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			canvas.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 200, A: 255})
		}
	}
	buffer := &bytes.Buffer{}
	if err := png.Encode(buffer, canvas); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buffer.Bytes()
}

func noisyPNG(t *testing.T, width int, height int) []byte {
	t.Helper()
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	source := rand.New(rand.NewSource(int64(width*height + 11)))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			canvas.Set(x, y, color.RGBA{
				R: uint8(source.Intn(256)),
				G: uint8(source.Intn(256)),
				B: uint8(source.Intn(256)),
				A: 255,
			})
		}
	}
	buffer := &bytes.Buffer{}
	if err := png.Encode(buffer, canvas); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buffer.Bytes()
}

func TestUploadStoresFileAndServesItBack(t *testing.T) {
	service, repo, _ := newServiceWithLimits(t, domainchat.DefaultLimits())
	payload := []byte("quarterly report contents")

	item, err := service.Upload(callerContext(1, "alice"), "report.txt", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if item.Kind != domainchat.KindFile || item.MIME != "text/plain" {
		t.Fatalf("unexpected attachment: %+v", item)
	}
	if item.Size != int64(len(payload)) || !item.Pending() {
		t.Fatalf("unexpected size or state: %+v", item)
	}
	if len(repo.attachments) != 1 {
		t.Fatalf("attachment was not stored: %+v", repo.attachments)
	}

	stored, file, err := service.Attachment(callerContext(1, "alice"), item.ID)
	if err != nil {
		t.Fatalf("open attachment: %v", err)
	}
	defer func() { _ = file.Close() }()
	restored, err := io.ReadAll(file)
	if err != nil {
		t.Fatalf("read attachment: %v", err)
	}
	if !bytes.Equal(restored, payload) || stored.Name != "report.txt" {
		t.Fatalf("round trip mismatch: %q name %q", restored, stored.Name)
	}
}

func TestUploadCompressesImageAndBuildsPreview(t *testing.T) {
	service, _, _ := newServiceWithLimits(t, domainchat.DefaultLimits())
	source := noisyPNG(t, 2400, 1600)

	item, err := service.Upload(callerContext(1, "alice"), "screen.png", bytes.NewReader(source))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if item.Kind != domainchat.KindImage || item.MIME != "image/jpeg" {
		t.Fatalf("image was not recompressed: %+v", item)
	}
	if item.Width != domainchat.PreviewMaxDimension || item.Height != 1365 {
		t.Fatalf("unexpected image size: %dx%d", item.Width, item.Height)
	}
	if item.Size >= int64(len(source)) {
		t.Fatalf("stored image %d is not smaller than the source %d", item.Size, len(source))
	}
	if item.PreviewDigest == "" || item.PreviewSize == 0 {
		t.Fatalf("preview is missing: %+v", item)
	}
	if item.PreviewWidth != domainchat.PreviewThumbSize {
		t.Fatalf("unexpected preview width %d", item.PreviewWidth)
	}

	_, preview, err := service.Preview(callerContext(1, "alice"), item.ID)
	if err != nil {
		t.Fatalf("open preview: %v", err)
	}
	defer func() { _ = preview.Close() }()
	data, err := io.ReadAll(preview)
	if err != nil {
		t.Fatalf("read preview: %v", err)
	}
	if len(data) == 0 || len(data) >= int(item.Size) {
		t.Fatalf("unexpected preview size %d", len(data))
	}
}

func TestUploadKeepsSmallerOriginalImage(t *testing.T) {
	service, _, _ := newServiceWithLimits(t, domainchat.DefaultLimits())
	source := pngImage(t, 3000, 1500)

	item, err := service.Upload(callerContext(1, "alice"), "gradient.png", bytes.NewReader(source))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if item.Size > int64(len(source)) {
		t.Fatalf("stored image %d is bigger than the source %d", item.Size, len(source))
	}
	if item.PreviewDigest == "" {
		t.Fatal("preview is missing for the kept original")
	}
}

func TestUploadRejectsOversizedAndOverQuotaFiles(t *testing.T) {
	limits := domainchat.DefaultLimits()
	limits.MaxFileBytes = 1500
	limits.UserQuotaBytes = 2000
	service, _, _ := newServiceWithLimits(t, limits)

	if _, err := service.Upload(callerContext(1, "alice"), "big.bin", bytes.NewReader(make([]byte, 4096))); attachmentCode(err) != "chat_attachment_too_large" {
		t.Fatalf("oversized upload error = %v, want too large", err)
	} else if domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("oversized upload kind = %s, want invalid", domain.KindOf(err))
	}
	if _, err := service.Upload(callerContext(1, "alice"), "first.bin", bytes.NewReader(make([]byte, 900))); err != nil {
		t.Fatalf("first upload: %v", err)
	}
	if _, err := service.Upload(callerContext(1, "alice"), "second.bin", bytes.NewReader(make([]byte, 1300))); !errors.Is(err, domainchat.ErrQuotaExceeded) {
		t.Fatalf("quota upload error = %v, want quota exceeded", err)
	}
}

func attachmentCode(err error) string {
	domainErr, ok := domain.AsError(err)
	if !ok {
		return ""
	}
	return domainErr.Code
}

func TestSendLinksAttachmentsAndChecksVisibility(t *testing.T) {
	service, _, _ := newServiceWithLimits(t, domainchat.DefaultLimits())
	item, err := service.Upload(callerContext(1, "alice"), "note.txt", bytes.NewReader([]byte("see attachment")))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if _, _, err := service.Attachment(callerContext(2, "bob"), item.ID); !errors.Is(err, domainchat.ErrAttachmentDenied) {
		t.Fatalf("stranger access error = %v, want denied", err)
	}

	message, _, err := service.Send(callerContext(1, "alice"), 2, "", []int64{item.ID})
	if err != nil {
		t.Fatalf("send with attachment: %v", err)
	}
	if len(message.Attachments) != 1 || message.Attachments[0].Pending() {
		t.Fatalf("attachment was not linked: %+v", message.Attachments)
	}
	if !message.Attachments[0].VisibleTo(2) {
		t.Fatal("recipient cannot see the attachment")
	}
	if _, file, err := service.Attachment(callerContext(2, "bob"), item.ID); err != nil {
		t.Fatalf("recipient access: %v", err)
	} else {
		_ = file.Close()
	}
	if _, _, err := service.Send(callerContext(1, "alice"), 2, "again", []int64{item.ID}); !errors.Is(err, domainchat.ErrAttachmentNotFound) {
		t.Fatalf("reused attachment error = %v, want not found", err)
	}
}

func TestSendRejectsTooManyAttachments(t *testing.T) {
	limits := domainchat.DefaultLimits()
	limits.MaxPerMessage = 1
	service, _, _ := newServiceWithLimits(t, limits)

	first, err := service.Upload(callerContext(1, "alice"), "one.txt", bytes.NewReader([]byte("one")))
	if err != nil {
		t.Fatalf("upload one: %v", err)
	}
	second, err := service.Upload(callerContext(1, "alice"), "two.txt", bytes.NewReader([]byte("two")))
	if err != nil {
		t.Fatalf("upload two: %v", err)
	}
	if _, _, err := service.Send(callerContext(1, "alice"), 2, "hi", []int64{first.ID, second.ID}); attachmentCode(err) != "chat_attachment_limit" {
		t.Fatalf("attachment limit error = %v, want limit", err)
	}
}

func TestSendRejectsUnknownAttachments(t *testing.T) {
	service, _, _ := newServiceWithLimits(t, domainchat.DefaultLimits())

	item, err := service.Upload(callerContext(1, "alice"), "one.txt", bytes.NewReader([]byte("one")))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if _, _, err := service.Send(callerContext(1, "alice"), 2, "hi", []int64{item.ID, 999}); !errors.Is(err, domainchat.ErrAttachmentNotFound) {
		t.Fatalf("unknown attachment error = %v, want not found", err)
	}
}

func TestCancelDropsPendingAttachment(t *testing.T) {
	service, _, _ := newServiceWithLimits(t, domainchat.DefaultLimits())
	item, err := service.Upload(callerContext(1, "alice"), "note.txt", bytes.NewReader([]byte("see attachment")))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if err := service.Cancel(callerContext(1, "alice"), item.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, _, err := service.Attachment(callerContext(1, "alice"), item.ID); !errors.Is(err, domainchat.ErrAttachmentNotFound) {
		t.Fatalf("attachment survived cancel: %v", err)
	}
	if err := service.Cancel(callerContext(1, "alice"), item.ID); !errors.Is(err, domainchat.ErrAttachmentNotFound) {
		t.Fatalf("second cancel error = %v, want not found", err)
	}
}

func TestPruneDropsStalePendingAndOrphanBlobs(t *testing.T) {
	service, repo, store := newServiceWithLimits(t, domainchat.DefaultLimits())
	item, err := service.Upload(callerContext(1, "alice"), "stale.txt", bytes.NewReader([]byte("stale")))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	repo.attachments[0].CreatedAt = time.Now().Add(-2 * time.Hour)
	items, err := store.List()
	if err != nil {
		t.Fatalf("list blobs: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("blobs before prune = %d, want 1", len(items))
	}
	aged := time.Now().Add(-2 * time.Hour)
	if err := filepath.WalkDir(store.Dir(), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		return os.Chtimes(path, aged, aged)
	}); err != nil {
		t.Fatalf("age blobs: %v", err)
	}

	service.Prune(context.Background(), time.Hour)
	if len(repo.attachments) != 0 {
		t.Fatalf("stale attachment survived: %+v", repo.attachments)
	}
	remaining, err := store.List()
	if err != nil {
		t.Fatalf("list blobs: %v", err)
	}
	if len(remaining) != 0 {
		t.Fatalf("orphan blobs survived prune: %+v", remaining)
	}
	if _, _, err := service.Attachment(callerContext(1, "alice"), item.ID); !errors.Is(err, domainchat.ErrAttachmentNotFound) {
		t.Fatalf("pruned attachment error = %v, want not found", err)
	}
}
