package eval

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/platform"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/services/models"
	"llm-provisioner/internal/sys"
)

// Dir holds the results (one JSON file per model and run) and the llama-perplexity data files.
var Dir = paths.EvalDir

// minReasoningCtx: the reasoning prompt (50 KB) is up to about 30,000 tokens; the answer needs room too.
const minReasoningCtx = 40000

// PlanIssues is the number of planted issues in the plan document (plan/key.md; a test keeps them equal).
const PlanIssues = config.EvalPlanIssues

// PlanBonus is the number of bonus issues in the key (real faults found by models, not planted).
const PlanBonus = config.EvalPlanBonus

// planCtx is the context the plan test needs: the prompt plus 8192 tokens for the answer.
func planCtx(doc string) int { return ApproxTokens(PlanPrompt(doc, PlanIssues)) + 8192 }

// Result is the outcome of one model's run.
type Result struct {
	Model            string             `json:"model"`
	Lemonade         string             `json:"lemonade"`
	When             string             `json:"when"`
	ReasoningFound   int                `json:"reasoning_found"`
	ReasoningWrong   int                `json:"reasoning_wrong"`
	ReasoningMissed  []string           `json:"reasoning_missed,omitempty"`
	ReasoningSkipped string             `json:"reasoning_skipped,omitempty"`
	ReasoningSeconds float64            `json:"reasoning_seconds"`
	PlanFound        int                `json:"plan_found"`
	PlanWrong        int                `json:"plan_wrong"`
	PlanMissed       []string           `json:"plan_missed,omitempty"`
	PlanBonus        []string           `json:"plan_bonus,omitempty"` // bonus issues found (not in the score)
	PlanSkipped      string             `json:"plan_skipped,omitempty"`
	PlanSeconds      float64            `json:"plan_seconds"`
	CodingFirst      int                `json:"coding_first"` // cases passed after the first attempt
	CodingFinal      int                `json:"coding_final"` // after the second attempt
	CodingTotal      int                `json:"coding_total"`
	CodingSeconds    float64            `json:"coding_seconds"`
	Tasks            map[string]string  `json:"tasks"` // per task: first -> final
	HellaSwag        float64            `json:"hellaswag,omitempty"`
	WinoGrande       float64            `json:"winogrande,omitempty"`
	Minutes          int                `json:"minutes"`
	Failed           int                `json:"failed"`              // requests that failed after the retry (server errors): the result is incomplete
	Mode             string             `json:"mode,omitempty"`      // "quick" = the quick eval
	TimedOut         bool               `json:"timed_out,omitempty"` // the quick eval's time limit ended the run
	Notes            []string           `json:"notes,omitempty"`
	Answers          map[string]string  `json:"answers,omitempty"` // the reasoning answers and the final code per task
	Times            map[string]float64 `json:"times,omitempty"`
}

// Score is the number the ranking uses: 25 ledger (found minus wrong, of 20), 25 plan (found minus half the wrong
// lines, of the 34 planted issues; bonus issues are shown only), 50 coding (final cases); config.EvalResult.Points.
func (r Result) Score() float64 {
	l, p, c := r.base().Points()
	return l + p + c
}

// Config is the result as it is kept in the config file (the model's eval: block).
func (r Result) Config() config.EvalResult {
	c := r.base()
	c.Score = math.Round(r.Score()*10) / 10
	return c
}

// base is the result without the score.
func (r Result) base() config.EvalResult {
	return config.EvalResult{Date: r.When,
		LedgerFound: r.ReasoningFound, LedgerWrong: r.ReasoningWrong, LedgerSkipped: r.ReasoningSkipped,
		PlanFound: r.PlanFound, PlanWrong: r.PlanWrong, PlanSkipped: r.PlanSkipped, PlanBonus: r.PlanBonus,
		CodingFirst: r.CodingFirst, CodingFinal: r.CodingFinal, CodingTotal: r.CodingTotal,
		HellaSwag: r.HellaSwag, WinoGrande: r.WinoGrande, Minutes: r.Minutes, Incomplete: r.incomplete(),
		LedgerMin: mins(r.ReasoningSeconds), PlanMin: mins(r.PlanSeconds), CodingMin: mins(r.CodingSeconds),
		Mode: r.Mode, TimedOut: r.TimedOut}
}

