package sys

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Writing a file keeps the 5 newest backups, recorded in the state file; older ones (also those of earlier
// versions) are deleted.
func TestBackupKeepsFive(t *testing.T) {
	dir := t.TempDir()
	StatePath = filepath.Join(dir, "state.json")
	f := filepath.Join(dir, "config.yaml")
	_ = os.WriteFile(f, []byte("v0"), 0644)
	for i := 0; i < 3; i++ { // left by an earlier version
		_ = os.WriteFile(f+".bak-llmprov-2026010100000"+string(rune('0'+i)), []byte("old"), 0644)
	}
	for i := 1; i <= 4; i++ {
		Backup(f)
		time.Sleep(1100 * time.Millisecond) // a new time stamp
	}
	l, _ := filepath.Glob(f + ".bak-llmprov-*")
	if len(l) != KeepBackups {
		t.Fatalf("%d backups: %v", len(l), l)
	}
	if FileExists(f+".bak-llmprov-20260101000000") || FileExists(f+".bak-llmprov-20260101000001") {
		t.Fatal("the oldest backups were kept")
	}
	var rec []string
	_ = json.Unmarshal([]byte(StateGet("backups:"+f)), &rec)
	if len(rec) != KeepBackups || rec[len(rec)-1] != l[len(l)-1] {
		t.Fatalf("state %v, files %v", rec, l)
	}
}
