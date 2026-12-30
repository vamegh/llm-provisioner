package models

// The fields of a model row that open a small menu on Enter: BENCH (run the benchmark, choose the backend, tick the
// engines), SLOTS (requests at once), SAMPLING (change the maker's sampling values), EVAL (run the full or quick
// eval) and PPL (run llama-perplexity).

import (
	"fmt"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/hw"
	"llm-provisioner/internal/sys"
)

// act is one choice of a field menu.
type act struct {
	label string
	on    bool   // the current choice (backend), or ticked (check)
	check bool   // a check box ([x] / [ ]) instead of a choice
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
		return b, "a helper on the external GPU (ROCm when llama.cpp was built for it, else Vulkan)"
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
	if r.Bench != nil && (pulled(r) || r.IsRow()) && len(r.Bench.Engines) > 0 && r.Bench.Engines[0].TG > 0 { // vLLM, NPU, engine models and rows: their one engine
		return r.Bench.Engines[0].TG, false
	}
	if r.Bench != nil {
		if v := r.Bench.TG(modelOpts(m.e, r).Backend); v > 0 {
			return v, false
		}
	}
	return r.SpeedTPS, true
}

// benchText is the BENCH cell: tokens/s and R (ROCm), V (Vulkan) or E (the Lemonade engine of a pulled model or an
// engine row).
func (m *menu) benchText(r config.Model) string {
	if r.Media() { // seconds per image or clip, the fastest place
		if s, _ := bestMedia(r); s > 0 {
			return fmt.Sprintf("%.0fs", s)
		}
		return "?"
	}
	v, _ := m.speedOf(r)
	if v == 0 {
		return "?"
	}
	b := "V"
	switch {
	case pulled(r) || r.IsRow():
		b = "E"
	case modelOpts(m.e, r).Backend == "rocm":
		b = "R"
	}
	return fmt.Sprintf("%.0f%s", v, b)
}

func (m *menu) benchActs(r *config.Model) []act {
	id := r.ID
	mins, _ := benchMinutes(m.rows, *r)
	if r.Media() { // images or clips with fixed prompts; the model's GPU
		l := []act{{label: "Run the benchmark (seconds per image, the images are kept)", do: func() { m.runOne(jobBench, id) }}}
		return append(l, m.mediaGPUActs(r)...)
	}
	if pulled(*r) || r.IsRow() { // vLLM, NPU, engine models and rows: one engine, no backend choice
		l := []act{{label: "Run the benchmark", note: "about " + hm(mins), do: func() { m.runOne(jobBench, id) }}}
		if g, why := limitGPU(m.e, *r); g != "" {
			l = append(l, act{label: stDim.Render("GPU: " + gpuLabel(g) + " only: " + why)})
		}
		return l
	}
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
	l = append(l, m.gpuActs(r)...)
	return append(l, m.engineActs(r)...)
}

// gpuActs choose the GPU a llama.cpp model runs and is benchmarked on (options.device): automatic (the iGPU, both
// GPUs when it does not fit, the external GPU for a helper placed there), the iGPU or the external GPU.
func (m *menu) gpuActs(r *config.Model) []act {
	if !m.e.HW.HaveDGPU {
		return nil
	}
	id := r.ID
	ig, eg := gpuDevices(m.e)
	set := func(dev, what string) func() {
		return func() {
			r.Options.Device = dev
			m.md = mdNone
			m.msg = id + ": GPU " + what + " on apply (and in llm-provision bench)"
		}
	}
	cur := strings.TrimLeft(r.Options.Device, "ROCmVulkan")
	eNote := fmt.Sprintf("%.0f GiB", m.e.HW.DGPUs[0].VRAMGiB)
	if need := memAt(*r, memCtxOf(*r)); kvKnown(*r) && need > float64(eLimit(m.e)) {
		eNote += fmt.Sprintf("; needs about %.0f GiB at this context: lower CONTEXT or it fails to load", need)
	}
	return []act{
		{label: "GPU: automatic", on: r.Options.Device == "", note: "the iGPU; both GPUs when it does not fit; the external GPU when it is a helper placed there", do: set("", "automatic")},
		{label: "GPU: iGPU" + gpuName(m.e.HW.IGPU), on: r.Options.Device != "" && cur == strings.TrimLeft(ig, "Vulkan"), do: set(ig, "iGPU")},
		{label: "GPU: external GPU" + gpuName(&m.e.HW.DGPUs[0]), on: r.Options.Device != "" && cur == strings.TrimLeft(eg, "Vulkan"), note: eNote, do: set(eg, "external GPU")},
	}
}

