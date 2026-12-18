package hostupdate

import "testing"

func TestCompareVersions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		left, right string
		want        int
	}{
		{"1.0.2", "1.0.1", 1},
		{"v1.0.1", "1.0.1", 0},
		{"1.0.1", "1.1.0", -1},
		{"1.0", "1.0.0", 0},
		{"2.0.0-beta.1", "1.99.99", 1},
	}
	for _, test := range tests {
		got, err := CompareVersions(test.left, test.right)
		if err != nil {
			t.Fatalf("CompareVersions(%q, %q): %v", test.left, test.right, err)
		}
		if got != test.want {
			t.Fatalf("CompareVersions(%q, %q) = %d, want %d", test.left, test.right, got, test.want)
		}
	}
}

func TestSnapshotIDRejectsTraversal(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"", "../etc", "a/b", "a..b", "snapshot id"} {
		if ValidSnapshotID(id) {
			t.Fatalf("ValidSnapshotID(%q) = true", id)
		}
	}
	if !ValidSnapshotID("20261218-120000-1.0.1-42") {
		t.Fatal("valid snapshot id rejected")
	}
}
