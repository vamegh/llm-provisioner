package lemonade

import (
	"strings"
	"testing"
)

// The backend states come from system-info's recipes; ready means installed without a missing setup step.
func TestParseBackendStates(t *testing.T) {
	b := []byte(`{"recipes": {"gufo": {"backends": {"rocm": {"state": "installable", "action": "lemonade backends install gufo:rocm"}}},
		"llamacpp": {"backends": {"nathanw": {"state": "installed", "version": "vulkan-radv-performance@4cb3f2ecd834"},
		"halobox": {"state": "action_required", "message": "crun is missing", "action": "sudo apt install crun"}}}}}`)
	st, err := parseBackendStates(b)
	if err != nil {
		t.Fatal(err)
	}
	if st["gufo:rocm"].Ready() || !st["llamacpp:nathanw"].Ready() || st["llamacpp:halobox"].Ready() || st["llamacpp:halobox"].Action != "sudo apt install crun" {
		t.Fatalf("%+v", st)
	}
	if _, err := parseBackendStates([]byte("<html>")); err == nil {
		t.Fatal("no error for a non-JSON answer")
	}
}

// Only the engines setup installed and that are no longer ticked are removed.
func TestEnginesToRemove(t *testing.T) {
	got := enginesToRemove([]string{"gufo"}, map[string]string{"gufo": "1", "halogen": "1", "ds4": ""})
	if strings.Join(got, ",") != "halogen" {
		t.Fatalf("%v", got)
	}
}
