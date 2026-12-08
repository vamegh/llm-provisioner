package config

import (
	"path/filepath"
	"strings"
	"testing"

	"llm-provisioner/internal/sys"
)

func TestChanges(t *testing.T) {
	a := Defaults().Settings
	b := Defaults().Settings
	if c := Changes(a, b); len(c) != 0 {
		t.Fatalf("no change expected, got %v", c)
	}
	b.Port = 8080
	b.ModelCatalog = append([]Model(nil), a.ModelCatalog...)
	b.ModelCatalog[3].Install = true
	b.ModelCatalog[0].ContextSize = 131072
	got := joinLines(Changes(a, b))
	for _, want := range []string{"port: 13305 -> 8080", "model " + a.ModelCatalog[3].ID + " install: false -> true",
		"model " + a.ModelCatalog[0].ID + " context_size: added (131072)"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if n := len(strings.Split(got, "\n")); n != 3 {
		t.Errorf("want 3 changes, got %d:\n%s", n, got)
	}
}

// The applied settings survive a write / read of the state file, next to the other values.
func TestStateRoundTrip(t *testing.T) {
	sys.StatePath = filepath.Join(t.TempDir(), "state.json")
	sys.StateSet("rocm_series", "10.2")
	o := Defaults()
	RecordApplied(o)
	if sys.StateGet("rocm_series") != "10.2" {
		t.Fatal("value lost")
	}
	o.Port = 1
	ShowChanges(o) // prints "port: 13305 -> 1"
	if sys.StateApplied() == nil {
		t.Fatal("applied settings lost")
	}
}

func joinLines(l []string) string { return strings.Join(l, "\n") }
