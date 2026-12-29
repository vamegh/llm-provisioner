package eval

import (
	"bufio"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// The coding test: 10 small Go tasks, each a spec, a stub and a hidden test file with a fixed number of cases
// (subtests). The model gets the spec and the stub and answers with the whole file; eval runs the hidden tests.

//go:embed tasks
var taskFS embed.FS

// Task is one coding task.
type Task struct {
	Name, Spec, Stub, Test string
}

// Tasks returns the coding tasks in order.
func Tasks() []Task {
	dirs, _ := fs.ReadDir(taskFS, "tasks")
	var out []Task
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		rd := func(f string) string { b, _ := taskFS.ReadFile(path.Join("tasks", d.Name(), f)); return string(b) }
		out = append(out, Task{Name: d.Name(), Spec: rd("spec.md"), Stub: rd("stub.go.txt"), Test: rd("test.go.txt")})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// CodingPrompt is the first request for a task.
func CodingPrompt(t Task) string {
	return "Write a Go file for package `task` that implements the following. Use only the Go standard library.\n\n" +
		t.Spec + "\nStart from this file:\n\n```go\n" + t.Stub + "```\n\n" +
		"Answer with the complete file task.go in one ```go code block. The file is tested with hidden unit tests."
}

// RetryPrompt is the second request: the first answer failed some tests.
func RetryPrompt(t Task, code, output string) string {
	if len(output) > 6000 {
		output = output[:6000] + "\n... (cut)"
	}
	return CodingPrompt(t) + "\n\nYour previous file was:\n\n```go\n" + code + "\n```\n\nThe hidden tests failed with this output:\n\n```\n" +
		output + "\n```\n\nFix the file. Answer with the complete corrected task.go in one ```go code block."
}

var goBlockRe = regexp.MustCompile("(?s)```(?:go|golang)?[ \t]*\n(.*?)```")

// ExtractCode returns the last Go code block of an answer that declares package task ("" when there is none).
func ExtractCode(answer string) string {
	m := goBlockRe.FindAllStringSubmatch(answer, -1)
	for i := len(m) - 1; i >= 0; i-- {
		if strings.Contains(m[i][1], "package task") {
			return m[i][1]
		}
	}
	return ""
}

var (
	caseMu    sync.Mutex
	caseCache = map[string]int{}
)

// CaseCount is the number of test cases (subtests) of a task's hidden test file: counted once by running the tests
// on the stub (it compiles and every case runs and fails), then cached.
func CaseCount(t Task) int {
	caseMu.Lock()
	defer caseMu.Unlock()
	if n, ok := caseCache[t.Name]; ok {
		return n
	}
	dir, err := os.MkdirTemp("", "llmprov-count-")
	if err != nil {
		return 0
	}
	defer os.RemoveAll(dir)
	r := runTests(dir, t, t.Stub, nil)
	caseCache[t.Name] = r.Total
	return r.Total
}

// TestResult is the outcome of the hidden tests on one file.
type TestResult struct {
	Passed, Total int
	Output        string // failures and compile errors (for the second attempt)
}

// RunTests writes code and the hidden test into dir and runs `go test -json`. runAs, when set, is the command prefix
// that runs go as another user (for example runuser -u nobody --). Every subtest is one case. The total is always the
// task's fixed case count, so a file that does not compile, panics or hangs (cases never run) scores against all of
// them and every model is measured on the same number.
func RunTests(dir string, t Task, code string, runAs []string) TestResult {
	total := CaseCount(t)
	r := runTests(dir, t, code, runAs)
	if total > 0 {
		r.Total = total
		r.Passed = min(r.Passed, total)
	}
	return r
}

func runTests(dir string, t Task, code string, runAs []string) TestResult {
	write := func(f, s string) { _ = os.WriteFile(filepath.Join(dir, f), []byte(s), 0644) }
	write("go.mod", "module task\n\ngo 1.21\n")
	write("task.go", code)
	write("task_test.go", t.Test)
	_ = os.Chmod(dir, 0777)
	for _, f := range []string{"go.mod", "task.go", "task_test.go"} {
		_ = os.Chmod(filepath.Join(dir, f), 0666)
	}
	cache := filepath.Join(dir, ".cache")
	_ = os.MkdirAll(cache, 0777)
	_ = os.Chmod(cache, 0777)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	args := append(append([]string(nil), runAs...), "go", "test", "-json", "-count=1", "-timeout", "60s", ".")
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOCACHE="+cache, "GOPATH="+filepath.Join(cache, "gopath"), "GOFLAGS=-mod=mod",
		"GOTOOLCHAIN=local", "GOPROXY=off", "CGO_ENABLED=0", "HOME="+cache)
	out, _ := cmd.CombinedOutput()
	res := TestResult{}
	var fails, build []string
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	outputs := map[string][]string{}
	for sc.Scan() {
		var ev struct {
			Action, Test, Output string
		}
		if json.Unmarshal([]byte(sc.Text()), &ev) != nil {
			build = append(build, sc.Text())
			continue
		}
		if ev.Action == "build-output" {
			build = append(build, strings.TrimRight(ev.Output, "\n"))
		}
		if ev.Action == "output" && ev.Test != "" {
			outputs[ev.Test] = append(outputs[ev.Test], ev.Output)
		}
		if ev.Action == "output" && ev.Test == "" && !strings.HasPrefix(ev.Output, "ok") && !strings.HasPrefix(ev.Output, "PASS") && !strings.HasPrefix(ev.Output, "FAIL") {
			build = append(build, strings.TrimRight(ev.Output, "\n"))
		}
		if !strings.Contains(ev.Test, "/") { // the top-level test: its cases are the subtests
			continue
		}
		switch ev.Action {
		case "pass":
			res.Passed++
			res.Total++
		case "fail":
			res.Total++
			fails = append(fails, strings.Join(outputs[ev.Test], ""))
		}
	}
	if ctx.Err() != nil {
		build = append(build, "the tests timed out")
	}
	res.Output = strings.TrimSpace(strings.Join(append(build, fails...), "\n"))
	return res
}

// CodingTotal is the number of test cases of all tasks.
func CodingTotal() int {
	n := 0
	for _, t := range Tasks() {
		n += CaseCount(t)
	}
	return n
}

// fmtCases is "passed/total".
func fmtCases(p, t int) string { return fmt.Sprintf("%d/%d", p, t) }
