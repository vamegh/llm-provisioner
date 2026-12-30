package sys

import (
	"os"
	"path/filepath"
	"testing"
)

// TestStateCache: a value set is read back at once, and a file changed by another process is read again.
func TestStateCache(t *testing.T) {
	old := StatePath
	StatePath = filepath.Join(t.TempDir(), "state.json")
	defer func() { StatePath = old }()
	StateSet("a", "1")
	if StateGet("a") != "1" {
		t.Fatal("first value")
	}
	StateSet("a", "2")
	if StateGet("a") != "2" {
		t.Fatal("value set again")
	}
	if err := os.WriteFile(StatePath, []byte(`{"values":{"a":"other process"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	if StateGet("a") != "other process" {
		t.Fatalf("file written by another process: %q", StateGet("a"))
	}
}