func mins(s float64) int {
	return int(s/60 + 0.5)
}

// incomplete is why the result does not count ("" = it does): requests failed on the server side, so the score
// measures the server, not the model.
func (r Result) incomplete() string {
	if r.Failed == 0 {
		return ""
	}
	return fmt.Sprintf("%d request(s) failed with server errors (notes in the JSON file)", r.Failed)
}

// Summary is the one-line result.
func (r Result) Summary() string { return r.Config().Summary() }

// Every request caps the thinking with llama.cpp's reasoning budget (80k tokens and a stop message), with the model
// maker's sampling and no DRY or presence penalty: that stops reasoning loops without corrupting the text. When
// the budget is used up, llama-server ends the thinking with this message and the
// model writes its answer.
const (
	reasoningBudget  = 80000
	reasoningMessage = "Stop thinking now and write the answer."
)

// The quick eval: the ledger and the first quickTasks coding tasks, a smaller thinking budget and a time limit per
// model. Its score: 50 ledger + 50 coding (config.EvalResult.Points).
const (
	quickBudget = 16384
	quickTasks  = 3
	quickLimit  = 2 * time.Hour
)

// errTimeLimit: the quick eval's time limit was reached (not a server error).
var errTimeLimit = fmt.Errorf("the time limit was reached")

// chat sends one request to a model and returns the answer text. budget > 0 caps the thinking (reasoning tests).
// A non-zero deadline ends the request at that time (errTimeLimit).
func chat(e *env.Env, model, prompt string, maxTokens, budget int, deadline time.Time) (string, error) {
	wait := 4 * time.Hour
	if !deadline.IsZero() {
		if wait = min(wait, time.Until(deadline)); wait <= 0 {
			return "", errTimeLimit
		}
	}
	body := map[string]any{"model": model, "messages": []any{map[string]any{"role": "user", "content": prompt}}, "max_tokens": maxTokens}
	if budget > 0 {
		// the thinking must end while there is room left for the answer: with a 131k context the plan prompt
		// leaves 71k tokens, below the 80k budget, and GLM-5.3-Flash thought until the limit and gave no
		// answer
		budget = min(budget, max(maxTokens-answerRoom, 1024))
		body["reasoning_budget_tokens"] = budget
		body["reasoning_budget_message"] = reasoningMessage
	}
	t0 := time.Now()
	out, err := lemonade.PostWait(e, "/api/v1/chat/completions", body, wait)
	if err != nil && serverError(err) && time.Since(t0) < 10*time.Minute && (deadline.IsZero() || time.Until(deadline) > time.Minute) { // e.g. Lemonade's watchdog reloaded llama-server
		sys.Warn("request failed (%v): retrying once", err)
		time.Sleep(15 * time.Second)
		if !deadline.IsZero() {
			wait = time.Until(deadline)
		}
		out, err = lemonade.PostWait(e, "/api/v1/chat/completions", body, wait)
	}
	if err != nil && !deadline.IsZero() && time.Until(deadline) < 5*time.Second {
		return "", errTimeLimit
	}
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, sys.FirstLines(string(out), 3))
	}
	var r struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(out, &r); err != nil || len(r.Choices) == 0 {
		return "", fmt.Errorf("the answer is not a chat completion: %s", sys.FirstLines(string(out), 3))
	}
	if strings.TrimSpace(r.Choices[0].Message.Content) == "" {
		return "", fmt.Errorf("empty answer (the output limit of %d tokens was reached, or the model wrote nothing)", maxTokens)
	}
	return r.Choices[0].Message.Content, nil
}

// answerRoom is the part of the output limit kept free for the answer after the thinking budget.
const answerRoom = 16384

// answerTokens is the output limit of a request: the rest of the context. Coding requests get the same thinking
// budget as the reasoning tests; a small flat cap made thinking models run out before writing the code.
func answerTokens(ctx int, prompt string) int { return max(ctx-ApproxTokens(prompt)-1024, 4096) }

// serverError: the server failed (HTTP 5xx or no answer), not the request.
func serverError(err error) bool { return !strings.HasPrefix(err.Error(), "HTTP 4") }

