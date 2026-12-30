package models

// The models menu parts for eval (e), perplexity (p), bench (b) and the helper (h).

import (
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/sys"
)

// EvalUnit, PerplexityUnit and BenchUnit are the background jobs the menu starts (they survive leaving the menu or
// losing ssh).
const (
	EvalUnit       = "llm-eval"
	PerplexityUnit = "llm-perplexity"
	BenchUnit      = "llm-bench"
)

// stopHint tells how to stop a running eval, perplexity or bench run.
const stopHint = "sudo systemctl stop " + EvalUnit + " " + PerplexityUnit + " " + BenchUnit

// The tests the menu runs (the test screen's job).
const (
	jobEval  = "eval"
	jobPPL   = "perplexity"
	jobBench = "bench"
)

// helperMinutes is the expected length of one model's helper bench.
const helperMinutes = 5

// pplTests are the choices of the perplexity test ("" = both).
var pplTests = []string{"both", "hellaswag", "winogrande"}

// pplTestName is a perplexity choice as the menu shows it.
func pplTestName(t string) string {
	return map[string]string{"both": "HellaSwag and WinoGrande", "hellaswag": "HellaSwag only", "winogrande": "WinoGrande only"}[t]
}

// EvalRunning returns what a running llm-provision eval is doing ("" when none runs): the progress file names a
// live process.
func EvalRunning() string {
	b, err := os.ReadFile(paths.EvalProgress)
	if err != nil {
		return ""
	}
	l := strings.SplitN(string(b), "\n", 2)
	if len(l) < 2 || !sys.FileExists("/proc/"+strings.TrimSpace(l[0])) {
		return ""
	}
	return strings.TrimSpace(l[1])
}

// pplMinutes is the expected length of one model's perplexity run (test: both, hellaswag or winogrande; one test
// is about half) and what the number is based on.
func pplMinutes(rows []config.Model, r config.Model, test string) (int, string) {
	n, basis := pplMinutesBoth(rows, r)
	if test == "hellaswag" || test == "winogrande" {
		n = max((n+1)/2, 1)
	}
	return n, basis
}

func pplMinutesBoth(rows []config.Model, r config.Model) (int, string) {
	if r.Perplexity != nil && r.Perplexity.Minutes > 0 && !r.Perplexity.Estimated {
		return r.Perplexity.Minutes, "its last run"
	}
	t, n := 0, 0
	for _, x := range rows {
		if x.Perplexity != nil && x.Perplexity.Minutes > 0 {
			t += x.Perplexity.Minutes
			n++
		}
	}
	if n > 0 {
		return (t + n/2) / n, fmt.Sprintf("the average of %d measured model(s)", n)
	}
	return 10, "a rough guess: no model measured yet"
}

// benchMinutes is the expected length of one model's benchmark: its last run, the average of the measured
// models, or a guess from the file size (loading the file twice takes most of the time).
func benchMinutes(rows []config.Model, r config.Model) (int, string) {
	if r.Bench != nil && r.Bench.Minutes > 0 {
		return r.Bench.Minutes, "its last run"
	}
	t, n := 0, 0
	for _, x := range rows {
		if x.Bench != nil && x.Bench.Minutes > 0 {
			t += x.Bench.Minutes
			n++
		}
	}
	if n > 0 {
		return (t + n/2) / n, fmt.Sprintf("the average of %d measured model(s)", n)
	}
	return 2 + r.SizeGB/25, "a rough guess from the file size: no model measured yet"
}

// quickMinutes is the expected length of a quick eval: its last quick run, else the full run's ledger time plus
// 3 of its 10 coding tasks, else a third of the full estimate; never more than the 2-hour limit.
func quickMinutes(rows []config.Model, r config.Model) (int, string) {
	if e := r.Eval; e != nil && e.Quick() && e.Minutes > 0 && e.Incomplete == "" {
		return e.Minutes, "its last quick run"
	}
	if e := r.Eval; e != nil && !e.Quick() && e.LedgerMin+e.CodingMin > 0 {
		return min(e.LedgerMin+(e.CodingMin*3+5)/10, 120), "its last full run (ledger + 3 coding tasks), at most 2 hours"
	}
	n, basis := evalMinutes(rows, r)
	return min((n+2)/3, 120), "a third of the full estimate (" + basis + "), at most 2 hours"
}

