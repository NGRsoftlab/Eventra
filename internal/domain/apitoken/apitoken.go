package apitoken

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"epsgen/internal/domain"
)

const (
	SecretPrefix    = "eps_"
	SecretBytes     = 32
	HintLength      = 12
	MaxPerUser      = 20
	MaxNameLength   = 100
	MaxTTLDays      = 365
	MaxRequestBytes = 4 << 10
	TouchInterval   = time.Minute
)

type Token struct {
	ID          int64
	OwnerUserID int64
	Name        string
	Hint        string
	ExpiresAt   *time.Time
	LastUsedAt  *time.Time
	CreatedAt   time.Time
}

func (t Token) Expired(now time.Time) bool {
	return t.ExpiresAt != nil && !t.ExpiresAt.After(now)
}

func (t Token) NeedsTouch(now time.Time) bool {
	return t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) >= TouchInterval
}

type Issued struct {
	Token  Token
	Secret string
}

var (
	ErrNameRequired = domain.Invalid("token name is required")
	ErrNameTooLong  = domain.Invalid("token name must not exceed %d characters", MaxNameLength)
	ErrInvalidTTL   = domain.Invalid("expires_in_days must be between 0 and %d", MaxTTLDays)
	ErrLimitReached = domain.New(domain.KindConflict, "api_token_limit",
		fmt.Sprintf("a user may keep at most %d access tokens", MaxPerUser))
	ErrNoAccount = domain.New(domain.KindUnavailable, "api_tokens_unavailable",
		"access tokens require an authenticated account")
)

func New(ownerUserID int64, name string, ttlDays int, now time.Time) (Token, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Token{}, ErrNameRequired
	}
	if utf8.RuneCountInString(name) > MaxNameLength {
		return Token{}, ErrNameTooLong
	}
	if ttlDays < 0 || ttlDays > MaxTTLDays {
		return Token{}, ErrInvalidTTL
	}
	token := Token{OwnerUserID: ownerUserID, Name: name}
	if ttlDays > 0 {
		expires := now.UTC().Add(time.Duration(ttlDays) * 24 * time.Hour)
		token.ExpiresAt = &expires
	}
	return token, nil
}

func Generate() (string, error) {
	buffer := make([]byte, SecretBytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return SecretPrefix + base64.RawURLEncoding.EncodeToString(buffer), nil
}

func Hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func Hint(secret string) string {
	if len(secret) <= HintLength {
		return secret
	}
	return secret[:HintLength]
}

func Plausible(secret string) bool {
	return strings.HasPrefix(secret, SecretPrefix) && len(secret) > len(SecretPrefix)
}
