package status

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// ---- Lemonade state -------------------------------------------------------------------------------------------

// How Lemonade answers.
const (
	lsOK         = iota
	lsRestarting // lemond is starting or stopping, or started less than restartWindow ago: models unload and reload
	lsDown       // lemond is not running (inactive, failed)
	lsError      // lemond runs but its API does not answer
)

func unitState(s *snapshot, unit string) string {
	for _, u := range s.Units {
		if u[0] == unit {
			return u[1]
		}
	}
	return "unknown"
}

// lemonadeState tells why the API did not answer. A refused connection during a restart is expected (an apply
// restarts lemond), so it is only an error when lemond has been active for a while and still refuses.
func lemonadeState(s *snapshot) int {
	if s.LemonadeErr == "" {
		return lsOK
	}
	switch st := unitState(s, "lemond"); st {
	case "activating", "deactivating", "reloading", "refreshing":
		return lsRestarting
	case "inactive", "failed":
		return lsDown
	case "active":
		if s.LemondAge.ok && s.LemondAge.v < restartWindow {
			return lsRestarting
		}
	}
	return lsError
}

func lemonadeStateLine(s *snapshot) string {
	st := unitState(s, "lemond")
	switch lemonadeState(s) {
	case lsRestarting:
		t := "lemond " + st
		if st == "active" && s.LemondAge.ok {
			t += fmt.Sprintf(", up %s, API not answering yet", durStr(s.LemondAge.v))
		}
		return stWarn.Render("Lemonade restarting (models unload and reload)") + stDim.Render(" · "+t)
	case lsDown:
		return stBad.Render("Lemonade is not running: lemond is "+st) + stDim.Render(" (systemctl status lemond)")
	}
	return stBad.Render("Lemonade API not reachable: " + s.LemonadeErr)
}

// ---- Models ---------------------------------------------------------------------------------------------------

func modelsTitle(s *snapshot, focus string) string {
	t := fmt.Sprintf("Models (%d loaded", len(s.Models))
	if s.LemonadeErr != "" && len(s.Models) == 0 {
		t = "Models (Lemonade not answering"
	}
	if focus != "" {
		t += " · focus " + focus
	}
	return t + ")"
}

// modelNameW is the width of the name column: the longest name, at least 16, at most what leaves the rest room.
func modelNameW(ms []modelView, cw int) int {
	n := 16
	for _, m := range ms {
		n = max(n, lipgloss.Width(m.Name))
	}
	return max(min(n, cw-66), 12)
}

func modelLines(s *snapshot, hs *history, cw int) []string {
	var out []string
	if s.LemonadeErr != "" {
		out = append(out, lemonadeStateLine(s))
	}
	ms, stale := s.Models, false
	if len(ms) == 0 && len(s.Stale) > 0 {
		ms, stale = s.Stale, true
		out = append(out, stDim.Render(fmt.Sprintf("last answer %s ago (%s); these may have been unloaded since:",
			durStr(s.At.Sub(s.StaleAt).Seconds()), s.StaleAt.Format("15:04:05"))))
	}
	if len(ms) == 0 && s.LemonadeErr == "" {
		out = append(out, stDim.Render("no model loaded"))
	}
	nameW := modelNameW(ms, cw)
	for _, m := range ms {
		l1, l2 := modelLine(m, hs, nameW), "   "+modelDetail(m, s)
		if stale {
			l1, l2 = stDim.Render(ansi.Strip(l1)), stDim.Render(ansi.Strip(l2))
		}
		out = append(out, l1, l2)
	}
	if un := unloadedChat(s.Catalog, ms); len(un) > 0 {
		out = append(out, stDim.Render(ansi.Truncate("○ unloaded: "+strings.Join(un, ", "), cw, " …")))
	}
	switch {
	case s.RoutesErr != "":
		out = append(out, stDim.Render(defaultRouter+" / "+helperRouter+": not readable ("+s.RoutesErr+")"))
	default:
		out = append(out, routeStr(defaultRouter, s.Routes.Default, ms)+"    "+routeStr(helperRouter, s.Routes.Helper, ms))
	}
	return out
}