// evalMinutes is the expected length of one model's full eval and what the number is based on: its own last run,
// the measured runs of other models scaled by generation speed, or a rough guess when no model was measured yet.
func evalMinutes(rows []config.Model, r config.Model) (int, string) {
	if r.Eval != nil && r.Eval.Minutes > 0 && r.Eval.Incomplete == "" && !r.Eval.Quick() {
		return r.Eval.Minutes, "its last run"
	}
	var work, nWork, mins, n float64
	for _, x := range rows {
		if x.Eval == nil || x.Eval.Minutes <= 0 || x.Eval.Incomplete != "" || x.Eval.Quick() {
			continue
		}
		mins += float64(x.Eval.Minutes)
		n++
		if x.SpeedTPS > 0 {
			work += float64(x.Eval.Minutes) * x.SpeedTPS
			nWork++
		}
	}
	switch {
	case nWork > 0 && r.SpeedTPS > 0:
		return int(work/nWork/r.SpeedTPS + 0.5), fmt.Sprintf("estimated from %d measured model(s) and its speed", int(nWork))
	case n > 0:
		return int(mins/n + 0.5), fmt.Sprintf("the average of %d measured model(s)", int(n))
	}
	return 120, "a rough guess: no model measured yet"
}

func hm(min int) string {
	if min < 60 {
		return fmt.Sprintf("%d min", min)
	}
	return fmt.Sprintf("%d h %02d min", min/60, min%60)
}

// evalTick refreshes the eval progress and the results while the menu is open.
type evalTick struct{}

func tickEval() tea.Cmd {
	return tea.Tick(3*time.Second, func(time.Time) tea.Msg { return evalTick{} })
}

// onEvalTick reads the progress and, while eval runs or just finished, the results in the config file (new results
// change the ranks shown).
func (m *menu) onEvalTick() {
	now := EvalRunning()
	if now == "" && m.evalNow == "" {
		return
	}
	m.evalNow = now
	m.reloadResults()
}

// reloadResults reads the eval, perplexity and bench results from the config file (a background run writes them).
func (m *menu) reloadResults() {
	res := config.EvalResults(m.e.O.ConfigFile)
	ppl := config.PerplexityResults(m.e.O.ConfigFile)
	bench := config.BenchResults(m.e.O.ConfigFile)
	for i := range m.rows {
		id := m.rows[i].ID
		m.rows[i].Eval, m.rows[i].Perplexity, m.rows[i].Bench = res[id], ppl[id], bench[id]
		if o, ok := m.orig[id]; ok { // results are not choices: no pending change
			o.Eval, o.Perplexity, o.Bench = res[id], ppl[id], bench[id]
			m.orig[id] = o
		}
	}
	config.RankByEval(m.rows)
	m.rebuild()
}

// testable says why a test cannot run on a model ("" = it can): eval and bench need an installed chat model (bench
// measures through Lemonade's API), perplexity its GGUF file (llama.cpp's own tool).
func (m *menu) testable(r config.Model, job string) string {
	switch {
	case job == jobBench && r.Media() && recordedDisk(r.ID) != "": // the image and video bench
		return ""
	case recordedDisk(r.ID) == "" || !servedChat(r):
		return r.ID + " is not an installed chat model (tick it and apply first)"
	case job == jobPPL && !llamaChat(r):
		return r.ID + " is not a llama.cpp (GGUF) model: " + job + " runs llama.cpp's own tools on the file"
	case job == jobPPL && r.IsRow():
		return r.ID + " runs the files of " + r.Base + ": perplexity measures the files with llama.cpp, so its scores are the ones of " + r.Base
	}
	return ""
}

