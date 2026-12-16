package avatar

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"epsgen/internal/domain"
	domainavatar "epsgen/internal/domain/avatar"
	"epsgen/internal/domain/identity"
)

type fakeRepository struct {
	ready error
	items map[int64]domainavatar.Avatar
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{items: map[int64]domainavatar.Avatar{}}
}

func (f *fakeRepository) Ready() error {
	return f.ready
}

func (f *fakeRepository) Save(_ context.Context, item domainavatar.Avatar) (domainavatar.Avatar, error) {
	item.UpdatedAt = time.Now()
	f.items[item.UserID] = item
	return item, nil
}

func (f *fakeRepository) ByUserID(_ context.Context, userID int64) (domainavatar.Avatar, error) {
	item, ok := f.items[userID]
	if !ok {
		return domainavatar.Avatar{}, domain.ErrNotFound
	}
	return item, nil
}

func (f *fakeRepository) Delete(_ context.Context, userID int64) error {
	if _, ok := f.items[userID]; !ok {
		return domain.ErrNotFound
	}
	delete(f.items, userID)
	return nil
}

func userContext(id int64) context.Context {
	return identity.WithActor(context.Background(), identity.Actor{
		User: identity.User{ID: id, Username: "tester", Active: true},
	})
}

func samplePNG(t *testing.T, width int, height int) []byte {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			picture.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 120, A: 255})
		}
	}
	buffer := &bytes.Buffer{}
	if err := png.Encode(buffer, picture); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buffer.Bytes()
}

func TestUploadStoresSquareJPEG(t *testing.T) {
	repo := newFakeRepository()
	service := New(repo, nil)

	stored, err := service.Upload(userContext(7), samplePNG(t, 900, 600))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if stored.MIME != "image/jpeg" {
		t.Fatalf("mime = %q, want image/jpeg", stored.MIME)
	}
	decoded, _, err := image.Decode(bytes.NewReader(stored.Image))
	if err != nil {
		t.Fatalf("decode stored image: %v", err)
	}
	bounds := decoded.Bounds()
	if bounds.Dx() != domainavatar.Size || bounds.Dy() != domainavatar.Size {
		t.Fatalf("stored size = %dx%d, want %dx%d", bounds.Dx(), bounds.Dy(),
			domainavatar.Size, domainavatar.Size)
	}
}

func TestUploadKeepsSmallImagesSmall(t *testing.T) {
	repo := newFakeRepository()
	service := New(repo, nil)

	stored, err := service.Upload(userContext(7), samplePNG(t, 64, 64))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	decoded, _, err := image.Decode(bytes.NewReader(stored.Image))
	if err != nil {
		t.Fatalf("decode stored image: %v", err)
	}
	if decoded.Bounds().Dx() != 64 {
		t.Fatalf("stored width = %d, want 64", decoded.Bounds().Dx())
	}
}

func TestUploadRejectsGarbage(t *testing.T) {
	service := New(newFakeRepository(), nil)

	if _, err := service.Upload(userContext(7), nil); !errors.Is(err, domainavatar.ErrEmptyImage) {
		t.Fatalf("empty upload = %v, want empty image", err)
	}
	if _, err := service.Upload(userContext(7), []byte("not an image")); !errors.Is(err, domainavatar.ErrUnsupportedImage) {
		t.Fatalf("garbage upload = %v, want unsupported image", err)
	}
	oversized := make([]byte, domainavatar.MaxUploadBytes+1)
	if _, err := service.Upload(userContext(7), oversized); !errors.Is(err, domainavatar.ErrImageTooLarge) {
		t.Fatalf("oversized upload = %v, want too large", err)
	}
}

func TestUploadRequiresAnAccount(t *testing.T) {
	service := New(newFakeRepository(), nil)

	if _, err := service.Upload(userContext(0), samplePNG(t, 10, 10)); !errors.Is(err, domainavatar.ErrNoAccount) {
		t.Fatalf("anonymous upload = %v, want no account", err)
	}
	if _, err := service.Upload(context.Background(), samplePNG(t, 10, 10)); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("unauthenticated upload = %v, want unauthorized", err)
	}
}

func TestRemoveAndRead(t *testing.T) {
	repo := newFakeRepository()
	service := New(repo, nil)
	ctx := userContext(7)

	if _, err := service.Upload(ctx, samplePNG(t, 120, 120)); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if _, err := service.ByUserID(ctx, 7); err != nil {
		t.Fatalf("read own avatar: %v", err)
	}
	if _, err := service.ByUserID(ctx, 8); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("read missing avatar = %v, want not found", err)
	}
	if err := service.Remove(ctx); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := service.Remove(ctx); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second remove = %v, want not found", err)
	}
}

func TestServiceWithoutStorage(t *testing.T) {
	repo := newFakeRepository()
	repo.ready = domain.ErrUnavailable
	service := New(repo, nil)

	if _, err := service.Upload(userContext(7), samplePNG(t, 10, 10)); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("upload = %v, want unavailable", err)
	}
	if _, err := service.ByUserID(userContext(7), 7); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("read = %v, want unavailable", err)
	}
}
