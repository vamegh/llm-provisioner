package sys

import (
	"strings"
	"testing"
)

// RunAsBuilderIn runs in the folder and keeps the end of the output for the error message.
func TestRunAsBuilderInTail(t *testing.T) {
	dir := t.TempDir()
	cmdline, tail, err := RunAsBuilderIn(dir, []string{"X=1"}, "sh", "-c", `pwd; for i in $(seq 1 60); do echo line$i; done; echo "fatal: no tag $X" >&2; exit 3`)
	if err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("err %v", err)
	}
	if !strings.HasPrefix(cmdline, "sh -c") || strings.Contains(tail, "line20\n") || !strings.Contains(tail, "line60") || !strings.HasSuffix(tail, "fatal: no tag 1") {
		t.Fatalf("cmdline %q tail:\n%s", cmdline, tail)
	}
	if n := len(strings.Split(tail, "\n")); n != 40 {
		t.Fatalf("%d lines kept", n)
	}
}
