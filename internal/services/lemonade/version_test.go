package lemonade

import (
	"testing"

	"llm-provisioner/internal/sys"
)

// The version in the output of "lemonade --version" is found, and only versions older than MinRegisterVersion
// are refused.
func TestRegisterVersion(t *testing.T) {
	if v := versionRe.FindString("lemonade version 11.8.1\n"); v != "11.8.1" {
		t.Fatalf("got %q", v)
	}
	for v, tooOld := range map[string]bool{"11.8.1": true, "2026.50.1": true, "2026.50.2": false, "2026.51.0": false, "2027.1.0": false} {
		if got := sys.VersionLess(v, MinRegisterVersion); got != tooOld {
			t.Errorf("%s: too old = %v, want %v", v, got, tooOld)
		}
	}
}

// Apply removes the options of user.* models Lemonade no longer has; listed models (with or without "user.") and
// registry models keep theirs.
func TestStaleOptionKeys(t *testing.T) {
	d := map[string]any{"user.gone": 1, "user.kept": 1, "user.Default": 1, "gemma4-it-e4b-FLM": 1}
	got := staleOptionKeys(d, map[string]bool{"kept": true, "user.Default": true})
	if len(got) != 1 || got[0] != "user.gone" {
		t.Fatalf("%v", got)
	}
}