// modelLine is "● name  ctx 1 x 1.0M  1/1 busy  92.5 t/s  spec mtp 49%  VISION".
func modelLine(m modelView, hs *history, nameW int) string {
	dot := stOK.Render("●")
	if !m.Alive {
		dot = stBad.Render("●")
	}
	name := stHead.Render(cell(m.Name, nameW))
	if !m.Llama {
		kind := m.Type
		if kind == "" {
			kind = m.Recipe
		}
		return dot + " " + name + "  " + cell(kind, 14) + " " + lemonadeBusy(m)
	}
	ctx := "ctx n/a"
	if n, c := len(m.Slots), m.ctx(); n > 0 && m.Slots[0].NCtx > 0 {
		ctx = fmt.Sprintf("ctx %d x %s", n, kTok(m.Slots[0].NCtx))
	} else if c > 0 {
		ctx = "ctx " + kTok(c)
	}
	busy := stDim.Render(cell("–", 9))
	if m.Slots != nil {
		n := 0
		for _, sl := range m.Slots {
			if sl.Processing {
				n++
			}
		}
		st := stDim
		if n > 0 {
			st = stBusy
		}
		busy = st.Render(cell(fmt.Sprintf("%d/%d busy", n, len(m.Slots)), 9))
	}
	tps := stDim.Render(cellR("– t/s", 10))
	if hs != nil {
		if r := hs.rates[m.Name]; r.gen.ok && r.gen.v > 0 {
			tps = stOK.Render(cellR(fmt.Sprintf("%.1f t/s", r.gen.v), 10))
		}
	}
	sp := m.spec()
	spec := stDim.Render(cell("spec none", 14))
	if sp != "none" {
		t := "spec " + strings.TrimPrefix(sp, "draft-")
		if a, ok := acceptance(hs.totals(m)); ok {
			t += fmt.Sprintf(" %.0f%%", a)
		}
		spec = stVal.Render(cell(t, 14))
	}
	l := dot + " " + name + "  " + cell(ctx, 13) + " " + busy + " " + tps + "  " + spec
	if m.vision() {
		l += " " + stAbl.Render("VISION")
	}
	return l
}

// modelDetail is the second, dim line of a model: engine, device and GPU, memory, routers, pinned.
func modelDetail(m modelView, s *snapshot) string {
	p := []string{m.engine(), deviceLabel(m, s.GPUs), memStr(m)}
	if !m.Llama && m.Recipe != "" {
		p = append(p, m.Recipe+" gives no token data")
	} else if m.Llama && m.SlotsErr != "" {
		p = append(p, "/slots not reachable ("+m.SlotsErr+")")
	}
	out := stDim.Render(strings.Join(p, " · "))
	var marks []string
	if sameID(m.Name, s.Routes.Default) {
		marks = append(marks, stOK.Render("◀ "+defaultRouter))
	}
	if sameID(m.Name, s.Routes.Helper) {
		marks = append(marks, stAbl.Render("◀ "+helperRouter))
	}
	if m.Pinned {
		marks = append(marks, stVal.Render("pinned"))
	}
	if !m.Alive {
		marks = append(marks, stBad.Render("backend down"))
	}
	if len(marks) > 0 {
		out += "  " + strings.Join(marks, " ")
	}
	return out
}

func lemonadeBusy(m modelView) string {
	switch {
	case m.Streaming:
		return stBusy.Render("streaming")
	case m.Busy:
		return stBusy.Render("busy")
	}
	return stDim.Render("idle")
}

func routeStr(router, target string, ms []modelView) string {
	if target == "" {
		return stDim.Render(router + ": not registered")
	}
	for _, m := range ms {
		if sameID(m.Name, target) {
			return stDim.Render(router+" → ") + stText.Render(strings.TrimPrefix(target, "user."))
		}
	}
	return stDim.Render(router+" → ") + stText.Render(strings.TrimPrefix(target, "user.")) + stDim.Render(" (not loaded)")
}

