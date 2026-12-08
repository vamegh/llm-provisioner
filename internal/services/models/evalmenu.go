package models

// The models menu parts for eval (e), perplexity (p) and the helper (h).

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

// EvalUnit and PerplexityUnit are the background jobs the menu starts (they survive leaving the menu or losing ssh).
const (
	EvalUnit       = "llm-eval"
	PerplexityUnit = "llm-perplexity"
)

// stopHint tells how to stop a running eval or perplexity run.
const stopHint = "sudo systemctl stop " + EvalUnit + " " + PerplexityUnit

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

// evalMinutes is the expected length of one model's eval and what the number is based on: its own last run, the
// measured runs of other models scaled by generation speed, or a rough guess when no model was measured yet.
func pplMinutes(rows []config.Model, r config.Model) (int, string) {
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

func evalMinutes(rows []config.Model, r config.Model) (int, string) {
	if r.Eval != nil && r.Eval.Minutes > 0 && r.Eval.Incomplete == "" {
		return r.Eval.Minutes, "its last run"
	}
	var work, nWork, mins, n float64
	for _, x := range rows {
		if x.Eval == nil || x.Eval.Minutes <= 0 || x.Eval.Incomplete != "" {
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
	res := config.EvalResults(m.e.O.ConfigFile)
	ppl := config.PerplexityResults(m.e.O.ConfigFile)
	for i := range m.rows {
		m.rows[i].Eval = res[m.rows[i].ID]
		m.rows[i].Perplexity = ppl[m.rows[i].ID]
	}
	config.RankByEval(m.rows)
	m.rebuild()
}

// evalCandidates are the installed chat models (the ones eval can test), unranked first.
func (m *menu) evalCandidates() []string {
	var un, ranked []string
	for _, r := range m.rows {
		if recordedDisk(r.ID) == "" || !servedChat(r) {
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
	if m.ppl {
		return r.Perplexity == nil
	}
	return r.Eval == nil || r.Eval.Incomplete != ""
}

func (m *menu) minutes(r config.Model) (int, string) {
	if m.ppl {
		return pplMinutes(m.rows, r)
	}
	return evalMinutes(m.rows, r)
}

// openPerplexity opens the perplexity screen (like the eval screen, for llm-provision perplexity).
func (m *menu) openPerplexity() {
	m.ppl = true
	m.openEval()
	if m.md != mdEval {
		m.ppl = false
	}
}

// openEval opens the eval screen with the installed models that have no result ticked.
func (m *menu) openEval() {
	m.evalNow = EvalRunning()
	m.evalIDs, m.evalSel, m.evalCur = m.evalCandidates(), map[string]bool{}, 0
	if m.evalNow == "" && len(m.evalIDs) == 0 {
		m.msg = "no installed chat model to evaluate (tick one and apply first)"
		return
	}
	for _, id := range m.evalIDs {
		m.evalSel[id] = m.needsRun(m.row(id))
	}
	m.md = mdEval
}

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
			m.md, m.ppl = mdNone, false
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
	case "enter":
		if _, n := m.evalTotal(); n == 0 {
			m.msg = "tick at least one model (space)"
			return m, nil
		}
		m.startEval()
		m.md, m.ppl = mdNone, false
	case "esc", "q":
		m.md = mdNone
		m.ppl = false
	}
	return m, nil
}

// startEval runs llm-provision eval for the ticked models as the background unit llm-eval.
func (m *menu) startEval() {
	var ids []string
	for _, id := range m.evalIDs {
		if m.evalSel[id] {
			ids = append(ids, id)
		}
	}
	bin, err := os.Executable()
	if err != nil {
		bin = paths.BinPath
	}
	unit, cmd := EvalUnit, "eval"
	if m.ppl {
		unit, cmd = PerplexityUnit, "perplexity"
	}
	args := append([]string{"--unit=" + unit, "--collect", "--property=OOMScoreAdjust=-900", bin, "--config", m.e.O.ConfigFile, cmd}, ids...)
	if out, err := exec.Command("systemd-run", args...).CombinedOutput(); err != nil {
		m.msg = fmt.Sprintf("%s did not start: %v: %s", cmd, err, strings.TrimSpace(string(out)))
		return
	}
	m.evalNow = cmd + " starting: " + strings.Join(ids, ", ")
	m.msg = cmd + " started in the background (journalctl -u " + unit + " -f follows it)"
}

func (m *menu) evalLines() []string {
	if m.evalNow != "" {
		return []string{"", "  " + stWarn.Render("Running: ") + m.evalNow, "",
			"  Results appear in the list as each model finishes. Eval and perplexity never run at the same time.",
			"  Follow it: " + stVal.Render("journalctl -u "+EvalUnit+" -f") + " (or " + PerplexityUnit + ")   Stop it: " + stVal.Render(stopHint),
			"", "  " + stKey.Render("Esc") + " back to the list"}
	}
	l := []string{"", "  Eval tests each ticked model: the 50 KB ledger, the 100 KB plan and 10 Go tasks (two attempts).",
		"  The result is written into the config file and ranks the model.", ""}
	if m.ppl {
		l = []string{"", "  Perplexity runs llama.cpp's llama-perplexity on each ticked model: HellaSwag and WinoGrande,",
			"  400 tasks each. Information only: it does not change the rank. The help panel has the caveats.", ""}
	}
	for i, id := range m.evalIDs {
		r := m.row(id)
		mins, _ := m.minutes(r)
		st := stDim.Render("no result")
		switch {
		case m.ppl && r.Perplexity != nil:
			st = fmt.Sprintf("HellaSwag %.1f, WinoGrande %.1f (%s)", r.Perplexity.HellaSwag, r.Perplexity.WinoGrande, r.Perplexity.Date)
		case m.ppl:
		case r.Eval != nil && r.Eval.Incomplete != "":
			st = stWarn.Render("incomplete (" + r.Eval.Date + "), not ranked")
		case r.Eval != nil:
			st = fmt.Sprintf("rank %s, score %.1f (%s)", r.Rank, r.Eval.Score, r.Eval.Date)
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
	return append(l, "",
		"  "+stWarn.Render(fmt.Sprintf("%d model(s), about %s.", n, hm(t)))+" While it runs Lemonade's models are loaded and unloaded:",
		"  other chat requests wait or are slow, and Apply is refused. It runs in the background:",
		"  you can leave the menu.", "",
		"  "+stKey.Render("space")+" tick   "+stKey.Render("Enter")+" start   "+stKey.Render("Esc")+" back to the list")
}

// perplexityCaveats explain what the llama-perplexity scores mean and what they do not.
const perplexityCaveats = "These scores come from llama.cpp's llama-perplexity tool. It makes the model write nothing: for every task it measures how likely the model finds each possible answer. HellaSwag: which of 4 endings of an everyday scene is most likely. WinoGrande: which of 2 things a pronoun means. 400 tasks each, % correct.\n\nCaveats: they are NOT in the score or the rank. The text is given raw, without the model's chat format; the data sets are public and probably in the training data; across model families they often disagree with our own tests (Gemma 4 scores low here and well in eval). They are useful to compare quantizations of the same model (a lower score shows quantization damage)."

// pplOrder lists the models with a perplexity result, best average first.
func pplOrder(rows []config.Model) []config.Model {
	var l []config.Model
	for _, r := range rows {
		if r.Perplexity != nil {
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
	if m.ppl {
		return m.helpPerplexity()
	}
	if m.evalNow != "" {
		return "Eval is running. Each model's result is written into the config file when that model is done; the ranks in the list follow."
	}
	s := "Eval: the ranking test (llm-provision eval). Models without a result are ticked.\n\nThe time per model is " +
		"based on its last run, or estimated from the models already measured and the model's speed.\n"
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

// toggleHelper makes the chat model under the cursor the helper (only one is); on the helper it removes the mark.
func (m *menu) toggleHelper() {
	r, ok := m.curModel()
	if !ok {
		m.msg = "move the cursor to a model first"
		return
	}
	if !llamaChat(*r) {
		m.msg = r.ID + " cannot be the helper: the helper is a llama.cpp (GGUF) chat model"
		return
	}
	if r.Helper {
		r.Helper = false
		m.msg = r.ID + " is no longer the helper (after apply there is none)"
		return
	}
	if !r.Install {
		m.toggleInstall()
		if !r.Install {
			return
		}
	}
	for i := range m.rows {
		m.rows[i].Helper = false
	}
	r.Helper = true
	_, why := pairing(m.e, m.chosen())
	m.msg = r.ID + " becomes the helper on apply: " + why
	m.rebuild()
}

// chosen are the ticked models.
func (m *menu) chosen() []config.Model {
	var l []config.Model
	for _, r := range m.rows {
		if r.Install {
			l = append(l, r)
		}
	}
	return l
}

// helperChange is the helper before and after the pending changes ("" = none).
func (m *menu) helperChange() (was, now string) {
	for _, r := range m.rows {
		if m.orig[r.ID].Helper {
			was = r.ID
		}
		if r.Helper {
			now = r.ID
		}
	}
	return
}

// helperLines are the helper part of the apply screen: the change and whether the helper fits next to the main
// models (when not, every helper call reloads the main model).
func (m *menu) helperLines() []string {
	was, now := m.helperChange()
	var l []string
	if was != now {
		l = append(l, "  "+stVal.Render(fmt.Sprintf("Helper: %s → %s", sys.OrStr(was, "none"), sys.OrStr(now, "none"))))
	}
	if h, ok := helperOf(m.chosen()); ok {
		n, why := pairing(m.e, m.chosen())
		st := stDim
		if n == 1 {
			st = stWarn
		}
		l = append(l, "  "+st.Render("Helper "+h.ID+": "+why))
	}
	return l
}