// evalCandidates are the models the screen's test can run on, the ones without a result first.
func (m *menu) evalCandidates() []string {
	var un, ranked []string
	for _, r := range m.rows {
		if m.testable(r, m.job) != "" {
			continue
		}
		if m.needsRun(r) {
			un = append(un, r.ID)
		} else {
			ranked = append(ranked, r.ID)
		}
	}
	return append(un, ranked...)
}

func (m *menu) row(id string) config.Model {
	for _, r := range m.rows {
		if r.ID == id {
			return r
		}
	}
	return config.Model{}
}

// needsRun: the model has no (complete) result of the screen's kind.
func (m *menu) needsRun(r config.Model) bool {
	switch m.job {
	case jobPPL:
		return r.Perplexity == nil
	case jobBench:
		return r.Bench == nil
	}
	if m.helperRun {
		return r.HelperEval == nil
	}
	return r.Eval == nil || r.Eval.Incomplete != ""
}

func (m *menu) minutes(r config.Model) (int, string) {
	switch {
	case m.job == jobPPL:
		return pplMinutes(m.rows, r, m.pplTest)
	case m.job == jobBench:
		return benchMinutes(m.rows, r)
	case m.helperRun:
		return helperMinutes, "the helper jobs take 1-5 minutes a model (a thinking model about 5)"
	case m.quick:
		return quickMinutes(m.rows, r)
	}
	return evalMinutes(m.rows, r)
}

// openPerplexity opens the perplexity screen (like the eval screen, for llm-provision perplexity).
func (m *menu) openPerplexity() { m.openTests(jobPPL) }

// openBench opens the benchmark screen (llm-provision bench).
func (m *menu) openBench() { m.openTests(jobBench) }

// openEval opens the eval screen.
func (m *menu) openEval() { m.openTests(jobEval) }

// openTests opens the test screen of a job with the models it can run on; the ones without a result are ticked.
// With a search or filter only the models the list shows are offered (a = tick them all).
func (m *menu) openTests(job string) {
	m.job = job
	m.evalNow = EvalRunning()
	m.evalIDs, m.evalSel, m.evalCur = nil, map[string]bool{}, 0
	for _, id := range m.evalCandidates() {
		if !m.narrowed() || m.passes(m.row(id)) {
			m.evalIDs = append(m.evalIDs, id)
		}
	}
	if m.evalNow == "" && len(m.evalIDs) == 0 {
		m.msg = "no installed model to test here (tick one and apply first; " + job + " needs a llama.cpp model for perplexity and bench)"
		if job == jobEval {
			m.msg = "no installed chat model to evaluate (tick one and apply first)"
		}
		if m.narrowed() {
			m.msg += "; the search / filter hides the others"
		}
		m.job = ""
		return
	}
	for _, id := range m.evalIDs {
		m.evalSel[id] = m.needsRun(m.row(id))
	}
	m.md = mdEval
}

// closeTests leaves the test screen.
func (m *menu) closeTests() { m.md, m.job = mdNone, "" }

func (m *menu) evalTotal() (int, int) {
	t, n := 0, 0
	for _, id := range m.evalIDs {
		if m.evalSel[id] {
			mins, _ := m.minutes(m.row(id))
			t += mins
			n++
		}
	}
	return t, n
}