// deviceLabel is "ROCm0 · Radeon 8060S": the device it was started on and the GPU its memory is on (fdinfo; else
// the GPU that device maps to).
func deviceLabel(m modelView, gpus []GPU) string {
	switch m.Device {
	case "cpu":
		return "CPU"
	case "npu":
		return "NPU"
	}
	g := m.GPU
	if g == "" {
		g = m.WantGPU
	}
	name := gpuNameOf(g, gpus)
	d := m.gpuDevice()
	switch {
	case d != "" && name != "":
		return d + " · " + name
	case d != "":
		return d
	case name != "":
		return name
	}
	return "GPU"
}

func gpuNameOf(pci string, gpus []GPU) string {
	for _, g := range gpus {
		if g.PCI == pci && pci != "" {
			return g.Name
		}
	}
	return ""
}

// memStr is the model's GPU memory (fdinfo), or its RAM when it holds none on a GPU.
func memStr(m modelView) string {
	if m.MemOK && m.GPUMem >= 256<<20 {
		return fmt.Sprintf("%.1f GiB", gib(m.GPUMem))
	}
	if m.RSS.ok {
		return fmt.Sprintf("%.1f G RAM", gib(m.RSS.v))
	}
	return "memory n/a"
}

// ---- Slots ----------------------------------------------------------------------------------------------------

