package loadjob

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDeltaComparesRuns(t *testing.T) {
	previous := Run{
		RuntimeJobID: "r1",
		Sent:         1000,
		Errors:       10,
		Dropped:      5,
		StartedAt:    time.Unix(0, 0),
		StoppedAt:    time.Unix(100, 0),
	}
	current := Run{
		RuntimeJobID: "r2",
		Sent:         1200,
		Errors:       5,
		Dropped:      5,
		StartedAt:    time.Unix(200, 0),
		StoppedAt:    time.Unix(290, 0),
	}

	delta := Delta(current, previous)
	if delta.SentPct != 20 {
		t.Errorf("SentPct = %v, want 20", delta.SentPct)
	}
	if delta.ErrorsPct != -50 {
		t.Errorf("ErrorsPct = %v, want -50", delta.ErrorsPct)
	}
	if delta.DroppedPct != 0 {
		t.Errorf("DroppedPct = %v, want 0", delta.DroppedPct)
	}
	if delta.DurationPct != -10 {
		t.Errorf("DurationPct = %v, want -10", delta.DurationPct)
	}
	if delta.PreviousRuntimeJobID != "r1" {
		t.Errorf("PreviousRuntimeJobID = %v, want r1", delta.PreviousRuntimeJobID)
	}
}

func TestDeltaFromZero(t *testing.T) {
	delta := Delta(Run{Sent: 500}, Run{})
	if delta.SentPct != 100 {
		t.Errorf("SentPct from zero = %v, want 100", delta.SentPct)
	}
	if delta.ErrorsPct != 0 {
		t.Errorf("ErrorsPct zero to zero = %v, want 0", delta.ErrorsPct)
	}
}

func TestRuntimeIDsAreStablePerJobAndUniquePerRestart(t *testing.T) {
	job := Job{ID: 7, Name: "demo"}
	at := time.Date(2026, 4, 26, 10, 0, 0, 0, time.UTC)

	first := NewRuntimeID(job, at)
	if !strings.HasPrefix(first, "loadjob-7-run-") {
		t.Fatalf("runtime id = %q, want the loadjob-7 prefix", first)
	}
	if second := NewRuntimeID(job, at); second != first {
		t.Fatalf("runtime id is not stable for the same instant: %q vs %q", first, second)
	}
	if next := NextRuntimeID(job, first, at); next == first {
		t.Fatalf("restart reused the previous runtime id %q", next)
	}
	if generation := RuntimeGeneration(first); generation == "" || strings.Contains(generation, "loadjob") {
		t.Fatalf("generation = %q", generation)
	}
}

func TestRuntimeIDIsEmptyWithoutIdentity(t *testing.T) {
	if id := NewRuntimeID(Job{}, time.Now()); id != "" {
		t.Fatalf("runtime id = %q, want empty", id)
	}
}

func TestNewFolderValidatesTheName(t *testing.T) {
	if _, err := NewFolder(strings.Repeat("я", MaxFolderNameRunes)); err != nil {
		t.Fatalf("a name of exactly %d runes must pass: %v", MaxFolderNameRunes, err)
	}
	if _, err := NewFolder(strings.Repeat("я", MaxFolderNameRunes+1)); !errors.Is(err, ErrFolderNameTooLong) {
		t.Fatalf("too long name = %v", err)
	}
}

func TestNormalizeMoveDropsDuplicates(t *testing.T) {
	ids, err := NormalizeMove([]int64{3, 1, 3})
	if err != nil || len(ids) != 2 || ids[0] != 3 || ids[1] != 1 {
		t.Fatalf("ids = %v, err = %v", ids, err)
	}
	if _, err := NormalizeMove([]int64{0}); err == nil {
		t.Fatal("a zero job id must be refused")
	}
}