func (m *menu) keyEval(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.evalNow != "" {
		if s := k.String(); s == "esc" || s == "q" || s == "enter" {
			m.closeTests()
		}
		return m, nil
	}
	switch k.String() {
	case "up", "k":
		if m.evalCur > 0 {
			m.evalCur--
		}
	case "down", "j":
		if m.evalCur < len(m.evalIDs)-1 {
			m.evalCur++
		}
	case " ", "x":
		if m.evalCur < len(m.evalIDs) {
			id := m.evalIDs[m.evalCur]
			m.evalSel[id] = !m.evalSel[id]
		}
	case "a":
		for _, id := range m.evalIDs {
			m.evalSel[id] = true
		}
	case "n":
		m.evalSel = map[string]bool{}
	case "t":
		switch m.job {
		case jobEval: // full -> quick -> helper bench -> full
			switch {
			case m.helperRun:
				m.helperRun = false
			case m.quick:
				m.quick, m.helperRun = false, true
			default:
				m.quick = true
			}
			for _, id := range m.evalIDs {
				m.evalSel[id] = m.needsRun(m.row(id))
			}
		case jobPPL:
			for i, t := range pplTests {
				if t == m.pplTest {
					m.pplTest = pplTests[(i+1)%len(pplTests)]
					break
				}
			}
		}
	case "enter":
		if _, n := m.evalTotal(); n == 0 {
			m.msg = "tick at least one model (space, or a for all)"
			return m, nil
		}
		var ids []string
		for _, id := range m.evalIDs {
			if m.evalSel[id] {
				ids = append(ids, id)
			}
		}
		m.startJob(m.job, ids)
		m.closeTests()
	case "esc", "q":
		m.closeTests()
	}
	return m, nil
}

// jobArgs are the command and flags of a test with the current choices (quick eval, perplexity test).
func (m *menu) jobArgs(job string) []string {
	switch {
	case job == jobEval && m.helperRun:
		return []string{"eval", "--helper"}
	case job == jobEval && m.quick:
		return []string{"eval", "--quick"}
	case job == jobPPL:
		return []string{"perplexity", "--test=" + m.pplTest}
	}
	return []string{job}
}

// jobUnit is the background unit of a test.
func jobUnit(job string) string {
	return map[string]string{jobEval: EvalUnit, jobPPL: PerplexityUnit, jobBench: BenchUnit}[job]
}

// startJob runs llm-provision eval / perplexity / bench for the given models as a background unit. Only one test
// runs at a time (they share the GPU memory).
func (m *menu) startJob(job string, ids []string) {
	if now := EvalRunning(); now != "" {
		m.msg = "a test is running (" + now + "): wait for it or stop it (" + stopHint + ")"
		return
	}
	bin, err := os.Executable()
	if err != nil {
		bin = paths.BinPath
	}
	unit, cmd := jobUnit(job), m.jobArgs(job)
	args := append(append([]string{"--unit=" + unit, "--collect", "--property=OOMScoreAdjust=-900", bin, "--config", m.e.O.ConfigFile}, cmd...), ids...)
	if out, err := exec.Command("systemd-run", args...).CombinedOutput(); err != nil {
		m.msg = fmt.Sprintf("%s did not start: %v: %s", job, err, strings.TrimSpace(string(out)))
		return
	}
	what := strings.Join(cmd, " ")
	m.evalNow = what + " starting: " + strings.Join(ids, ", ")
	m.msg = what + " started in the background (journalctl -u " + unit + " -f follows it)"
}

