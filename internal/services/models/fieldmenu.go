package models

// The fields of a model row that open a small menu on Enter: BENCH (run the benchmark, choose the backend),
// SAMPLING (change the maker's sampling values), EVAL (run the full or quick eval) and PPL (run llama-perplexity).

import (
	"fmt"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/sys"
)

// act is one choice of a field menu.
type act struct {
	label string
	on    bool   // the current choice (backend)
	note  string // dim text after the label
	do    func() // nil = a heading
}

// ---- BENCH ------------------------------------------------------------------------------------------------------

// backendInUse is the backend a model runs on and why: the user's choice, the fastest measured one or the catalog's.
func (m *menu) backendInUse(r config.Model) (string, string) {
	b := modelOpts(m.e, r).Backend
	switch {
	case strings.Contains(modelOpts(m.e, r).Device, ","):
		return b, "both GPUs at this context: only Vulkan drives the external GPU here"
	case onEGPU(m.e, r):
		return b, "a helper on the external GPU runs with Vulkan"
	case r.Backend != "":
		return b, "your choice"
	case r.Bench != nil && r.Bench.Fastest != "":
		return b, "the fastest one measured"
	}
	return b, "the catalog's default (not measured yet)"
}

// speedOf is the generation speed shown in BENCH: measured by llm-provision bench on the backend in use, else the
// catalog's speed_tps. est = not measured here.
func (m *menu) speedOf(r config.Model) (tps float64, est bool) {
	if r.Bench != nil {
		if v := r.Bench.TG(modelOpts(m.e, r).Backend); v > 0 {
			return v, false
		}
	}
	return r.SpeedTPS, true
}

// benchText is the BENCH cell: tokens/s and R (ROCm) or V (Vulkan).
func (m *menu) benchText(r config.Model) string {
	v, _ := m.speedOf(r)
	if v == 0 {
		return "?"
	}
	b := "V"
	if modelOpts(m.e, r).Backend == "rocm" {
		b = "R"
	}
	return fmt.Sprintf("%.0f%s", v, b)
}

func (m *menu) benchActs(r *config.Model) []act {
	id := r.ID
	mins, _ := benchMinutes(m.rows, *r)
	l := []act{{label: "Run the benchmark (ROCm and Vulkan)", note: "about " + hm(mins), do: func() { m.runOne(jobBench, id) }}}
	def := "fastest measured"
	if r.Bench != nil && r.Bench.Fastest != "" {
		def += " (" + r.Bench.Fastest + ")"
	} else {
		ro := *r
		ro.Backend, ro.Bench = "", nil
		def = "the catalog's default (" + modelOpts(m.e, ro).Backend + ", not measured yet)"
	}
	set := func(b string) func() {
		return func() {
			r.Backend = b
			m.md = mdNone
			m.msg = id + ": backend " + sys.OrStr(b, "fastest measured") + " on apply"
		}
	}
	l = append(l, act{label: "Backend: " + def, on: r.Backend == "", do: set("")})
	l = append(l, act{label: "Backend: ROCm", on: r.Backend == "rocm", do: set("rocm")})
	l = append(l, act{label: "Backend: Vulkan", on: r.Backend == "vulkan", do: set("vulkan")})
	return l
}