// ensureGo installs the Go toolchain for the coding test when it is missing.
func ensureGo(e *env.Env) bool {
	if sys.Have("go") {
		return true
	}
	sys.Info("the coding test needs the Go toolchain: installing it")
	if _, deb := e.OS.(*platform.Debian); deb {
		e.OS.PkgInstall("golang-go")
	} else {
		e.OS.PkgInstall("go")
	}
	return sys.Have("go") || e.O.DryRun
}

// Run is `llm-provision eval [--quick] [model id ...]`: every installed chat model when no id is given.
func Run(e *env.Env, ids []string, quick bool) {
	if quick {
		sys.Step("Quick evaluation (50 KB ledger; the first %d Go tasks; thinking budget %d; at most %.0f hours per model)", quickTasks, quickBudget, quickLimit.Hours())
	} else {
		sys.Step("Evaluation (reasoning: 50 KB ledger and 100 KB plan; 10 Go tasks)")
	}
	list := pickModels(e, ids)
	tasks := Tasks()
	if quick && len(tasks) > quickTasks {
		tasks = tasks[:quickTasks]
	}
	doc, key := Reasoning()
	pdoc, pkey := Plan()
	fmt.Printf("  Models: %s\n  Reasoning: ledger %d characters, %d planted errors; plan %d characters, %d planted issues (+ bonus). Coding: %d tasks, two attempts.\n",
		strings.Join(idsOf(list), ", "), len(doc), len(key), len(pdoc), len(pkey), len(tasks))
	if e.O.DryRun {
		for _, m := range list {
			o := models.Opts(e, m)
			yes := map[bool]string{true: "yes", false: "skipped (context too small)"}
			fmt.Printf("  %-22s context %d; ledger %s; plan %s\n", m.ID, o.Ctx, yes[o.Ctx >= minReasoningCtx], yes[o.Ctx >= planCtx(pdoc)])
		}
		sys.Dry("write results to %s/<model>-<time>.json and the eval: block of each model in %s (the ranks follow)", Dir, e.O.ConfigFile)
		return
	}
	sys.NeedRoot("eval")
	if !lemonade.Active() {
		sys.Die("lemond is not running (systemctl start lemond)")
	}
	if !ensureGo(e) {
		sys.Die("the Go toolchain could not be installed")
	}
	sys.EnsureDirQuiet(Dir, 0755)
	if p := models.EvalRunning(); p != "" {
		sys.Die("llm-provision eval is already running (%s)", p)
	}
	defer os.Remove(paths.EvalProgress)
	for i, m := range list {
		progress = func(step string) {
			_ = os.WriteFile(paths.EvalProgress, []byte(fmt.Sprintf("%d\n%d of %d: %s, %s (since %s)\n", os.Getpid(), i+1, len(list), m.ID, step, time.Now().Format("15:04"))), 0644)
			models.WaitHelperIdle() // llm-helper may be loading models right now
		}
		t0 := time.Now()
		r := runOne(e, m, tasks, doc, key, pdoc, pkey, quick)
		r.Minutes = int(time.Since(t0).Minutes() + 0.5)
		b, _ := json.MarshalIndent(r, "", " ")
		f := filepath.Join(Dir, m.ID+"-"+time.Now().Format("20060102-150405")+".json")
		if err := os.WriteFile(f, b, 0644); err != nil {
			sys.Warn("cannot write %s: %v", f, err)
		}
		config.SaveEval(e.O, m.ID, r.Config())
		sys.OK("[%s] %s  (details: %s)", m.ID, r.Summary(), f)
	}
	fmt.Println("\n  Ranking (llm-provision eval results in " + e.O.ConfigFile + "):")
	var ranked []config.Model
	for _, m := range e.O.Catalog {
		if m.Eval != nil {
			ranked = append(ranked, m)
		}
	}
	sort.SliceStable(ranked, func(a, b int) bool { return ranked[a].Eval.Score > ranked[b].Eval.Score })
	for _, m := range ranked {
		fmt.Printf("    %-4s %-22s %s\n", sys.OrStr(m.Rank, "-"), m.ID, m.Eval.Summary())
	}
}

// progress records the current step for the models menu (set per model by Run).
var progress = func(string) {}

