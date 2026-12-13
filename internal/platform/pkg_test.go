package platform

import "testing"

// Apply leaves installed packages at their version: only the missing ones go to the package manager.
func TestMissingPkgs(t *testing.T) {
	have := map[string]bool{"a": true}
	if l := missingPkgs(func(p string) bool { return have[p] }, []string{"a", "b"}); len(l) != 1 || l[0] != "b" {
		t.Fatalf("%v", l)
	}
}