// gpuName is " (name)" of a GPU ("" when unknown).
func gpuName(g *hw.GPU) string {
	if g == nil || g.Name == "" {
		return ""
	}
	return " (" + shortGPUName(g.Name) + ")"
}

// shortGPUName is the marketing name of an lspci GPU name: the last bracketed part, its last "/" choice, without
// "Graphics" ("... Strix Halo [Radeon Graphics / Radeon 8050S Graphics / Radeon 8060S Graphics] (rev c1)" ->
// "Radeon 8060S", "... Navi 48 [RX 9070/9070 XT] (rev c0)" -> "RX 9070/9070 XT").
func shortGPUName(n string) string {
	if i := strings.LastIndex(n, " (rev "); i > 0 {
		n = n[:i]
	}
	a, b := strings.LastIndex(n, "["), strings.LastIndex(n, "]")
	if a < 0 || b < a {
		return n
	}
	n = n[a+1 : b]
	if strings.Contains(n, " / ") {
		l := strings.Split(n, " / ")
		n = l[len(l)-1]
	}
	if s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(n), "Graphics")); s != "" {
		return s
	}
	return n
}

// gpuDevices are the Vulkan device names of the iGPU and the external GPU in the boot order (gpu_first).
func gpuDevices(e *env.Env) (igpu, egpu string) {
	if e.O.GPUFirst == "egpu" {
		return "Vulkan1", "Vulkan0"
	}
	return "Vulkan0", "Vulkan1"
}

// onChosenEGPU: the user put the model on the external GPU (GPU in BENCH).
func onChosenEGPU(e *env.Env, r config.Model) bool {
	_, eg := gpuDevices(e)
	return e.HW.HaveDGPU && r.Options.Device != "" && !strings.Contains(r.Options.Device, ",") &&
		strings.TrimLeft(r.Options.Device, "ROCmVulkan") == strings.TrimLeft(eg, "Vulkan")
}

// engineActs are the engines that can also run a model's files, each an engine row <engine>@<id> under it: the
// installed ones that can run it while it fits the iGPU, and the ones it has a row for (so they can be unticked).
// Ticking one adds its row (set to install), unticking removes it (deleted from Lemonade on apply).
func (m *menu) engineActs(r *config.Model) []act {
	var l []act
	base := r.ID
	for _, x := range config.EngineList {
		x := x
		if x.Image || r.Media() { // image engines run Lemonade's image models, not a chat model's files
			continue
		}
		id := config.RowID(x.Name, base)
		row, has := findRow(m.rows, id)
		on := has && row.Install
		why := engineOffer(m.e, *r, x.Name, m.engines)
		if why != "" && !on {
			continue
		}
		note := "as user." + id
		if why != "" {
			note = why + "; untick it"
		}
		l = append(l, act{label: "Engine: " + x.Label, on: on, check: true, note: note, do: func() { m.toggleRow(base, x.Name) }})
	}
	if len(l) == 0 {
		why := "no installed engine runs this model on the iGPU (setup, Optional: engines)"
		if fit := fitsIGPU(m.e, *r); fit != "" {
			why = "no engine: the model " + fit
		}
		l = append(l, act{label: stDim.Render(why)})
	}
	return l
}

// toggleRow ticks or unticks the engine row of a base model: ticking adds it (set to install) or sets it to
// install again; unticking sets an installed row to install: false (deleted from Lemonade on apply, after the
// confirmation) and drops one that was never applied.
func (m *menu) toggleRow(base, engine string) {
	id := config.RowID(engine, base)
	i := m.rowIndex(id)
	switch {
	case i >= 0 && m.rows[i].Install:
		m.untickRow(i)
		m.msg = id + ": removed on apply"
	default:
		b := m.rowIndex(base)
		if b < 0 || !m.rows[b].Install {
			m.msg = base + " is not ticked: tick it first (" + id + " runs its files)"
			return
		}
		if i >= 0 {
			m.rows[i].Install = true
		} else {
			m.rows = append(m.rows, config.NewRow(m.rows[b], engine))
		}
		m.msg = id + ": registered as user." + id + " on apply (no download)"
	}
	m.rebuild()
}

// untickRow sets an engine row to install: false; a row that was never applied leaves the list (nothing to delete).
func (m *menu) untickRow(i int) {
	m.rows[i].Install, m.rows[i].Default = false, false
	if recordedDisk(m.rows[i].ID) == "" {
		m.rows = append(m.rows[:i], m.rows[i+1:]...)
	}
}