// pickModels resolves the ids given on the command line to installed chat models (all of them when none is given).
func pickModels(e *env.Env, ids []string) []config.Model {
	var list []config.Model
	inst := models.InstalledChat(e)
	if len(ids) == 0 {
		list = inst
	} else {
		for _, id := range ids {
			found := false
			for _, m := range inst {
				if m.ID == id {
					list, found = append(list, m), true
				}
			}
			if !found {
				sys.Die("%s is not an installed chat model (installed: %s)", id, strings.Join(idsOf(inst), ", "))
			}
		}
	}
	if len(list) == 0 {
		sys.Die("no installed chat model (sudo llm-provision models)")
	}
	return list
}

func idsOf(l []config.Model) []string {
	var s []string
	for _, m := range l {
		s = append(s, m.ID)
	}
	return s
}

// runOne runs all tests on one model (quick: the ledger and the given tasks, smaller budget, time limit).
func runOne(e *env.Env, m config.Model, tasks []Task, doc string, key []Issue, pdoc string, pkey []PlanIssue, quick bool) Result {
	id := models.LemonadeID(m)
	o := models.Opts(e, m)
	r := Result{Model: m.ID, Lemonade: id, When: time.Now().Format("2006-01-02"), Tasks: map[string]string{}, Answers: map[string]string{}, Times: map[string]float64{}}
	budget, deadline := reasoningBudget, time.Time{}
	if quick {
		r.Mode, budget, deadline = config.EvalQuick, quickBudget, time.Now().Add(quickLimit)
	}
	// failed records a request error: the time limit is not a server failure
	failed := func(what string, err error) {
		if err == errTimeLimit {
			r.TimedOut = true
			r.Notes = append(r.Notes, what+": stopped by the time limit")
			return
		}
		r.Failed++
		r.Notes = append(r.Notes, what+": "+err.Error())
	}
	progress("ledger test")
	sys.Info("[%s] reasoning test (context %d)", m.ID, o.Ctx)
	if o.Ctx < minReasoningCtx {
		r.ReasoningSkipped = fmt.Sprintf("context %d is below %d", o.Ctx, minReasoningCtx)
	} else {
		t0 := time.Now()
		prompt := ReasoningPrompt(doc)
		ans, err := chat(e, id, prompt, answerTokens(o.Ctx, prompt), budget, deadline)
		r.ReasoningSeconds = time.Since(t0).Seconds()
		if err != nil {
			r.ReasoningSkipped = "request failed"
			if err == errTimeLimit {
				r.ReasoningSkipped = "time limit"
			}
			failed("reasoning", err)
		} else {
			r.ReasoningFound, r.ReasoningWrong, r.ReasoningMissed = ScoreReasoning(ans, key)
			r.Answers["reasoning"] = ans
			fmt.Printf("    found %d of %d, %d wrong (%.0f s)\n", r.ReasoningFound, ReasoningErrors, r.ReasoningWrong, r.ReasoningSeconds)
		}
	}
	progress("plan test")
	if !quick {
		sys.Info("[%s] plan test (context %d)", m.ID, o.Ctx)
	}
	if need := planCtx(pdoc); quick {
		// the quick eval has no plan test
	} else if o.Ctx < need {
		r.PlanSkipped = fmt.Sprintf("context %d is below %d", o.Ctx, need)
	} else {
		t0 := time.Now()
		prompt := PlanPrompt(pdoc, Planted(pkey))
		ans, err := chat(e, id, prompt, answerTokens(o.Ctx, prompt), budget, deadline)
		r.PlanSeconds = time.Since(t0).Seconds()
		if err != nil {
			r.PlanSkipped = "request failed"
			failed("plan", err)
		} else {
			r.PlanFound, r.PlanWrong, r.PlanMissed, r.PlanBonus = ScorePlan(ans, pkey)
			r.Answers["plan"] = ans
			fmt.Printf("    found %d of %d, %d wrong, bonus %d of %d (%.0f s)\n", r.PlanFound, Planted(pkey), r.PlanWrong, len(r.PlanBonus), len(pkey)-Planted(pkey), r.PlanSeconds)
		}
	}
	progress("coding test")
	sys.Info("[%s] coding test (%d tasks)", m.ID, len(tasks))
	runAs := []string{"runuser", "-u", "nobody", "--"}
	t0 := time.Now()
	for _, t := range tasks {
		if r.TimedOut { // the tasks not run count 0
			r.CodingTotal += CaseCount(t)
			r.Tasks[t.Name] = "not run (time limit)"
			fmt.Printf("    %-14s %s\n", t.Name, r.Tasks[t.Name])
			continue
		}
		dir, err := os.MkdirTemp("/var/tmp", "llmprov-eval-")
		if err != nil {
			sys.Die("cannot create a temporary folder: %v", err)
		}
		ts := time.Now()
		ans, err := chat(e, id, CodingPrompt(t), answerTokens(o.Ctx, CodingPrompt(t)), budget, deadline)
		code := ExtractCode(ans)
		res := RunTests(dir, t, code, runAs)
		if err != nil {
			failed(t.Name, err)
		}
		first := res.Passed
		if res.Passed < res.Total && !r.TimedOut {
			rp := RetryPrompt(t, code, res.Output)
			ans2, err := chat(e, id, rp, answerTokens(o.Ctx, rp), budget, deadline)
			if err != nil {
				failed(t.Name+" (second attempt)", err)
			} else {
				if c2 := ExtractCode(ans2); c2 != "" {
					d2, _ := os.MkdirTemp("/var/tmp", "llmprov-eval-")
					if r2 := RunTests(d2, t, c2, runAs); r2.Passed > res.Passed {
						res, code = r2, c2
					}
					_ = os.RemoveAll(d2)
				}
			}
		}
		_ = os.RemoveAll(dir)
		r.CodingFirst += first
		r.CodingFinal += res.Passed
		r.CodingTotal += res.Total
		r.Tasks[t.Name] = fmt.Sprintf("%s -> %s", fmtCases(first, res.Total), fmtCases(res.Passed, res.Total))
		r.Answers[t.Name] = code
		r.Times[t.Name] = time.Since(ts).Seconds()
		fmt.Printf("    %-14s %s\n", t.Name, r.Tasks[t.Name])
	}
	r.CodingSeconds = time.Since(t0).Seconds()
	return r
}