func (m *menu) helpBench(r config.Model) string {
	var b strings.Builder
	b.WriteString(hdr(r.ID) + "\n\n")
	fmt.Fprintf(&b, "BENCH: how fast the model writes (tokens/s; a token is about 3/4 of a word) on the backend it uses: R = ROCm, V = Vulkan. "+
		"llm-provision bench measures both with llama-bench (%d-token prompt, 128 tokens written, one run each). "+
		"The faster one (less time for %d prompt + %d written tokens, a typical agent turn) becomes the backend unless you choose one.\n\n", config.BenchPrompt, config.BenchPrompt, config.BenchAnswer)
	if x := r.Bench; x != nil {
		row := func(name, key string, pp, tg float64) {
			if pp <= 0 {
				fmt.Fprintf(&b, "  %-7s %s\n", name, stDim.Render("no result"))
				return
			}
			st := stText
			if x.Fastest == key {
				st = stOK
			}
			b.WriteString(st.Render(fmt.Sprintf("  %-7s prompt %7.1f t/s  writing %6.1f t/s  %5.1f s", name, pp, tg, x.Seconds(key))) + "\n")
		}
		fmt.Fprintf(&b, "%s (%s, %d min)\n", hdr("Measured"), x.Date, x.Minutes)
		row("ROCm", "rocm", x.ROCmPP, x.ROCmTG)
		row("Vulkan", "vulkan", x.VulkanPP, x.VulkanTG)
		fmt.Fprintf(&b, "Fastest: %s\n", stOK.Render(x.Fastest))
		if x.Notes != "" {
			b.WriteString(stDim.Render(x.Notes) + "\n")
		}
	} else {
		b.WriteString(stDim.Render("Not benchmarked on this machine yet.") + "\n")
		if r.SpeedTPS > 0 {
			fmt.Fprintf(&b, "The catalog says about %s tokens/s (%s).\n", stVal.Render(fmt.Sprintf("%.0f", r.SpeedTPS)),
				map[bool]string{true: "an estimate", false: "measured on this kind of machine"}[r.SpeedEst])
		}
	}
	be, why := m.backendInUse(r)
	fmt.Fprintf(&b, "\nBackend in use: %s (%s).\n", stVal.Render(be), why)
	if c := m.rowChange(r); c.sign == "*" && r.Backend != m.orig[r.ID].Backend {
		b.WriteString(stWarn.Render("Changed: applies when you apply.") + "\n")
	}
	b.WriteString("\n" + stKey.Render("Enter") + ": run the benchmark or choose the backend. " + stKey.Render("b") + " opens the benchmark screen for several models.")
	return b.String()
}

// ---- EVAL and PPL ---------------------------------------------------------------------------------------------

func (m *menu) evalActs(r *config.Model) []act {
	id := r.ID
	full, _ := evalMinutes(m.rows, *r)
	quick, _ := quickMinutes(m.rows, *r)
	return []act{
		{label: "Run the full eval", note: "ledger, plan, 10 Go tasks; about " + hm(full), do: func() { m.quick = false; m.runOne(jobEval, id) }},
		{label: "Run the quick eval", note: "ledger, 3 Go tasks, 16k thinking; about " + hm(quick), do: func() { m.quick = true; m.runOne(jobEval, id) }},
	}
}

func (m *menu) pplActs(r *config.Model) []act {
	id := r.ID
	var l []act
	for _, t := range pplTests {
		t := t
		mins, _ := pplMinutes(m.rows, *r, t)
		l = append(l, act{label: "Run " + pplTestName(t), note: "about " + hm(mins), do: func() { m.pplTest = t; m.runOne(jobPPL, id) }})
	}
	return l
}

// runOne starts a test on one model (the field menus).
func (m *menu) runOne(job, id string) {
	m.md = mdNone
	if why := m.testable(m.row(id), job); why != "" {
		m.msg = why
		return
	}
	m.startJob(job, []string{id})
}

// pplText is the PPL cell: the average of the two scores.
func pplText(r config.Model) string {
	if r.Perplexity != nil && r.Perplexity.Failed() {
		return "failed"
	}
	if r.Perplexity == nil || r.Perplexity.Average() == 0 {
		return "-"
	}
	return fmt.Sprintf("%.0f", r.Perplexity.Average())
}

// evalText is the EVAL cell: the rank, q when a quick eval ranked it.
func evalText(r config.Model) string {
	switch {
	case r.Rank == "":
		return "-"
	case r.Eval != nil && r.Eval.Quick():
		return r.Rank + "q"
	}
	return r.Rank
}

