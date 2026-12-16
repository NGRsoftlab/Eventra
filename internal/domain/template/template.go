package template

import (
	"cmp"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"epsgen/internal/domain"
)

const (
	MaxDescriptionLength = 500
	MaxPCAPBytes         = 64 << 20
)

const (
	KindEvent   = "event"
	KindTraffic = "traffic"
)

type Template struct {
	ID          int64
	Name        string
	Group       string
	Kind        string
	Description string
	Body        string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type Summary struct {
	ID          int64
	Name        string
	Group       string
	Kind        string
	Description string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

var (
	ErrNameRequired       = domain.Invalid("name is required")
	ErrGroupRequired      = domain.Invalid("group is required")
	ErrBodyRequired       = domain.Invalid("body is required")
	ErrDescriptionTooLong = domain.Invalid("description must be at most %d characters", MaxDescriptionLength)
	ErrKindInvalid        = domain.Invalid("kind must be %q or %q", KindEvent, KindTraffic)
	ErrPCAPRequired       = domain.New(domain.KindInvalid, "pcap_required", "pcap file is required")
	ErrPCAPTooLarge       = domain.New(domain.KindInvalid, "pcap_too_large", fmt.Sprintf("pcap file must be at most %d MiB", MaxPCAPBytes>>20))
)

func InvalidPCAP(err error) error {
	return domain.New(domain.KindInvalid, "pcap_invalid", err.Error())
}

func NameConflict(name string) error {
	return domain.New(domain.KindConflict, "name_conflict",
		fmt.Sprintf("template with name %q already exists; either delete it first or pick another name", name))
}

func WrongKind(name string, want string) error {
	return domain.New(domain.KindInvalid, "template_kind_mismatch",
		fmt.Sprintf("template %q is not of kind %q", name, want))
}

func NormalizeKind(kind string) (string, error) {
	switch kind = strings.ToLower(strings.TrimSpace(kind)); kind {
	case "", KindEvent:
		return KindEvent, nil
	case KindTraffic:
		return KindTraffic, nil
	}
	return "", ErrKindInvalid
}

func New(name string, group string, kind string, description string, body string) (Template, error) {
	name = strings.TrimSpace(name)
	group = strings.TrimSpace(group)
	description = strings.TrimSpace(description)
	if name == "" {
		return Template{}, ErrNameRequired
	}
	if group == "" {
		return Template{}, ErrGroupRequired
	}
	if body == "" {
		return Template{}, ErrBodyRequired
	}
	if utf8.RuneCountInString(description) > MaxDescriptionLength {
		return Template{}, ErrDescriptionTooLong
	}
	if strings.TrimSpace(kind) != "" {
		var err error
		if kind, err = NormalizeKind(kind); err != nil {
			return Template{}, err
		}
	}
	return Template{Name: name, Group: group, Kind: kind, Description: description, Body: body}, nil
}

func (t Template) Is(kind string) bool {
	return cmp.Or(t.Kind, KindEvent) == kind
}

func Filter(items []Summary, kind string, group string) []Summary {
	group = strings.TrimSpace(group)
	kind = strings.ToLower(strings.TrimSpace(kind))
	if group == "" && kind == "" {
		return items
	}
	result := make([]Summary, 0, len(items))
	for _, item := range items {
		if kind != "" && cmp.Or(item.Kind, KindEvent) != kind {
			continue
		}
		if group != "" && !strings.EqualFold(item.Group, group) {
			continue
		}
		result = append(result, item)
	}
	return result
}
