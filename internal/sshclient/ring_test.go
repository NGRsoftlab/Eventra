package sshclient

import "testing"

func TestByteRingKeepsEverythingWithinCapacity(t *testing.T) {
	ring := newByteRing(16)
	ring.Write([]byte("abc"))
	ring.Write([]byte("def"))

	if got := string(ring.Snapshot()); got != "abcdef" {
		t.Fatalf("snapshot = %q, want %q", got, "abcdef")
	}
	if ring.Truncated() {
		t.Fatal("ring reported truncation while still under capacity")
	}
}

func TestByteRingKeepsTailWhenItOverflows(t *testing.T) {
	ring := newByteRing(8)
	ring.Write([]byte("12345"))
	ring.Write([]byte("67890"))

	if got := string(ring.Snapshot()); got != "34567890" {
		t.Fatalf("snapshot = %q, want %q", got, "34567890")
	}
	if !ring.Truncated() {
		t.Fatal("ring did not report truncation after overflowing")
	}
}

func TestByteRingHandlesChunkLargerThanCapacity(t *testing.T) {
	ring := newByteRing(4)
	ring.Write([]byte("abcdefghij"))

	if got := string(ring.Snapshot()); got != "ghij" {
		t.Fatalf("snapshot = %q, want %q", got, "ghij")
	}
	if !ring.Truncated() {
		t.Fatal("ring did not report truncation")
	}
}

func TestByteRingWrapsRepeatedly(t *testing.T) {
	ring := newByteRing(5)
	for _, chunk := range []string{"ab", "cd", "ef", "gh"} {
		ring.Write([]byte(chunk))
	}
	if got := string(ring.Snapshot()); got != "defgh" {
		t.Fatalf("snapshot = %q, want %q", got, "defgh")
	}
}

func TestByteRingEmptySnapshot(t *testing.T) {
	if got := newByteRing(8).Snapshot(); got != nil {
		t.Fatalf("snapshot = %q, want nil", got)
	}
}
