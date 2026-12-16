package avatar

import (
	"time"

	"epsgen/internal/domain"
)

const (
	Size           = 400
	MaxUploadBytes = 5 << 20
)

type Avatar struct {
	UserID    int64
	MIME      string
	Image     []byte
	UpdatedAt time.Time
}

func (a Avatar) Empty() bool {
	return len(a.Image) == 0
}

var (
	ErrEmptyImage       = domain.Invalid("image body is required")
	ErrUnsupportedImage = domain.Invalid("only PNG, JPEG and GIF images are supported")
	ErrImageTooLarge    = domain.Invalid("image must not exceed 5 MB")
	ErrNoAccount        = domain.New(domain.KindUnavailable, "profile_unavailable",
		"avatars require an authenticated account")
)