func slotLines(m modelView, cw int) []string {
	if m.Slots == nil {
		why := m.SlotsErr
		if why == "" {
			why = "no answer"
		}
		return []string{stDim.Render("llama.cpp /slots not reachable (" + why + "): no slot data")}
	}
	barW := 14
	if cw >= 130 {
		barW = 24
	}
	var out []string
	running := 0
	var params *slotParams
	paramsSlot, spec := -1, false
	for _, sl := range m.Slots {
		out = append(out, slotLine(sl, barW))
		if sl.Processing {
			running++
			if params == nil && sl.Params != nil {
				params, paramsSlot, spec = sl.Params, sl.ID, sl.Speculative
			}
		}
	}
	switch {
	case params != nil:
		out = append(out, stDim.Render(fmt.Sprintf("slot %d sampling: %s  spec %s", paramsSlot, samplingStr(params), onOff(spec))))
	case m.Props != nil && m.Props.Defaults.Params != nil:
		out = append(out, stDim.Render("defaults: "+samplingStr(m.Props.Defaults.Params)+"  spec "+m.spec()))
	}
	q := 0.0
	if m.Metrics != nil {
		running = int(m.Metrics["requests_processing"])
		q = m.Metrics["requests_deferred"]
	}
	rs, qs := stDim, stDim
	if running > 0 {
		rs = stOK
	}
	if q > 0 {
		qs = stBusy
	}
	out = append(out, rs.Render(fmt.Sprint(running))+" running, "+qs.Render(fmt.Sprintf("%.0f", q))+" queued")
	return out
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func samplingStr(p *slotParams) string {
	mx := "none"
	if p.MaxTokens > 0 {
		mx = fmt.Sprint(p.MaxTokens)
	} else if p.NPredict > 0 {
		mx = fmt.Sprint(p.NPredict)
	}
	return fmt.Sprintf("temp %.2f  top_p %.2f  top_k %d  min_p %.2f  repeat %.2f  max %s", p.Temp, p.TopP, p.TopK, p.MinP, p.Repeat, mx)
}

// slotLine is "slot 0  BUSY gen     ███░░░░  388,206 / 1,048,576  37%   cache 99% of this prompt".
func slotLine(sl slot, barW int) string {
	state, phase := stDim.Render("idle"), ""
	if sl.Processing {
		state = stBusy.Render("BUSY")
		switch sl.phase() {
		case "prompt":
			t := "prompt"
			if sl.NPrompt > 0 {
				t = fmt.Sprintf("prompt %.0f%%", pct(float64(sl.promptLen()), float64(sl.NPrompt)))
			}
			phase = fg(cBlue).Render(cell(t, 11))
		default:
			phase = stOK.Render(cell("gen", 11))
		}
	} else {
		phase = cell("", 11)
	}
	out := fmt.Sprintf("slot %-2d %s %s ", sl.ID, state, phase)
	if sl.NCtx <= 0 {
		return out + stDim.Render("ctx n/a")
	}
	used := sl.used()
	f := float64(used) / float64(sl.NCtx)
	switch {
	case !sl.Processing && used == 0: // an idle slot that has not served a request reports no token counts
		out += bar(0, barW, stOK) + " " + stDim.Render("– / "+human(float64(sl.NCtx)))
	case !sl.Processing: // an idle slot keeps the size of its last request
		out += bar(f, barW, stDim) + " " + stDim.Render(fmt.Sprintf("%s / %s  last request", human(float64(used)), human(float64(sl.NCtx))))
	default:
		cst := fillStyle(f)
		out += bar(f, barW, cst) + " " + stVal.Render(fmt.Sprintf("%s / %s", human(float64(used)), human(float64(sl.NCtx)))) +
			cst.Render(fmt.Sprintf(" %3.0f%%", f*100))
		if sl.promptLen() > 0 { // the share of this request's prompt that came from the cache
			out += stDim.Render(fmt.Sprintf("   cache %.0f%% of this prompt", pct(float64(sl.NCache), float64(sl.promptLen()))))
		}
	}
	return out
}

// ---- Throughput -----------------------------------------------------------------------------------------------

// avgs are the averages since the model was loaded, from the added-up counters.
type avgs struct {
	prompt, cached, gen float64 // tokens
	promptTPS, genTPS   num
	cacheShare          num // % of the prompt tokens that came from the cache
}

func throughput(t map[string]float64) avgs {
	a := avgs{prompt: t["prompt_tokens_total"], cached: t["prompt_tokens_cached_total"], gen: t["tokens_predicted_total"]}
	if sec := t["prompt_seconds_total"]; sec > 0 {
		a.promptTPS = some(a.prompt / sec)
	}
	if sec := t["tokens_predicted_seconds_total"]; sec > 0 {
		a.genTPS = some(a.gen / sec)
	}
	if n := a.prompt + a.cached; n > 0 { // prompt_tokens_total excludes the cached tokens
		a.cacheShare = some(a.cached / n * 100)
	}
	return a
}

func throughputLines(m modelView, hs *history, cw int) []string {
	var out []string
	if m.Metrics == nil {
		out = append(out, stDim.Render("/metrics not reachable (llama-server without --metrics?): no totals"))
	} else {
		a := throughput(hs.totals(m))
		tps := func(v num, f string) string {
			if !v.ok {
				return stDim.Render(cellR("–", 9)) + " tok/s avg"
			}
			return stVal.Render(cellR(fmt.Sprintf(f, v.v), 9)) + " tok/s avg"
		}
		out = append(out,
			"prompt    "+stVal.Render(cellR(human(a.prompt), 13))+" tok  @ "+tps(a.promptTPS, "%.0f"),
			"cache     "+stVal.Render(cellR(human(a.cached), 13))+" tok    "+optStr(a.cacheShare, "%.1f%%")+" of prompt tokens served from cache",
			"generated "+stVal.Render(cellR(human(a.gen), 13))+" tok  @ "+tps(a.genTPS, "%.1f"),
			"longest   "+stVal.Render(cellR(human(m.Metrics["n_tokens_max"]), 13))+" tok"+stDim.Render("    since the model was loaded"))
	}
	var r rate
	var hist []float64
	if hs != nil {
		r, hist = hs.rates[m.Name], hs.gen[m.Name]
	}
	busy := false
	for _, sl := range m.Slots {
		busy = busy || sl.Processing
	}
	val, note := stDim.Render("idle"), ""
	switch {
	case busy && r.gen.ok:
		t := fmt.Sprintf("%.1f tok/s", r.gen.v)
		if r.prompt.ok && r.prompt.v > 0 {
			t += fmt.Sprintf(" (prompt %.0f tok/s)", r.prompt.v)
		}
		val, note = stOK.Render(t), " live, from slot decode counters"
	case busy:
		val, note = stBusy.Render("working"), " the rate shows after the next refresh"
	}
	sw := min(40, max(cw-lipgloss.Width(val)-lipgloss.Width(note)-14, 10))
	out = append(out, "right now "+val+"  "+stVal.Render(spark(hist, sw, 0))+stDim.Render(note))
	return out
}

// ---- Speculative decoding -------------------------------------------------------------------------------------

// specStats is the draft acceptance of one model.
type specStats struct {
	draft, accepted, steps float64
	perPos                 []posPct // % of the draft rounds whose token at this position was accepted
}

type posPct struct {
	pos int
	pct float64
}

func specBreakdown(t map[string]float64) specStats {
	s := specStats{draft: t["spec_decode_num_draft_tokens_total"], accepted: t["spec_decode_num_accepted_tokens_total"],
		steps: t["spec_decode_num_drafts_total"]}
	for k, v := range t {
		var p int
		if _, err := fmt.Sscanf(k, "pos/%d", &p); err == nil && s.steps > 0 {
			s.perPos = append(s.perPos, posPct{p, v / s.steps * 100})
		}
	}
	sort.Slice(s.perPos, func(i, j int) bool { return s.perPos[i].pos < s.perPos[j].pos })
	return s
}

// acceptance is the % of draft tokens accepted; ok = false before the first draft.
func acceptance(t map[string]float64) (float64, bool) {
	d := t["spec_decode_num_draft_tokens_total"]
	if d <= 0 {
		return 0, false
	}
	return t["spec_decode_num_accepted_tokens_total"] / d * 100, true
}

// llamaDefaultDraft is --spec-draft-n-max when the command does not set it (llama-server --help, b1-a48159c).
const llamaDefaultDraft = 3

func specLines(m modelView, cat []catModel, hs *history) []string {
	sp := m.spec()
	k, v, set := m.cacheTypes()
	kv := fmt.Sprintf("KV cache  K %s / V %s", k, v)
	switch {
	case strings.Contains(k+v, "q"):
		kv += "   (quantised: smaller, slightly lower quality)"
	default:
		kv += "   (full precision)"
	}
	if !set {
		kv += "  llama-server default"
	}
	if sp == "none" {
		out := []string{stDim.Render("no speculation active on this model (spec-type = none)")}
		if hasLabel(cat, m.Name, "mtp") {
			out = append(out, stText.Render("its GGUF has MTP heads (Lemonade label mtp): --spec-type draft-mtp makes drafting near-free"))
		} else {
			out = append(out, stDim.Render("for a model whose GGUF has MTP heads, --spec-type draft-mtp makes drafting near-free"))
		}
		return append(out, stDim.Render(kv))
	}
	st := specBreakdown(hs.totals(m))
	if st.draft <= 0 {
		return []string{"spec-type " + stVal.Render(sp) + stDim.Render(": no draft tokens counted yet"), stDim.Render(kv)}
	}
	a := st.accepted / st.draft * 100
	col := stBad
	switch {
	case a > 70:
		col = stOK
	case a > 55:
		col = stWarn
	}
	out := []string{"accepted  " + col.Render(fmt.Sprintf("%5.1f%%", a)) + "  " + stVal.Render(human(st.accepted)+"/"+human(st.draft)) +
		" draft tokens  " + stDim.Render("("+human(st.steps)+" steps)") + stDim.Render("   spec-type "+sp)}
	if st.steps > 0 {
		n, ok := m.draftMax()
		note := fmt.Sprintf("(a draft of %d can yield at most %d)", n, n+1)
		if !ok {
			n = llamaDefaultDraft
			note = fmt.Sprintf("(--spec-draft-n-max not set: llama-server's default %d, at most %d)", n, n+1)
		}
		out = append(out, "rate      "+stVal.Render(fmt.Sprintf("%.2f", st.accepted/st.steps))+" accepted tokens per draft round  "+stDim.Render(note))
	}
	out = append(out, stDim.Render(kv))
	if len(st.perPos) > 0 {
		var p []string
		for _, x := range st.perPos {
			p = append(p, fmt.Sprintf("pos%d %s", x.pos, stVal.Render(fmt.Sprintf("%5.1f%%", x.pct))))
		}
		out = append(out, "by draft position: "+strings.Join(p, "   "))
		if len(st.perPos) > 1 {
			gap := st.perPos[0].pct - st.perPos[len(st.perPos)-1].pct
			out = append(out, stDim.Render(fmt.Sprintf("the last position is %.0f points below the first: that gap is what a deeper draft has to earn back", gap)))
		}
	}
	return out
}

// ---- Hardware -------------------------------------------------------------------------------------------------

func hardwareLines(s *snapshot, hs *history, cw int) []string {
	var out []string
	if len(s.GPUs) == 0 {
		out = append(out, stDim.Render("no AMD GPU found in /sys/class/drm"))
	}
	sw := 10
	if cw >= 130 {
		sw = 20
	}
	for _, g := range s.GPUs {
		kind := "eGPU"
		if g.Integrated {
			kind = "iGPU"
		}
		load := stDim.Render(strings.Repeat("░", 10)) + "  n/a"
		if g.Busy.ok {
			st := stOK
			switch {
			case g.Busy.v > 85:
				st = stBad
			case g.Busy.v > 40:
				st = stWarn
			}
			load = bar(g.Busy.v/100, 10, st) + stVal.Render(fmt.Sprintf(" %3.0f%%", g.Busy.v))
		}
		var busyH, memH []float64
		if hs != nil {
			busyH, memH = hs.busy[g.PCI], hs.mem[g.PCI]
		}
		temp := stDim.Render("n/a")
		if g.TempC.ok {
			temp = stOK.Render(fmt.Sprintf("%.0f °C", g.TempC.v))
			if g.TempC.v > 85 {
				temp = stBad.Render(fmt.Sprintf("%.0f °C", g.TempC.v))
			}
		}
		pw := stDim.Render("n/a")
		if g.PowerW.ok {
			pw = stWarn.Render(fmt.Sprintf("%.0f W", g.PowerW.v))
		}
		out = append(out, fmt.Sprintf("%s %s %s  load %s %s  %s  mem %s  %s  %s", stHead.Render(cell(g.Name, 13)), stDim.Render(kind),
			stDim.Render(cell(strings.TrimPrefix(g.PCI, "0000:"), 7)), load, stVal.Render(spark(busyH, sw, 100)),
			optStr(g.SclkMHz, "%.0f MHz"), optStr(g.MclkMHz, "%.0f MHz"), pw, temp))
		vram := memPart("VRAM", g.VRAMUsed, g.VRAMTotal, !g.Integrated)
		gtt := memPart("GTT ", g.GTTUsed, g.GTTTotal, g.Integrated)
		l2 := "  " + vram + "    " + gtt // the limit that matters first: VRAM on a card, GTT on the iGPU
		if g.Integrated {
			l2 = "  " + gtt + "    " + vram
		}
		out = append(out, l2)
		if sp := memSplit(g, s.Models); sp != "" {
			out = append(out, "  "+stDim.Render(sp))
		}
		if _, total, label := g.memUsed(); total.ok && len(memH) > 1 {
			out = append(out, "  trend "+stVal.Render(spark(memH, sw, total.v))+stDim.Render(" "+label+" used, last "+histSpan()+" (full block = "+gibStr(total.v)+")"))
		}
	}
	out = append(out, cpuLine(s.Machine))
	return out
}

func histSpan() string {
	return (time.Duration(histLen) * refresh).String()
}

// memSplit is "split 51.8 GiB weights · 19.2 GiB KV + buffers · 1.0 GiB other · 48.0 GiB free" of the GPU's
// limiting pool: weights are the GGUF files of the models whose memory is on this GPU, KV + buffers the rest of
// their memory (fdinfo), other what other processes hold, free what is left. "" = no model there.
func memSplit(g GPU, ms []modelView) string {
	used, total, _ := g.memUsed()
	if !used.ok || !total.ok {
		return ""
	}
	var weights, held float64
	n, weightsOK, memOK := 0, true, true
	for _, m := range ms {
		if m.GPU != g.PCI || g.PCI == "" {
			continue
		}
		n++
		if m.Weights.ok {
			weights += m.Weights.v
		} else {
			weightsOK = false
		}
		if m.MemOK {
			held += m.GPUMemBy[g.PCI]
		} else {
			memOK = false
		}
	}
	if n == 0 || !weightsOK {
		return ""
	}
	free := max(total.v-used.v, 0)
	if !memOK { // no fdinfo (not root): everything but the weights counts as KV and buffers
		return fmt.Sprintf("split %s weights · %s KV + buffers + other · %s free", gibStr(weights), gibStr(max(used.v-weights, 0)), gibStr(free))
	}
	out := fmt.Sprintf("split %s weights · %s KV + buffers", gibStr(weights), gibStr(max(held-weights, 0)))
	if other := used.v - held; other >= 0.5*(1<<30) {
		out += " · " + gibStr(other) + " other"
	}
	return out + " · " + gibStr(free) + " free"
}

// memPart is "VRAM ████░░ 5.3 / 15.9 GiB 33%" (full, coloured by fill) or "VRAM 5.3 / 15.9 GiB" (secondary, plain).
func memPart(label string, used, total num, main bool) string {
	if !used.ok || !total.ok || total.v <= 0 {
		return label + " n/a"
	}
	f := used.v / total.v
	txt := fmt.Sprintf("%5.1f / %5.1f GiB", gib(used.v), gib(total.v))
	if !main {
		return stDim.Render(strings.TrimSpace(label) + " " + strings.TrimSpace(txt))
	}
	st := fillStyle(f)
	return label + " " + bar(f, 20, st) + " " + st.Render(txt+fmt.Sprintf(" %3.0f%%", f*100))
}

func cpuLine(h host) string {
	temp := stDim.Render("n/a")
	if h.CPUTempC.ok {
		temp = stOK.Render(fmt.Sprintf("%.0f °C", h.CPUTempC.v))
		if h.CPUTempC.v > 90 {
			temp = stBad.Render(fmt.Sprintf("%.0f °C", h.CPUTempC.v))
		}
	}
	load := stDim.Render("n/a")
	if h.Load[0].ok {
		load = stVal.Render(fmt.Sprintf("%.2f", h.Load[0].v)) + stDim.Render(fmt.Sprintf(" %.2f %.2f", h.Load[1].v, h.Load[2].v))
	}
	ram := stDim.Render("n/a")
	if h.RAMTotal.ok && h.RAMAvail.ok && h.RAMTotal.v > 0 {
		used := h.RAMTotal.v - h.RAMAvail.v
		f := used / h.RAMTotal.v
		ram = bar(f, 20, stVal) + " " + fillStyleRAM(f).Render(fmt.Sprintf("%5.1f / %5.1f GiB %3.0f%%", gib(used), gib(h.RAMTotal.v), f*100))
	}
	return stHead.Render(cell("CPU", 13)) + " " + temp + "   load " + load + "   RAM " + ram
}

func fillStyleRAM(f float64) lipgloss.Style {
	if f >= 0.9 {
		return fillStyle(f)
	}
	return stVal
}

// ---- Hints ----------------------------------------------------------------------------------------------------

type hint struct {
	level int
	text  string
}

// breakEven: below this draft acceptance, drafting deeper than one token costs about what it gains.
const breakEven = 55

// minDrafts: the acceptance hint waits for this many draft tokens, so the first requests do not trigger it.
const minDrafts = 200

// hints are short warnings about the current state.
func hints(s *snapshot, hs *history) []hint {
	var out []hint
	ls := lemonadeState(s)
	for _, u := range s.Units {
		if u[1] != "active" && !(u[0] == "lemond" && ls == lsRestarting) {
			lv := lvWarn
			if u[0] == "lemond" {
				lv = lvError
			}
			out = append(out, hint{lv, fmt.Sprintf("%s is %s (systemctl status %s)", u[0], u[1], u[0])})
		}
	}
	switch ls {
	case lsRestarting:
		out = append(out, hint{lvWarn, "Lemonade restarting (models unload and reload); the model data shown is the last good answer"})
	case lsError:
		out = append(out, hint{lvError, "Lemonade API not reachable: " + s.LemonadeErr})
	}
	for _, g := range s.GPUs {
		used, total, what := g.memUsed() // the iGPU's models live in GTT; its VRAM carve-out is always nearly full
		if used.ok && total.ok && total.v > 0 && used.v/total.v >= 0.9 {
			lv := lvWarn
			if used.v/total.v >= 0.97 {
				lv = lvError
			}
			out = append(out, hint{lv, fmt.Sprintf("%s %s nearly full: %.1f of %.1f GiB (%.0f%%); a bigger model or context will not fit",
				g.Name, what, gib(used.v), gib(total.v), used.v/total.v*100)})
		}
	}
	if h := s.Machine; h.RAMTotal.ok && h.RAMAvail.ok && h.RAMTotal.v > 0 && h.RAMAvail.v/h.RAMTotal.v < 0.08 {
		out = append(out, hint{lvWarn, fmt.Sprintf("RAM nearly full: %.1f GiB of %.1f GiB available; loading another model may swap or fail",
			gib(h.RAMAvail.v), gib(h.RAMTotal.v))})
	}
	for _, m := range s.Models {
		if !m.Alive {
			out = append(out, hint{lvError, m.Name + ": its backend process is not alive"})
		}
		for _, sl := range m.Slots {
			if sl.Processing && sl.NCtx > 0 && float64(sl.used())/float64(sl.NCtx) >= 0.85 {
				out = append(out, hint{lvWarn, fmt.Sprintf("%s slot %d is near its context limit: %s of %s tokens (%.0f%%)",
					m.Name, sl.ID, kTok(sl.used()), kTok(sl.NCtx), pct(float64(sl.used()), float64(sl.NCtx)))})
			}
		}
		if q := m.Metrics["requests_deferred"]; q > 0 {
			out = append(out, hint{lvWarn, fmt.Sprintf("%s: %.0f requests queued (all slots busy); raise its SLOTS in sudo llm-provision models (Lemonade's parallel_requests) for more agents",
				m.Name, q)})
		}
		if m.Metrics != nil && m.spec() != "none" {
			t := hs.totals(m)
			if a, ok := acceptance(t); ok && a < breakEven && t["spec_decode_num_draft_tokens_total"] >= minDrafts {
				out = append(out, hint{lvWarn, fmt.Sprintf("%s: draft acceptance %.0f%% is near the ~%d%% break-even; try --spec-draft-n-max 1",
					m.Name, a, breakEven)})
			}
		}
		if m.GPU != "" && m.WantGPU != "" && m.GPU != m.WantGPU {
			who := m.Name
			if sameID(m.Name, s.Routes.Helper) || m.Pinned {
				who = "helper " + m.Name
			}
			out = append(out, hint{lvWarn, fmt.Sprintf("%s runs on the %s, but its device %s is the %s",
				who, gpuNameOf(m.GPU, s.GPUs), m.gpuDevice(), gpuNameOf(m.WantGPU, s.GPUs))})
		}
	}
	return out
}

func hintLines(h []hint) []string {
	if len(h) == 0 {
		return []string{stOK.Render("no warnings")}
	}
	var out []string
	for _, x := range h {
		st := stWarn
		if x.level >= lvError {
			st = stBad
		}
		out = append(out, st.Render("! "+x.text))
	}
	return out
}

// ---- Log ------------------------------------------------------------------------------------------------------

func logLines(s *snapshot) []string {
	if s.LogErr != "" && len(s.Log) == 0 {
		return []string{stBad.Render("journalctl: " + s.LogErr)}
	}
	if len(s.Log) == 0 {
		return []string{stDim.Render("no log lines")}
	}
	l := s.Log[max(len(s.Log)-logShown, 0):]
	var out []string
	for _, x := range l {
		st := stText
		switch {
		case s.At.Sub(x.T) > staleLog:
			st = stDim
		case x.Level >= lvError:
			st = stBad
		case x.Level == lvWarn:
			st = stWarn
		case x.Level < lvInfo:
			st = stDim
		}
		out = append(out, stDim.Render(x.T.Format("15:04:05")+cellR(durStr(max(s.At.Sub(x.T).Seconds(), 0)), 5))+" "+st.Render(x.Text))
	}
	return out
}