// rowIndex is the position of a model in the menu's rows (-1 = none).
func (m *menu) rowIndex(id string) int {
	for i, r := range m.rows {
		if r.ID == id {
			return i
		}
	}
	return -1
}

// rowsOf are the ids of a base model's engine rows in the menu.
func (m *menu) rowsOf(base string) []string {
	var l []string
	for _, r := range m.rows {
		if r.IsRow() && r.Base == base {
			l = append(l, r.ID)
		}
	}
	return l
}

// rowsChanged: the engine rows of a base differ from the config file (added, ticked or unticked).
func (m *menu) rowsChanged(base string) bool {
	for _, id := range m.rowsOf(base) {
		if o, ok := m.orig[id]; !ok || o.Install != m.rows[m.rowIndex(id)].Install {
			return true
		}
	}
	for id, o := range m.orig {
		if o.IsRow() && o.Base == base && m.rowIndex(id) < 0 {
			return true
		}
	}
	return false
}

func (m *menu) helpBench(r config.Model) string {
	var b strings.Builder
	b.WriteString(hdr(r.ID) + "\n\n")
	fmt.Fprintf(&b, "BENCH: how fast the model writes (tokens/s; a token is about 3/4 of a word) on the backend it uses: R = ROCm, V = Vulkan, E = the Lemonade engine of a model Lemonade downloads. "+
		"llm-provision bench loads the model through Lemonade on ROCm and on Vulkan (an engine row or a model Lemonade downloads: on its engine), and measures over the API: a %d-token prompt with 128 tokens written (prompt and writing speed), "+
		"the same prompt again (time to the first token when the prompt is cached) and a %d-token prompt (prompt speed at long context). "+
		"The faster of ROCm and Vulkan (less time for %d prompt + %d written tokens, a typical agent turn) becomes the backend unless you choose one. "+
		"Ticking an engine here adds the engine row <engine>@<id> under the model: the same files run by that engine (user.<engine>@<id> in Lemonade), a model of its own with its own context, slots, helpers and results, which can be the default.\n\n", config.BenchPrompt, config.BenchLong, config.BenchPrompt, config.BenchAnswer)
	if x := r.Bench; x != nil {
		num := func(v float64, f string) string {
			if v <= 0 {
				return "-"
			}
			return fmt.Sprintf(f, v)
		}
		row := func(name, key string, pp, tg, cached, long float64) {
			if pp <= 0 && tg <= 0 {
				fmt.Fprintf(&b, "  %-9s %s\n", name, stDim.Render("no result"))
				return
			}
			st := stText
			if key != "" && x.Fastest == key {
				st = stOK
			}
			turn := ""
			if key != "" {
				turn = num(x.Seconds(key), "%.1f s")
			}
			b.WriteString(st.Render(fmt.Sprintf("  %-9s %7s %7s %7s %7s %7s", name, num(pp, "%.0f"), num(tg, "%.1f"), num(cached, "%.2f s"), num(long, "%.0f"), turn)) + "\n")
		}
		fmt.Fprintf(&b, "%s (%s, %d min)\n", hdr("Measured"), x.Date, x.Minutes)
		b.WriteString(stDim.Render(fmt.Sprintf("  %-9s %7s %7s %7s %7s %7s", "", "prompt", "writing", "cached", "32k", "turn")) + "\n")
		if !pulled(r) && !r.IsRow() {
			row("ROCm", "rocm", x.ROCmPP, x.ROCmTG, x.ROCmCached, x.ROCmPP32k)
			row("Vulkan", "vulkan", x.VulkanPP, x.VulkanTG, x.VulkanCached, x.VulkanPP32k)
		}
		for _, g := range x.Engines {
			row(g.Engine, "", g.PP, g.TG, g.Cached, g.PP32k)
			if g.Notes != "" {
				b.WriteString("            " + stDim.Render(g.Notes) + "\n")
			}
		}
		b.WriteString(stDim.Render("  prompt, writing, 32k: tokens/s; cached: seconds to the first token; turn: seconds for the agent turn") + "\n")
		if x.Fastest != "" {
			fmt.Fprintf(&b, "Fastest: %s\n", stOK.Render(x.Fastest))
		}
		if x.Method == "" {
			b.WriteString(stDim.Render("Measured with llama-bench (an older version of the bench): no cached or 32k figures, no engines.") + "\n")
		}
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
	switch {
	case r.IsRow():
		fmt.Fprintf(&b, "\nRuns the files of %s on %s, the iGPU only, as %s (context %s per slot).\n", stVal.Render(r.Base), stVal.Render(r.Engine), stVal.Render(lemonadeID(r)), short(modelOpts(m.e, r).Ctx))
	case !pulled(r):
		be, why := m.backendInUse(r)
		fmt.Fprintf(&b, "\nBackend in use: %s (%s).\n", stVal.Render(be), why)
		if l := m.rowsOf(r.ID); len(l) > 0 {
			fmt.Fprintf(&b, "Engine rows: %s (listed under it).\n", stVal.Render(strings.Join(l, ", ")))
		}
	}
	if r.Backend != m.orig[r.ID].Backend || m.rowsChanged(r.ID) {
		b.WriteString(stWarn.Render("Changed: applies when you apply.") + "\n")
	}
	b.WriteString("\n" + stKey.Render("Enter") + ": run the benchmark, choose the backend or tick engines. " + stKey.Render("b") + " opens the benchmark screen for several models.")
	return b.String()
}

// ---- BACKEND ------------------------------------------------------------------------------------------------------

// backendText is the BACKEND cell: what runs the model: ROCm or Vulkan (llama.cpp), the engine of an engine row, or
// the Lemonade backend of a model Lemonade downloads.
func (m *menu) backendText(r config.Model) string {
	switch {
	case r.IsRow():
		return r.Engine
	case r.Media() && mediaGPU(r) != "":
		return map[string]string{"comfyui": "Comfy", "thenoise": "Noise", "sd-cpp": "sd.cpp"}[r.Recipe] + map[string]string{"igpu": "·iGPU", "egpu": "·eGPU"}[mediaGPU(r)]
	case r.Comfy():
		return "ComfyUI"
	case pulled(r) && r.Recipe != "":
		return r.Recipe
	case pulled(r):
		return "lemonade"
	case modelOpts(m.e, r).Backend == "rocm" && onChosenEGPU(m.e, r):
		return "ROCm·eGPU"
	case onChosenEGPU(m.e, r):
		return "Vulkan·eGPU"
	case modelOpts(m.e, r).Backend == "rocm":
		return "ROCm"
	}
	return "Vulkan"
}

func (m *menu) helpBackend(r config.Model) string {
	var b strings.Builder
	b.WriteString(hdr(r.ID) + "\n\n")
	b.WriteString("BACKEND: what runs the model. ROCm or Vulkan: llama.cpp on the GPU (the default is the faster one llm-provision bench measured). " +
		"An engine name (gufo, nathanw, ...): an engine row, the same files as the model above it run by one of Lemonade's container engines on the iGPU. " +
		"A Lemonade backend (vllm, flm, kokoro, ...): a model Lemonade downloads and runs itself.\n\n")
	switch {
	case r.IsRow():
		fmt.Fprintf(&b, "In use: %s with the files of %s, as %s.\n", stVal.Render(r.Engine), stVal.Render(r.Base), stVal.Render(lemonadeID(r)))
		b.WriteString("To switch engines, make this row or another one the default (INST: [D]); to remove it, untick it (INST or BENCH of " + r.Base + ").\n")
	case pulled(r):
		fmt.Fprintf(&b, "In use: %s (Lemonade's).\n", stVal.Render(m.backendText(r)))
	default:
		be, why := m.backendInUse(r)
		fmt.Fprintf(&b, "In use: %s (%s).\n", stVal.Render(be), why)
		b.WriteString("Enter (here or on BENCH): choose ROCm, Vulkan or the fastest measured; the GPU")
		if m.e.HW.HaveDGPU {
			b.WriteString(" (automatic, the iGPU or the external GPU; ·eGPU = the external GPU)")
		}
		b.WriteString("; and tick another engine for the same files: it becomes a row of its own under this model. To run the model on that engine, make the row the default (INST: [D]).\n")
	}
	return b.String()
}

// ---- SLOTS --------------------------------------------------------------------------------------------------------

// slotActs are the choices of SLOTS: 1 to config.MaxSlots requests at once.
func (m *menu) slotActs(r *config.Model) []act {
	var l []act
	for n := 1; n <= config.MaxSlots; n++ {
		n := n
		note := ""
		if kvKnown(*r) {
			rr := *r
			rr.Options.Slots = n
			note = fmt.Sprintf("%s at %s tokens each", gib(memAt(rr, memCtxOf(rr))), ctxStr(ctxOf(rr)))
			if m.fit(rr) == setNever {
				note += ", " + stBad.Render("too big")
			}
		}
		l = append(l, act{label: fmt.Sprintf("%d slot%s", n, map[bool]string{true: "", false: "s"}[n == 1]), on: r.Options.SlotCount() == n, note: note, do: func() {
			r.Options.Slots = n
			if n == 1 {
				r.Options.Slots = 0
			}
			m.md = mdNone
			m.msg = fmt.Sprintf("%s: %d slot(s) on apply", r.ID, n)
		}})
	}
	return l
}

func (m *menu) helpSlots(r config.Model) string {
	var b strings.Builder
	b.WriteString(hdr(r.ID) + "\n\n")
	b.WriteString("SLOTS: how many requests the model answers at the same time, for example an agent and its subagents, or several clients. " +
		"With 1 slot further requests wait. Each slot gets the full context (CONTEXT) and its own KV cache, so the context's memory is paid once per slot: 4 slots of 128k tokens need the KV cache of 512k tokens. " +
		"Lemonade's per-model setting parallel_requests (llama.cpp and Gufo); it takes effect when the model loads next.\n\n")
	if !hasSlots(r) {
		b.WriteString(stDim.Render("This model has no slots setting (only llama.cpp chat models and engine rows on Gufo or the llama.cpp forks).") + "\n")
		return b.String()
	}
	n := r.Options.SlotCount()
	fmt.Fprintf(&b, "Chosen: %s, %s tokens each", stVal.Render(strconv.Itoa(n)), ctxStr(ctxOf(r)))
	if kvKnown(r) {
		fmt.Fprintf(&b, ", %s in all (%.1f GiB of KV cache per 100k tokens per slot)", gib(memAt(r, memCtxOf(r))), r.KVGiBPer100k)
	}
	set := m.fit(r)
	b.WriteString(" → " + m.setStyle(set).Render(m.setName(set)) + "\n")
	if r.Options.Slots != m.orig[r.ID].Options.Slots {
		b.WriteString(stWarn.Render("Changed: applies when you apply.") + "\n")
	}
	b.WriteString("\n" + stKey.Render("Enter") + ": choose 1 to " + strconv.Itoa(config.MaxSlots) + ".")
	return b.String()
}

// ---- EVAL and PPL ---------------------------------------------------------------------------------------------

func (m *menu) evalActs(r *config.Model) []act {
	id := r.ID
	full, _ := evalMinutes(m.rows, *r)
	quick, _ := quickMinutes(m.rows, *r)
	return []act{
		{label: "Run the full eval", note: "ledger, plan, 10 Go tasks; about " + hm(full), do: func() { m.quick, m.helperRun = false, false; m.runOne(jobEval, id) }},
		{label: "Run the quick eval", note: "ledger, 3 Go tasks, 16k thinking; about " + hm(quick), do: func() { m.quick, m.helperRun = true, false; m.runOne(jobEval, id) }},
		{label: "Run the helper bench", note: "the helper jobs, on the GPU it uses as a helper; about " + hm(helperMinutes), do: func() { m.quick, m.helperRun = false, true; m.runOne(jobEval, id) }},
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
	case colSpeed, colBackend: // BACKEND opens the same choices: backend, GPU, engines, the benchmark
		if !servedChat(*r) && !r.Media() {
			m.msg = r.ID + " is not a chat, image or video model: the benchmark measures those"
			return
		}
		m.acts = m.benchActs(r)
	case colSlots:
		if !hasSlots(*r) {
			m.msg = r.ID + ": only llama.cpp chat models and engine rows on Gufo or the llama.cpp forks have slots"
			return
		}
		m.acts = m.slotActs(r)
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
	return id + map[colID]string{colHelper: "helpers", colSpeed: "benchmark and backend", colSlots: "slots", colSamp: "sampling", colRank: "eval", colPPL: "perplexity"}[m.col]
}

func (m *menu) actLines() []string {
	l := []string{""}
	for i, a := range m.acts {
		mark := "   "
		switch {
		case a.check:
			mark = map[bool]string{true: stOK.Render("[x]"), false: "[ ]"}[a.on]
		case a.do == nil:
		case (m.col == colSpeed && i > 0) || m.col == colSlots || (m.col == colHelper && m.helperRole != ""):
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
		hint = append(hint, "  A backend change applies on Apply; the benchmark starts at once.", "  [x] engine: adds the engine row <engine>@<id> under the model (the same files, the iGPU only).")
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
