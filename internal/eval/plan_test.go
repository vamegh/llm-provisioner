package eval

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestPlanKeyMatchesDocument(t *testing.T) {
	doc, key := Plan()
	if Planted(key) != PlanIssues || len(key)-Planted(key) != PlanBonus {
		t.Fatalf("key has %d planted and %d bonus issues, want %d and %d", Planted(key), len(key)-Planted(key), PlanIssues, PlanBonus)
	}
	for i, k := range key {
		if k.Bonus != (i >= PlanIssues) {
			t.Fatalf("%s: the planted issues come first, then the bonus ones", k.ID)
		}
	}
	if n := len(doc); n < 95000 || n > 105000 {
		t.Fatalf("document is %d bytes, want about 100 KB", n)
	}
	items := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^(H1|[RDSTQKPCMB]\d{2}|L\d{3}) +\|`).FindAllStringSubmatch(doc, -1) {
		if items[m[1]] {
			t.Errorf("item %s appears twice", m[1])
		}
		items[m[1]] = true
	}
	seen := map[string]bool{}
	for _, k := range key {
		if seen[k.ID] {
			t.Errorf("issue %s twice in the key", k.ID)
		}
		seen[k.ID] = true
		if len(k.Need) == 0 {
			t.Errorf("%s needs no ids", k.ID)
		}
		for _, g := range k.Need {
			for _, id := range g {
				if !items[id] {
					t.Errorf("%s needs %s, which is not an item of the document", k.ID, id)
				}
			}
		}
	}
}

func TestScorePlan(t *testing.T) {
	_, key := Plan()
	ans := "Problems:\n" +
		"S02: says 15 models, the table has 14\n" + // P01
		"- L338: 1800-467 is 1333\n" + // P03
		"R12 vs R18: scratch is not in git but benchmarks are committed there\n" + // P09
		"R12: scratch\n" + // P09 needs R18 too: wrong
		"L236 repeats L206; L365 repeats L316\n" + // P27 and P28 on one line: only one counts
		"L365 repeats L316\n" + // P28
		"S03, T59: delete before the check\n" + // P22
		"T01: nothing wrong\n" + // wrong
		"S02 again: 15 models\n" + // P01 again, not wrong
		"H1 S00 S02 S03 S05 S06 T12 T20 T33 L071 L403: everything\n" + // more than 8 ids: wrong
		"No ids on this line."
	f, w, miss, _ := ScorePlan(ans, key)
	if f != 6 || w != 3 || len(miss) != PlanIssues-6 {
		t.Fatalf("found %d wrong %d missed %d", f, w, len(miss))
	}
	var perfect []string // one line per issue, citing the first id of every need group
	for _, k := range key {
		var ids []string
		for _, g := range k.Need {
			ids = append(ids, g[0])
		}
		perfect = append(perfect, strings.Join(ids, ", ")+": "+k.Kind)
	}
	if f, w, _, b := ScorePlan(strings.Join(perfect, "\n"), key); f != PlanIssues || w != 0 || len(b) != PlanBonus {
		t.Fatalf("answer from the key: found %d wrong %d bonus %d", f, w, len(b))
	}
	// a bonus issue is neither found nor wrong: it is listed as a bonus and gives no points
	f, w, _, b := ScorePlan("T53, L107: still NOT STARTED although the template documents every key\nR09, L147: token on disk or not", key)
	if f != 0 || w != 0 || strings.Join(b, " ") != "P41 P43" {
		t.Fatalf("bonus: found %d wrong %d bonus %v", f, w, b)
	}
	r := Result{PlanFound: 34, PlanWrong: 4, ReasoningSkipped: "x", PlanBonus: []string{"P41"}}
	if s := r.Score(); s < 23.5 || s > 23.6 { // 25 * (34-2)/34, the bonus adds nothing
		t.Fatalf("score %.2f", s)
	}
}

// plan/plan.md must be what plan/make_plan.py builds from its sources.
func TestPlanDocumentIsCurrent(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found")
	}
	dir := t.TempDir()
	files, _ := filepath.Glob("plan/*")
	for _, f := range files {
		if strings.HasSuffix(f, ".py") || strings.HasSuffix(f, "plan-head.md") {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), b, 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	cmd := exec.Command(py, "-B", "make_plan.py")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make_plan.py: %v: %s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(dir, "plan.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != planDoc {
		t.Fatal("plan/plan.md is not the output of make_plan.py (run it in internal/eval/plan)")
	}
}

// A result with failed requests is incomplete; llama-perplexity notes keep the error lines.
func TestIncompleteAndErrorLines(t *testing.T) {
	if (Result{}).Config().Incomplete != "" || !strings.Contains((Result{Failed: 2}).Config().Incomplete, "2 request(s) failed") {
		t.Fatal("incomplete")
	}
	out := "load_tensors: loading\nllama_model_load: error loading model: unable to allocate Vulkan0 buffer\nmain: failed to load model\n#0 0x1 in ?? ()\n#1 0x2 in llama_perplexity"
	if s := errorLines(out); !strings.Contains(s, "unable to allocate") || strings.Contains(s, "#1") {
		t.Fatalf("error lines: %s", s)
	}
	if !serverError(errors.New("HTTP 500")) || serverError(errors.New("HTTP 400")) {
		t.Fatal("serverError")
	}
}

// The thinking budget always leaves room for the answer, also for the plan test on a 131k-context model.
func TestBudgetBelowLimit(t *testing.T) {
	d, k := Plan()
	limit := answerTokens(131072, PlanPrompt(d, len(k)))
	if b := min(reasoningBudget, max(limit-answerRoom, 1024)); b+answerRoom > limit || b < 50000 {
		t.Fatalf("budget %d, limit %d", b, limit)
	}
}