func (m *menu) helpPPL(r config.Model) string {
	var b strings.Builder
	b.WriteString(hdr(r.ID) + "\n\n")
	b.WriteString("PPL: the average of the two llama-perplexity scores (% correct). " + perplexityCaveats + "\n\n")
	if p := r.Perplexity; p != nil {
		place, of := pplPlace(m.rows, r.ID)
		est := ""
		if p.Estimated {
			est = ", time estimated"
		}
		fmt.Fprintf(&b, "%s\n  HellaSwag  %s\n  WinoGrande %s\n", hdr("Result"), pplScore(p.HellaSwag, p.Note("hellaswag")), pplScore(p.WinoGrande, p.Note("winogrande")))
		if place > 0 {
			fmt.Fprintf(&b, "  place %d of %d by their average (%s, %d min%s)\n", place, of, p.Date, p.Minutes, est)
		} else {
			fmt.Fprintf(&b, "  %s, %d min%s\n", p.Date, p.Minutes, est)
		}
		b.WriteString(pplNotes(*p))
	} else {
		b.WriteString(stDim.Render("No result yet.") + "\n")
	}
	b.WriteString("\n" + stKey.Render("Enter") + ": run HellaSwag, WinoGrande or both. " + stKey.Render("p") + " opens the perplexity screen for several models.")
	return b.String()
}

func pplScore(v float64, note string) string {
	if v == 0 && note != "" {
		return stWarn.Render("failed")
	}
	if v == 0 {
		return stDim.Render("not run")
	}
	return stVal.Render(fmt.Sprintf("%.1f %%", v))
}

// pplNotes lists why tests have no score ("" when none failed).
func pplNotes(p config.PerplexityResult) string {
	if p.Notes == "" {
		return ""
	}
	s := "\n" + stWarn.Render("Why there is no score") + "\n"
	for _, l := range strings.Split(p.Notes, "\n") {
		s += "  " + l + "\n"
	}
	return s
}

// ---- SAMPLING ---------------------------------------------------------------------------------------------------

// sampParams are the sampling values a model can set (llama-server defaults; a client can still send its own).
var sampParams = []struct{ key, label, what string }{
	{"temp", "temperature", "randomness: higher writes more varied text, lower more predictable text"},
	{"top_p", "top-p", "keeps the most likely tokens that together reach this probability (1 = off)"},
	{"top_k", "top-k", "keeps only this many of the most likely tokens (0 = off)"},
	{"min_p", "min-p", "drops tokens less likely than this share of the most likely one (0 = off)"},
	{"repeat_penalty", "repeat penalty", "makes recently used tokens less likely (1 = off)"},
	{"presence_penalty", "presence penalty", "makes every token already used less likely (0 = off)"},
}

