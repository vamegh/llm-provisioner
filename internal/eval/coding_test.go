package eval

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Every hidden test passes on the reference solution (testdata/ref) and the stub passes fewer than half of the cases.
func TestCodingTasks(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go toolchain")
	}
	tasks := Tasks()
	if len(tasks) != 10 {
		t.Fatalf("%d tasks, want 10", len(tasks))
	}
	total := 0
	for _, tk := range tasks {
		ref, err := os.ReadFile(filepath.Join("testdata", "ref", tk.Name+".go"))
		if err != nil {
			t.Fatalf("%s: no reference solution: %v", tk.Name, err)
		}
		r := RunTests(t.TempDir(), tk, string(ref), nil)
		if r.Total < 10 || r.Passed != r.Total {
			t.Errorf("%s: reference passes %d of %d cases (want all, at least 10):\n%s", tk.Name, r.Passed, r.Total, r.Output)
		}
		s := RunTests(t.TempDir(), tk, tk.Stub, nil)
		if s.Total != r.Total || s.Passed*2 >= s.Total {
			t.Errorf("%s: stub passes %d of %d cases (want fewer than half of %d)", tk.Name, s.Passed, s.Total, r.Total)
		}
		if !strings.Contains(CodingPrompt(tk), tk.Spec) {
			t.Errorf("%s: the prompt lacks the spec", tk.Name)
		}
		total += r.Total
	}
	t.Logf("coding test: %d cases", total)
	bad := RunTests(t.TempDir(), tasks[0], "package task\n\nfunc ParseRanges(s string) ([]int, error) { return nil, nil", nil)
	if bad.Passed != 0 || bad.Total != CaseCount(tasks[0]) || !strings.Contains(bad.Output, "task.go") {
		t.Errorf("a file that does not compile: %+v", bad)
	}
	// a file that panics in the first case: the total stays the full case count
	panics := "package task\n\nfunc ParseRanges(s string) ([]int, error) { panic(\"boom\") }\n"
	if p := RunTests(t.TempDir(), tasks[0], panics, nil); p.Passed != 0 || p.Total != CaseCount(tasks[0]) {
		t.Errorf("a file that panics: passed %d of %d (want 0 of %d)", p.Passed, p.Total, CaseCount(tasks[0]))
	}
}

func TestExtractCode(t *testing.T) {
	a := "Here:\n```go\npackage main\n```\nand the file:\n```go\npackage task\n\nfunc F() {}\n```\nDone."
	if c := ExtractCode(a); !strings.HasPrefix(c, "package task") {
		t.Fatalf("got %q", c)
	}
	if ExtractCode("no code") != "" {
		t.Fatal("found code in an answer without a block")
	}
}