func (m *menu) evalLines() []string {
	if m.evalNow != "" {
		return []string{"", "  " + stWarn.Render("Running: ") + m.evalNow, "",
			"  Results appear in the list as each model finishes. Only one test (eval, perplexity, bench) runs at a time.",
			"  Follow it: " + stVal.Render("journalctl -u "+EvalUnit+" -f") + " (or " + PerplexityUnit + ", " + BenchUnit + ")   Stop it: " + stVal.Render(stopHint),
			"", "  " + stKey.Render("Esc") + " back to the list"}
	}
	var l []string
	switch m.job {
	case jobPPL:
		l = []string{"", "  Perplexity runs llama.cpp's llama-perplexity on each ticked model: " + stVal.Render(pplTestName(m.pplTest)) + ",",
			"  400 tasks each. Information only: it does not change the rank. The help panel has the caveats.", ""}
	case jobBench:
		l = []string{"", "  Bench loads each ticked model through Lemonade on ROCm, Vulkan and its engines and measures over the API:",
			fmt.Sprintf("  a %d-token prompt with 128 tokens written, the same prompt cached, and a %d-token prompt.", config.BenchPrompt, config.BenchLong),
			fmt.Sprintf("  The faster of ROCm and Vulkan (less time for %d + %d tokens) becomes the model's backend, unless you chose one.", config.BenchPrompt, config.BenchAnswer), ""}
	default:
		l = []string{"", "  " + stVal.Render("Full eval") + ": the 50 KB ledger, the 100 KB plan and 10 Go tasks (two attempts).",
			"  The result is written into the config file and ranks the model.", ""}
		if m.helperRun {
			l = []string{"", "  " + stVal.Render("Helper bench") + ": the helper jobs (title, summary, code, bug, JSON, 2 tool loops and 3 explore loops",
				"  3 times each, vision for vision models), on the GPU the model runs on as a helper. Score 0-100 in EVAL with h.", ""}
		} else if m.quick {
			l = []string{"", "  " + stVal.Render("Quick eval") + ": the 50 KB ledger and the first 3 Go tasks, 16k thinking budget, at most 2 hours",
				"  per model. Score 50 ledger + 50 coding; the rank shows q (ranked by a quick eval).", ""}
		}
	}
	for i, id := range m.evalIDs {
		r := m.row(id)
		mins, _ := m.minutes(r)
		st := stDim.Render("no result")
		switch {
		case m.job == jobPPL && r.Perplexity != nil && r.Perplexity.Failed():
			st = stWarn.Render("failed (" + r.Perplexity.Date + ")")
		case m.job == jobPPL && r.Perplexity != nil:
			st = fmt.Sprintf("HellaSwag %.1f, WinoGrande %.1f (%s)", r.Perplexity.HellaSwag, r.Perplexity.WinoGrande, r.Perplexity.Date)
		case m.job == jobPPL:
		case m.job == jobBench && r.Bench != nil:
			st = benchLine(*r.Bench)
		case m.job == jobBench:
		case m.helperRun && r.HelperEval != nil:
			st = r.HelperEval.Summary()
		case m.helperRun:
		case r.Eval != nil && r.Eval.Incomplete != "":
			st = stWarn.Render("incomplete (" + r.Eval.Date + "), not ranked")
		case r.Eval != nil:
			st = fmt.Sprintf("rank %s, score %.1f (%s)", r.Rank, r.Eval.Score, r.Eval.Date)
			if r.Eval.Quick() {
				st += " quick eval"
			}
		default:
			st = stDim.Render("not ranked")
		}
		line := fmt.Sprintf("%s %-24s %10s   %s", check(m.evalSel[id]), id, "~"+hm(mins), st)
		if i == m.evalCur {
			l = append(l, stKey.Render("  ▶ ")+line)
		} else {
			l = append(l, "    "+line)
		}
	}
	t, n := m.evalTotal()
	keys := "  " + stKey.Render("space") + " tick   " + stKey.Render("a") + " all   " + stKey.Render("n") + " none   "
	switch m.job {
	case jobEval:
		next := " quick eval   "
		switch {
		case m.helperRun:
			next = " full eval   "
		case m.quick:
			next = " helper bench   "
		}
		keys += stKey.Render("t") + next
	case jobPPL:
		keys += stKey.Render("t") + " which test   "
	}
	return append(l, "",
		"  "+stWarn.Render(fmt.Sprintf("%d model(s), about %s.", n, hm(t)))+" While it runs Lemonade's models are loaded and unloaded:",
		"  other chat requests wait or are slow, and Apply is refused. It runs in the background:",
		"  you can leave the menu. A search or filter limits this list to the models the list shows.", "",
		keys+stKey.Render("Enter")+" start   "+stKey.Render("Esc")+" back to the list")
}