func fnum(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// sampGet is one value of a sampling set ("" = not set).
func sampGet(s *config.Sampling, key string) string {
	if s == nil {
		return ""
	}
	f := map[string]*float64{"temp": s.Temp, "top_p": s.TopP, "min_p": s.MinP, "repeat_penalty": s.RepeatPenalty, "presence_penalty": s.PresencePen}
	if key == "top_k" {
		if s.TopK == nil {
			return ""
		}
		return strconv.Itoa(*s.TopK)
	}
	if v := f[key]; v != nil {
		return fnum(*v)
	}
	return ""
}

// sampSet sets one value of a sampling set (val "" = remove it). It checks the range.
func sampSet(s *config.Sampling, key, val string) error {
	if key == "top_k" {
		if val == "" {
			s.TopK = nil
			return nil
		}
		n, err := strconv.Atoi(val)
		if err != nil || n < 0 {
			return fmt.Errorf("top-k is a whole number, 0 or more")
		}
		s.TopK = &n
		return nil
	}
	p := map[string]**float64{"temp": &s.Temp, "top_p": &s.TopP, "min_p": &s.MinP, "repeat_penalty": &s.RepeatPenalty, "presence_penalty": &s.PresencePen}[key]
	if p == nil {
		return fmt.Errorf("unknown sampling value %s", key)
	}
	if val == "" {
		*p = nil
		return nil
	}
	v, err := strconv.ParseFloat(val, 64)
	lim := map[string][2]float64{"temp": {0, 5}, "top_p": {0, 1}, "min_p": {0, 1}, "repeat_penalty": {0, 5}, "presence_penalty": {-2, 2}}[key]
	if err != nil || v < lim[0] || v > lim[1] {
		return fmt.Errorf("%s is a number from %s to %s", key, fnum(lim[0]), fnum(lim[1]))
	}
	*p = &v
	return nil
}

// sampChanged: the model's own sampling values differ from the config file's.
func sampChanged(a, b config.Model) bool {
	return a.SamplingSet.Args() != b.SamplingSet.Args()
}

// sampText is the SAMPLING cell: def = the maker's values, own = changed by you, - = none known.
func sampText(r config.Model) string {
	switch {
	case r.SamplingSet != nil && r.SamplingSet.Args() != "":
		return "own"
	case r.Sampling != nil && r.Sampling.Args() != "":
		return "def"
	}
	return "-"
}

func (m *menu) sampActs(r *config.Model) []act {
	var l []act
	for _, p := range sampParams {
		p := p
		maker, own := sampGet(r.Sampling, p.key), sampGet(r.SamplingSet, p.key)
		cur := sys.OrStr(own, maker)
		note := "maker: " + sys.OrStr(maker, "not set")
		if own != "" {
			note = "yours (maker: " + sys.OrStr(maker, "not set") + ")"
		}
		l = append(l, act{label: fmt.Sprintf("%-17s %-6s", p.label, sys.OrStr(cur, "-")), on: own != "", note: note, do: func() {
			m.openInput("samp:"+p.key, cur)
		}})
	}
	return append(l, act{label: "Reset all to the maker's values", do: func() {
		r.SamplingSet = nil
		m.md = mdNone
		m.msg = r.ID + ": the maker's sampling on apply"
	}})
}

// setSampling sets one of the current model's sampling values from the input field ("" = the maker's value).
func (m *menu) setSampling(key, val string) {
	r, ok := m.curModel()
	if !ok {
		return
	}
	s := config.Sampling{}
	if r.SamplingSet != nil {
		s = *r.SamplingSet
	}
	if val != "" && val == sampGet(r.Sampling, key) { // the maker's value: no change of its own
		val = ""
	}
	if err := sampSet(&s, key, val); err != nil {
		m.msg = err.Error()
		return
	}
	r.SamplingSet = &s
	if s.Args() == "" {
		r.SamplingSet = nil
	}
}

func (m *menu) helpSamp(r config.Model) string {
	var b strings.Builder
	b.WriteString(hdr(r.ID) + "\n\n")
	b.WriteString("SAMPLING: how the model picks each next token. The tool writes these values as the model's llama-server defaults (a client can still send its own). " +
		"def = the maker's recommended values, own = you changed at least one.\n\n")
	fmt.Fprintf(&b, "%s\n  %-16s %6s %6s %6s\n", hdr("Values"), "", "maker", "yours", "in use")
	use := r.SamplingInUse()
	for _, p := range sampParams {
		own := sampGet(r.SamplingSet, p.key)
		st := stText
		if own != "" {
			st = stVal
		}
		b.WriteString(st.Render(fmt.Sprintf("  %-16s %6s %6s %6s", p.label, sys.OrStr(sampGet(r.Sampling, p.key), "-"), sys.OrStr(own, "-"), sys.OrStr(sampGet(use, p.key), "-"))) + "\n")
	}
	if r.Sampling != nil && r.Sampling.Source != "" {
		b.WriteString("\n" + hdr("Recommended by") + "\n" + stDim.Render(r.Sampling.Source) + "\n")
	}
	if a := use.Args(); a != "" {
		b.WriteString("\nllama-server gets: " + stVal.Render(a) + "\n")
	}
	if sampChanged(r, m.orig[r.ID]) {
		b.WriteString(stWarn.Render("Changed: applies when you apply.") + "\n")
	}
	b.WriteString("\n" + hdr("What they do") + "\n")
	for _, p := range sampParams {
		fmt.Fprintf(&b, "  %s: %s\n", p.label, stDim.Render(p.what))
	}
	b.WriteString("\n" + stKey.Render("Enter") + ": change a value (empty = the maker's) or reset all.")
	return b.String()
}

// ---- the field menu -------------------------------------------------------------------------------------------

// openAct opens the menu of the focused field of the current model.
func (m *menu) openAct() {
	r, ok := m.curModel()
	if !ok {
		m.msg = "move the cursor to a model first"
		return
	}
	switch m.col {
	case colHelper:
		if !servedChat(*r) {
			m.msg = r.ID + " is not a chat model: only chat models have helpers"
			return
		}
		m.acts = m.helperActs(r)
	case colSpeed:
		if !llamaChat(*r) {
			m.msg = r.ID + " is not a llama.cpp (GGUF) chat model: it has no ROCm / Vulkan choice"
			return
		}
		m.acts = m.benchActs(r)
	case colSamp:
		if !llamaChat(*r) {
			m.msg = r.ID + " is not a llama.cpp (GGUF) chat model: the tool sets no sampling for it"
			return
		}
		m.acts = m.sampActs(r)
	case colRank:
		m.acts = m.evalActs(r)
	case colPPL:
		m.acts = m.pplActs(r)
	default:
		return
	}
	if m.md != mdAct {
		m.actCur = 0
	}
	m.actCur = min(m.actCur, len(m.acts)-1)
	m.md = mdAct
}

func (m *menu) keyAct(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "up", "k":
		if m.actCur > 0 {
			m.actCur--
		}
	case "down", "j":
		if m.actCur < len(m.acts)-1 {
			m.actCur++
		}
	case "enter", " ":
		if a := m.acts[m.actCur]; a.do != nil {
			a.do()
			if m.md == mdAct { // still open (a value changed): show the new values
				m.openAct()
			}
		}
	case "esc", "q":
		if m.col == colHelper && m.helperRole != "" { // back to the roles
			m.helperRole = ""
			m.openAct()
			break
		}
		m.md = mdNone
	}
	return m, nil
}

