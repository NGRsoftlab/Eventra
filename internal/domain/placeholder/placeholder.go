package placeholder

import (
	"encoding/json"
	"strings"
	"time"

	"epsgen/internal/domain"
	"epsgen/internal/render"
)

const DefaultCategory = "Custom"

const defaultDescription = "Custom placeholder generation rule."

type Rule struct {
	ID          int64
	Name        string
	Category    string
	Description string
	Rule        json.RawMessage
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type Placeholder struct {
	ID          int64
	Name        string
	Token       string
	Category    string
	Description string
	Example     string
	Local       bool
	Rule        json.RawMessage
}

type Overrides struct {
	Parsed   map[string]any
	Compiled render.CompiledOverrides
}

var (
	ErrNameRequired = domain.Invalid("name is required")
	ErrNameCharset  = domain.Invalid("name must contain only [A-Za-z0-9_.+-]")
	ErrRuleRequired = domain.Invalid("rule is required")
)

func Catalog() []Placeholder {
	system := render.Placeholders()
	items := make([]Placeholder, 0, len(system))
	for _, item := range system {
		items = append(items, Placeholder{
			Name:        item.Name,
			Token:       item.Token,
			Category:    item.Category,
			Description: item.Description,
			Example:     item.Example,
			Local:       true,
		})
	}
	return items
}

func (r Rule) Describe() Placeholder {
	item := Placeholder{
		ID:          r.ID,
		Name:        r.Name,
		Token:       "{" + r.Name + "}",
		Category:    strings.TrimSpace(r.Category),
		Description: strings.TrimSpace(r.Description),
		Local:       false,
		Rule:        append(json.RawMessage(nil), r.Rule...),
	}
	if item.Category == "" {
		item.Category = DefaultCategory
	}
	if item.Description == "" {
		item.Description = defaultDescription
	}
	item.Example = r.Example(1)
	if strings.TrimSpace(item.Example) == "" {
		item.Example = r.Name
	}
	return item
}

func (r Rule) Example(seed int64) string {
	var parsed any
	if err := json.Unmarshal(r.Rule, &parsed); err != nil {
		return ""
	}
	generator := render.NewWithOverrides(seed, render.CompileOverrides(map[string]any{r.Name: parsed}))
	return generator.Value(r.Name)
}

func Validate(name string, raw json.RawMessage) (Rule, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Rule{}, ErrNameRequired
	}
	if !ValidName(name) {
		return Rule{}, ErrNameCharset
	}
	if len(raw) == 0 {
		return Rule{}, ErrRuleRequired
	}
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Rule{}, domain.Invalid("rule: %s", err.Error())
	}
	if err := render.ValidateOverrideRules(map[string]any{name: parsed}); err != nil {
		return Rule{}, domain.Invalid("%s", err.Error())
	}
	normalized, err := json.Marshal(parsed)
	if err != nil {
		return Rule{}, domain.Invalid("rule: %s", err.Error())
	}
	return Rule{Name: name, Rule: normalized}, nil
}

func ValidName(name string) bool {
	if strings.TrimSpace(name) == "" {
		return false
	}
	for index := 0; index < len(name); index++ {
		char := name[index]
		switch {
		case char >= 'a' && char <= 'z':
		case char >= 'A' && char <= 'Z':
		case char >= '0' && char <= '9':
		case char == '_' || char == '.' || char == '-' || char == '+':
		default:
			return false
		}
	}
	return true
}

func Compile(rules []Rule) (Overrides, error) {
	parsed := make(map[string]any, len(rules))
	for _, rule := range rules {
		var value any
		if err := json.Unmarshal(rule.Rule, &value); err != nil {
			return Overrides{}, domain.Internal(err)
		}
		parsed[rule.Name] = value
	}
	return Overrides{Parsed: parsed, Compiled: render.CompileOverrides(parsed)}, nil
}