// benchLine is a bench result in one line.
func benchLine(b config.BenchResult) string {
	part := func(name string, pp, tg float64) string {
		if pp <= 0 {
			return name + " -"
		}
		return fmt.Sprintf("%s %.0f/%.0f", name, pp, tg)
	}
	s := fmt.Sprintf("%s, %s", part("ROCm", b.ROCmPP, b.ROCmTG), part("Vulkan", b.VulkanPP, b.VulkanTG))
	if b.ROCmPP <= 0 && b.VulkanPP <= 0 && len(b.Engines) > 0 { // a model Lemonade pulls: its one engine
		s = ""
	}
	for _, g := range b.Engines {
		s = strings.TrimPrefix(s+", "+part(g.Engine, g.PP, g.TG), ", ")
	}
	if b.Fastest != "" {
		s += " t/s, fastest " + b.Fastest
	} else {
		s += " t/s"
	}
	return s + " (" + b.Date + ")"
}

// perplexityCaveats explain what the llama-perplexity scores mean and what they do not.
const perplexityCaveats = "These scores come from llama.cpp's llama-perplexity tool. It makes the model write nothing: for every task it measures how likely the model finds each possible answer. HellaSwag: which of 4 endings of an everyday scene is most likely. WinoGrande: which of 2 things a pronoun means. 400 tasks each, % correct.\n\nCaveats: they are NOT in the score or the rank. The text is given raw, without the model's chat format; the data sets are public and probably in the training data; across model families they often disagree with our own tests (Gemma 4 scores low here and well in eval). They are useful to compare quantizations of the same model (a lower score shows quantization damage)."

// pplOrder lists the models with a perplexity score, best average first (a failed run has none).
func pplOrder(rows []config.Model) []config.Model {
	var l []config.Model
	for _, r := range rows {
		if r.Perplexity != nil && !r.Perplexity.Failed() {
			l = append(l, r)
		}
	}
	sort.SliceStable(l, func(a, b int) bool { return l[a].Perplexity.Average() > l[b].Perplexity.Average() })
	return l
}

// pplPlace is the model's place among the models with a perplexity result (0 = none).
func pplPlace(rows []config.Model, id string) (int, int) {
	l := pplOrder(rows)
	for i, r := range l {
		if r.ID == id {
			return i + 1, len(l)
		}
	}
	return 0, len(l)
}

func (m *menu) helpPerplexity() string {
	var b strings.Builder
	b.WriteString(perplexityCaveats + "\n\n" + hdr("All results (best average first)") + "\n")
	l := pplOrder(m.rows)
	if len(l) == 0 {
		b.WriteString(stDim.Render("No model has a result yet.") + "\n")
	}
	for i, r := range l {
		p := r.Perplexity
		est := ""
		if p.Estimated {
			est = " (time estimated)"
		}
		fmt.Fprintf(&b, "%2d. %-22s HellaSwag %5.1f  WinoGrande %5.1f  %d min%s\n", i+1, r.ID, p.HellaSwag, p.WinoGrande, p.Minutes, est)
	}
	return b.String()
}

func (m *menu) helpEval() string {
	if m.job == jobPPL {
		return m.helpPerplexity()
	}
	if m.evalNow != "" {
		return "A test is running. Each model's result is written into the config file when that model is done; the list follows."
	}
	s := "Eval: the ranking test (llm-provision eval). Models without a result are ticked.\n\nThe time per model is " +
		"based on its last run, or estimated from the models already measured and the model's speed.\n"
	if m.job == jobBench {
		s = "Bench: llm-provision bench through Lemonade's API: chat models on ROCm and Vulkan, with each model's engines shown next to them; image and video models on each GPU they fit. Models without a result are ticked.\n\nMost of the time is loading the model, once per backend or engine, and the 32k-token prompt.\n"
	}
	if m.evalCur < len(m.evalIDs) {
		r := m.row(m.evalIDs[m.evalCur])
		mins, basis := m.minutes(r)
		s += "\n" + hdr(r.ID) + fmt.Sprintf("\nabout %s (%s)\n", hm(mins), basis)
		if r.Eval != nil {
			s += "\nLast result: " + r.Eval.Summary() + "\n"
		}
	}
	return s
}