// errorLines are the lines of a failed llama-perplexity run that say why (errors, asserts, memory), else its end.
func errorLines(out string) string {
	var l []string
	for _, x := range strings.Split(out, "\n") {
		if errLineRe.MatchString(x) && len(l) < 8 {
			l = append(l, strings.TrimSpace(x))
		}
	}
	if len(l) == 0 {
		return lastLines(out, 5)
	}
	return strings.Join(l, "\n")
}

var errLineRe = regexp.MustCompile(`(?i)error|failed|assert|abort|out of memory|unable|cannot|not enough|invalid|unknown argument`)

func lastLines(s string, n int) string {
	l := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, "\n")
}

// Rescore scores the saved answers again with the current keys (the newest result file of every model in
// Dir) and writes the results into the config file. Used when a key is corrected (for example a real fault of
// plan.md found by a model and added to key.md as a bonus issue); no model has to run again.
func Rescore(e *env.Env) {
	sys.Step("Eval: score the saved answers again with the current keys")
	sys.NeedRoot("eval-rescore")
	_, key := Reasoning()
	_, pkey := Plan()
	files, _ := filepath.Glob(filepath.Join(Dir, "*-*.json"))
	sort.Strings(files) // the time stamp sorts: the newest file of a model comes last
	newest := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		var r Result
		if err != nil || json.Unmarshal(b, &r) != nil || r.Model == "" {
			continue
		}
		newest[r.Model] = f
	}
	ids := make([]string, 0, len(newest))
	for id := range newest {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		f := newest[id]
		b, _ := os.ReadFile(f)
		var r Result
		_ = json.Unmarshal(b, &r)
		old := r.Summary()
		if a, ok := r.Answers["reasoning"]; ok {
			r.ReasoningFound, r.ReasoningWrong, r.ReasoningMissed = ScoreReasoning(a, key)
		}
		if a, ok := r.Answers["plan"]; ok {
			r.PlanFound, r.PlanWrong, r.PlanMissed, r.PlanBonus = ScorePlan(a, pkey)
		}
		nb, _ := json.MarshalIndent(r, "", " ")
		if err := os.WriteFile(f, nb, 0644); err != nil {
			sys.Warn("cannot write %s: %v", f, err)
		}
		config.SaveEval(e.O, id, r.Config())
		fmt.Printf("  %-22s %s\n  %-22s -> %s\n", id, old, "", r.Summary())
	}
}
