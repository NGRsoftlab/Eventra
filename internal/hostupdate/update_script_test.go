package hostupdate

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestSnapshotRestoreKeepsRequestedIDAfterSafetySnapshot(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is not available")
	}

	appliedFile := filepath.Join(t.TempDir(), "applied")
	scriptPath := filepath.Join("..", "..", "deploy", "deb", "root", "usr", "lib", "epsgen", "update.sh")
	harness := `
set -eu
applied_file="$2"
. "$1"
require_root() { :; }
require_docker() { :; }
snapshot_valid_id() { return 0; }
snapshot_verify() { return 0; }
snapshot_create() {
  id="20261218-145315-1.1.1-114968"
  printf '%s\n' "$id" > "$4"
}
snapshot_apply() { printf '%s\n' "$1" > "$applied_file"; }
snapshot_restore_internal "20261218-130731-1.0.1-20994"
`
	cmd := exec.Command(shell, "-c", harness, "sh", filepath.ToSlash(scriptPath), filepath.ToSlash(appliedFile))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("snapshot restore harness: %v\n%s", err, output)
	}

	applied, err := os.ReadFile(appliedFile)
	if err != nil {
		t.Fatal(err)
	}
	const requested = "20261218-130731-1.0.1-20994\n"
	if string(applied) != requested {
		t.Fatalf("applied snapshot = %q, want %q", applied, requested)
	}
}
