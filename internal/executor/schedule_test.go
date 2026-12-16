package executor

import (
	"testing"
	"time"
)

func TestParseDayMinutes(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"00:00", 0, true},
		{"09:30", 570, true},
		{" 19:00 ", 1140, true},
		{"23:59", 1439, true},
		{"24:00", 0, false},
		{"09:60", 0, false},
		{"9", 0, false},
		{"", 0, false},
		{"ab:cd", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseDayMinutes(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Fatalf("parseDayMinutes(%q) = (%d,%t), want (%d,%t)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestCompileScheduleScale(t *testing.T) {

	windows := compileSchedule(&Schedule{Windows: []ScheduleWindow{
		{Start: "19:00", End: "09:00", TargetEPS: 100, TZ: "UTC"},
	}}, 10000)
	if len(windows) != 1 {
		t.Fatalf("compileSchedule returned %d windows, want 1", len(windows))
	}
	if !windows[0].wrap {
		t.Fatalf("window 19:00-09:00 should wrap past midnight")
	}
	if got := windows[0].scale; got < 0.0099 || got > 0.0101 {
		t.Fatalf("scale = %f, want ~0.01", got)
	}
}

func TestCompileScheduleClampsAndSkips(t *testing.T) {

	windows := compileSchedule(&Schedule{Windows: []ScheduleWindow{
		{Start: "00:00", End: "12:00", TargetEPS: 999999, TZ: "UTC"},
		{Start: "bad", End: "12:00", TargetEPS: 10, TZ: "UTC"},
		{Start: "01:00", End: "02:00", TargetEPS: -5, TZ: "UTC"},
	}}, 100)
	if len(windows) != 1 {
		t.Fatalf("compileSchedule returned %d windows, want 1", len(windows))
	}
	if windows[0].scale != 1.0 {
		t.Fatalf("scale = %f, want clamp to 1.0", windows[0].scale)
	}
}

func TestCompileScheduleEmpty(t *testing.T) {
	if compileSchedule(nil, 100) != nil {
		t.Fatalf("nil schedule should compile to nil")
	}
	if compileSchedule(&Schedule{}, 100) != nil {
		t.Fatalf("empty schedule should compile to nil")
	}
}

func TestParseUTCOffset(t *testing.T) {
	cases := []struct {
		in     string
		ok     bool
		offset int
	}{
		{"UTC", true, 0},
		{"UTC+0", true, 0},
		{"UTC+00:00", true, 0},
		{"UTC+3", true, 3 * 3600},
		{"UTC+03:00", true, 3 * 3600},
		{"GMT-5", true, -5 * 3600},
		{"UTC+05:30", true, 5*3600 + 30*60},
		{"utc-3", true, -3 * 3600},
		{"UTC+15", false, 0},
		{"Europe/Moscow", false, 0},
		{"", false, 0},
	}
	for _, tc := range cases {
		loc, ok := parseUTCOffset(tc.in)
		if ok != tc.ok {
			t.Fatalf("parseUTCOffset(%q) ok = %t, want %t", tc.in, ok, tc.ok)
		}
		if !ok {
			continue
		}
		_, got := time.Now().In(loc).Zone()
		if got != tc.offset {
			t.Fatalf("parseUTCOffset(%q) offset = %d, want %d", tc.in, got, tc.offset)
		}
	}
}

func TestResolveLocationFallbacks(t *testing.T) {
	if loc := resolveLocation("UTC+3"); loc == nil {
		t.Fatal("offset should resolve")
	}
	if loc, err := time.LoadLocation("Europe/Moscow"); err == nil {
		if got := resolveLocation("Europe/Moscow"); got.String() != loc.String() {
			t.Fatalf("IANA name should still resolve, got %q", got.String())
		}
	}
	if got := resolveLocation("not-a-zone"); got != time.Local {
		t.Fatalf("garbage TZ should fall back to local, got %q", got.String())
	}
}

func TestScheduleScaleAt(t *testing.T) {
	utc := time.UTC
	at := func(hour, min int) time.Time {
		return time.Date(2026, 6, 16, hour, min, 0, 0, utc)
	}

	night := compileSchedule(&Schedule{Windows: []ScheduleWindow{
		{Start: "19:00", End: "09:00", TargetEPS: 100, TZ: "UTC"},
	}}, 10000)

	cases := []struct {
		name string
		t    time.Time
		want float64
	}{
		{"before window (12:00)", at(12, 0), 1.0},
		{"start edge (19:00)", at(19, 0), 0.01},
		{"late night (23:30)", at(23, 30), 0.01},
		{"after midnight (03:00)", at(3, 0), 0.01},
		{"just before end (08:59)", at(8, 59), 0.01},
		{"end edge exclusive (09:00)", at(9, 0), 1.0},
	}
	for _, tc := range cases {
		got := scheduleScaleAt(night, tc.t)
		if diff := got - tc.want; diff < -0.0001 || diff > 0.0001 {
			t.Fatalf("%s: scheduleScaleAt = %f, want %f", tc.name, got, tc.want)
		}
	}

	if got := scheduleScaleAt(nil, at(20, 0)); got != 1.0 {
		t.Fatalf("nil windows should yield 1.0, got %f", got)
	}
}

func TestScheduleScaleAtOverlapTakesMostRestrictive(t *testing.T) {
	utc := time.UTC
	windows := compileSchedule(&Schedule{Windows: []ScheduleWindow{
		{Start: "08:00", End: "20:00", TargetEPS: 5000, TZ: "UTC"},
		{Start: "12:00", End: "13:00", TargetEPS: 1000, TZ: "UTC"},
	}}, 10000)

	noon := time.Date(2026, 6, 16, 12, 30, 0, 0, utc)
	if got := scheduleScaleAt(windows, noon); got < 0.0999 || got > 0.1001 {
		t.Fatalf("overlap at 12:30 = %f, want ~0.10 (most restrictive)", got)
	}

	morning := time.Date(2026, 6, 16, 9, 0, 0, 0, utc)
	if got := scheduleScaleAt(windows, morning); got < 0.4999 || got > 0.5001 {
		t.Fatalf("at 09:00 = %f, want ~0.50", got)
	}
}