// toggleDefault makes the chat model under the cursor the default (only one is); on the default it removes the mark.
func (m *menu) toggleDefault() {
	r, ok := m.curModel()
	if !ok {
		m.msg = "move the cursor to a model first"
		return
	}
	if typeOf(*r) != "chat" {
		m.msg = r.ID + " cannot be the default: the default is a chat model"
		return
	}
	if r.Default {
		r.Default = false
		m.msg = r.ID + " is no longer the default"
		if back := m.keepDefault(r.ID); back != "" {
			m.msg += "; " + back + " stays the default"
		}
		return
	}
	if m.fit(*r) == setNever { // it would fail at every Lemonade start
		need := r.RAMGiB
		if kvKnown(*r) {
			need = int(memAt(*r, memCtxOf(*r)) + 0.999)
		}
		m.msg = fmt.Sprintf("%s cannot be the default: about %d GiB needed at %s tokens, more than the %d GiB this machine can give; choose a smaller context (CTX) first", r.ID, need, ctxStr(ctxOf(*r)), bestLimit(m.e))
		return
	}
	if !r.Install {
		m.toggleInstall()
		if !r.Install {
			return
		}
	}
	was, _ := m.defaultChange()
	for i := range m.rows {
		m.rows[i].Default = false
	}
	r.Default = true
	m.msg = r.ID + " becomes the default on apply: loaded after every Lemonade start; OpenCode and DeepSeek Harness start with it"
	if was != "" && was != r.ID {
		m.msg = r.ID + " becomes the default on apply, instead of " + was + " (until then " + was + " stays the default; one step on, [ ], gives it back)"
	}
	if !kvKnown(*r) && ctxOf(*r) > r.Options.Ctx {
		m.msg = r.ID + " becomes the default on apply. Warning: " + kvUnknownMsg(*r, ctxOf(*r))
	}
	m.rebuild()
}

// cycleInst is space / Enter on INST: [ ] -> [x] install -> [D] install and make it the default -> [ ] remove. A
// model that cannot be the default (not a chat model) goes [ ] -> [x] -> [ ].
func (m *menu) cycleInst() {
	r, ok := m.curModel()
	if !ok {
		m.msg = "move the cursor to a model first"
		return
	}
	switch {
	case !r.Install:
		m.toggleInstall()
	case !r.Default && typeOf(*r) == "chat":
		m.toggleDefault()
	default:
		id := r.ID // toggleInstall can drop an engine row from the rows
		r.Default = false
		m.toggleInstall()
		back := m.keepDefault(id)
		switch {
		case back != "":
			m.msg += "; " + back + " stays the default"
		case m.orig[id].Default:
			m.msg = id + " is no longer the default; on apply it is removed and no model is loaded at start (apply asks first)"
		}
	}
}

// keepDefault gives the default back to the model that was the default when the menu opened, when the model that
// just lost it (gone) only had it as a pending change: the INST cycle passes [D] on the way to [ ], and taking a
// model through [D] to remove it must not leave the machine without a default. It returns that model's id, "" when
// nothing changed (another model is the default, gone was the default itself, or the old default is not installed).
func (m *menu) keepDefault(gone string) string {
	for _, r := range m.rows {
		if r.Default {
			return ""
		}
	}
	was := ""
	for _, r := range m.rows {
		if m.orig[r.ID].Default {
			was = r.ID
		}
	}
	if was == "" || was == gone {
		return ""
	}
	if i := m.rowIndex(was); i >= 0 && m.rows[i].Install {
		m.rows[i].Default = true
		m.rebuild()
		return was
	}
	return ""
}

// defaultChange is the default model before and after the pending changes ("" = none).
func (m *menu) defaultChange() (was, now string) {
	for _, r := range m.rows {
		if m.orig[r.ID].Default {
			was = r.ID
		}
		if r.Default {
			now = r.ID
		}
	}
	return
}
