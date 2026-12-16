package template

import "testing"

func TestNewKind(t *testing.T) {
	for input, want := range map[string]string{"": "", "event": KindEvent, " Traffic ": KindTraffic} {
		item, err := New("a", "g", input, "", "x")
		if err != nil || item.Kind != want {
			t.Fatalf("New(kind %q) = %q, %v", input, item.Kind, err)
		}
	}
	if _, err := New("a", "g", "icap", "", "x"); err == nil {
		t.Fatal("unknown kind must be rejected")
	}
	if !(Template{}).Is(KindEvent) || (Template{}).Is(KindTraffic) {
		t.Fatal("a template without kind is an event template")
	}
}

func TestFilterByKindAndGroup(t *testing.T) {
	items := []Summary{
		{Name: "a", Group: "mail", Kind: KindEvent},
		{Name: "b", Group: "mail", Kind: KindTraffic},
		{Name: "c", Group: "dns", Kind: KindTraffic},
		{Name: "d", Group: "mail"},
	}
	names := func(list []Summary) string {
		result := ""
		for _, item := range list {
			result += item.Name
		}
		return result
	}
	for _, tc := range []struct{ kind, group, want string }{
		{"", "", "abcd"},
		{"traffic", "", "bc"},
		{"event", "MAIL", "ad"},
		{"traffic", "mail", "b"},
	} {
		if got := names(Filter(items, tc.kind, tc.group)); got != tc.want {
			t.Errorf("Filter(%q, %q) = %q, want %q", tc.kind, tc.group, got, tc.want)
		}
	}
}