func (m *menu) actTitle() string {
	r, _ := m.curModel()
	id := ""
	if r != nil {
		id = r.ID + ": "
	}
	if m.col == colHelper && m.helperRole != "" {
		return id + "helpers: " + strings.ToLower(roleLabel[m.helperRole])
	}
	return id + map[colID]string{colHelper: "helpers", colSpeed: "benchmark and backend", colSamp: "sampling", colRank: "eval", colPPL: "perplexity"}[m.col]
}

func (m *menu) actLines() []string {
	l := []string{""}
	for i, a := range m.acts {
		mark := "   "
		if (m.col == colSpeed && i > 0) || (m.col == colHelper && m.helperRole != "") {
			mark = map[bool]string{true: stOK.Render("(•)"), false: "( )"}[a.on]
		}
		if m.col == colSamp && i < len(sampParams) && a.on {
			mark = stVal.Render(" * ")
		}
		t := mark + " " + a.label
		if a.note != "" {
			t += "   " + stDim.Render(a.note)
		}
		if i == m.actCur {
			l = append(l, stKey.Render("  ▶ ")+stFocus.Render(ansi.Strip(t)))
		} else {
			l = append(l, "    "+t)
		}
	}
	hint := []string{"  ↑↓ choose   Enter do it   Esc back"}
	if m.col == colSamp {
		hint = []string{"  ↑↓ choose   Enter change (empty = the maker's value)   Esc back", "  * = your value; changes apply on Apply"}
	}
	if m.col == colSpeed {
		hint = append(hint, "  A backend change applies on Apply; the benchmark starts at once.")
	}
	if m.col == colHelper {
		hint = []string{"  ↑↓ choose   Enter open the role   Esc back", "  Only helpers that run next to the model without swapping are listed; changes apply on Apply"}
		if m.helperRole != "" {
			hint = []string{"  ↑↓ choose   Enter use it   Esc back to the roles", "  Best place first: external GPU, NPU, iGPU next to the model"}
		}
	}
	l = append(l, "")
	for _, h := range hint {
		l = append(l, stDim.Render(h))
	}
	return l
}
