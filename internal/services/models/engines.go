package models

// Engine rows: a catalog model <engine>@<base> runs the files of its base on one of Lemonade's container engines
// (setup, Optional: engines) or a llama.cpp fork. models --apply registers it as user.<engine>@<base> with the
// engine's recipe and the base's files (no download). Engines run on the Strix Halo iGPU only, so their context and
// fit checks use the iGPU's memory alone. An older llm-provision registered engines as user.<id>@<engine> (state
// file: model_engines:<id>); the next apply deletes those entries.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/sys"
)

// engineOnly: a model only an engine runs, on the iGPU only: an engine row, or a model Lemonade pulls for one of its
// engines (halogen, ds4, rocmfpx, loom, strata).
func engineOnly(m config.Model) bool {
	_, ok := config.EngineOfRecipe(m.Recipe)
	return m.IsRow() || (pulled(m) && ok)
}

// fitsIGPU says whether a model fits the iGPU alone at the smallest context ("" = it does, else why not).
func fitsIGPU(e *env.Env, m config.Model) string {
	need, limit := float64(m.RAMGiB), limitOne(e)
	if kvKnown(m) {
		need, limit = memAt(m, minCtx), limitOne(e)-headroomGiB
	}
	if need > float64(limit) {
		return fmt.Sprintf("needs %s, more than the iGPU's %d GiB (engines run on the iGPU only)", gib(need), limit)
	}
	return ""
}

// igpuCtx is the context of each slot capped at the largest that fits the iGPU alone with every slot's KV cache
// (models with kv_gib_per_100k; others keep their context).
func igpuCtx(e *env.Env, m config.Model, o config.ModelOptions) int {
	if !kvKnown(m) {
		return o.Ctx
	}
	if c := maxCtx(m, limitOne(e)) / o.SlotCount() / 1024 * 1024; c > 0 && c < o.Ctx {
		return c
	}
	return o.Ctx
}

// engineCtx is the context a model gets on an engine: its own, at most the largest that fits the iGPU alone.
func engineCtx(e *env.Env, m config.Model) int {
	o := modelOpts(e, m)
	return igpuCtx(e, m, o)
}

// engineOffer says whether an engine can run a model ("" = it can): ticked in setup, installed (Lemonade lists it
// as ready; installed nil = Lemonade not asked, the setup choice counts), able to run the model's files and the model
// fits the iGPU. The menu offers only such engines; apply registers only such rows.
func engineOffer(e *env.Env, m config.Model, engine string, installed map[string]bool) string {
	x, _ := config.EngineByName(engine)
	switch {
	case !sys.ContainsStr(e.O.Engines, engine):
		return x.Label + " is not ticked in setup (Optional)"
	case installed != nil && !installed[engine]:
		return x.Label + " is not installed in Lemonade yet (sudo llm-provision setup)"
	}
	if why := config.EngineRuns(m, engine); why != "" {
		return why
	}
	return fitsIGPU(e, m)
}

// slotRecipe: Lemonade's parallel_requests works for the recipe (llama.cpp with every backend, Gufo).
func slotRecipe(recipe string) bool { return recipe == "llamacpp" || recipe == "gufo" }

// hasSlots: the model can serve several requests at once (models menu, SLOTS): a llama.cpp chat model this tool
// downloads, or an engine row whose engine takes parallel_requests.
func hasSlots(m config.Model) bool {
	if m.IsRow() {
		x, ok := config.EngineByName(m.Engine)
		return ok && slotRecipe(x.Recipe)
	}
	return llamaChat(m)
}

// baseOf is the model whose files an engine row runs (ok = false when the catalog has none).
func baseOf(list []config.Model, m config.Model) (config.Model, bool) {
	if !m.IsRow() {
		return config.Model{}, false
	}
	return findRow(list, m.Base)
}

// engineRegisterBody is the POST /api/v1/models/register body of an engine row: its base's local files under the
// engine's recipe. The llama.cpp forks (nathanw, halobox) keep recipe llamacpp; their backend is the recipe option
// llamacpp_backend (engineOptions).
func engineRegisterBody(m config.Model, main, mmproj string) map[string]any {
	x, _ := config.EngineByName(m.Engine)
	cp := map[string]string{"main": main}
	body := map[string]any{"model_name": "user." + name(m), "recipe": x.Recipe, "source": "local_path", "checkpoints": cp}
	var labels []string
	if mmproj != "" && m.Engine != "ds4" { // ds4 reads only main (and its own draft)
		cp["mmproj"] = mmproj
		labels = append(labels, "vision")
	}
	// Gufo and ROCm FPX draft with the model's own MTP layer only when the entry has the mtp label. Measured on
	// Qwen4-35B-A3B Q4_K_XL: Gufo writes 52.6 t/s without it, 137.4 t/s with it.
	if (m.Engine == "gufo" || m.Engine == "rocmfpx") && hasMTPLayer(main) {
		labels = append(labels, "mtp")
	}
	if labels != nil {
		body["labels"] = labels
	}
	return body
}

// rowRegisterBody is engineRegisterBody with the files an engine needs: Gufo gets a 16-bit vision file
// (vision16For); Gufo and ROCm FPX a separate MTP file as their draft (addMTPDraft).
func rowRegisterBody(e *env.Env, m config.Model, p fileplan) map[string]any {
	mm := p.mmproj
	if m.Engine == "gufo" && mm != "" && !wide16Vision(mm) { // Gufo reads only a 16-bit vision file
		mm = vision16For(e, m, mm)
	}
	body := engineRegisterBody(m, p.main, mm)
	if m.Engine == "gufo" || m.Engine == "rocmfpx" {
		addMTPDraft(body, p.main)
	}
	return body
}

// igpuIDs are the PCI device ids of the iGPU (the igpu_ids setting; models.Install sets it from the config).
var igpuIDs = []string{"1586"}

// drmRoot is where the GPUs are listed (a variable for the tests).
var drmRoot = "/sys/class/drm"

// igpuPCIIndex is the iGPU's position among the AMD GPUs sorted by PCI address (0 when it cannot tell).
func igpuPCIIndex(ids []string) int {
	cards, _ := filepath.Glob(filepath.Join(drmRoot, "card[0-9]*"))
	type gpu struct {
		addr string
		igpu bool
	}
	var l []gpu
	seen := map[string]bool{}
	for _, c := range cards {
		if strings.Contains(filepath.Base(c), "-") { // connectors (card0-DP-1)
			continue
		}
		dev, err := filepath.EvalSymlinks(filepath.Join(c, "device"))
		if err != nil || seen[dev] || sys.ReadTrim(filepath.Join(dev, "vendor")) != "0x1002" {
			continue
		}
		seen[dev] = true
		id := strings.TrimPrefix(sys.ReadTrim(filepath.Join(dev, "device")), "0x")
		l = append(l, gpu{filepath.Base(dev), sys.ContainsStr(ids, id)})
	}
	sort.Slice(l, func(i, j int) bool { return l[i].addr < l[j].addr })
	for i, g := range l {
		if g.igpu {
			return i
		}
	}
	return 0
}

// addMTPDraft gives an engine entry the model's separate MTP file (mtp-*.gguf next to the main file, as ggml-org's
// Q8_0 ships it) as its draft, with the mtp label. Gufo refuses Qwen4 with the mtp label and neither an MTP block in
// the GGUF nor such a file (seen: with the file, Gufo writes 130 t/s on the Q8_0 at 1M context).
func addMTPDraft(body map[string]any, main string) {
	cp := body["checkpoints"].(map[string]string)
	if hasMTPLayer(main) {
		return // engineRegisterBody already set the label; the MTP block is in the GGUF
	}
	d, _ := filepath.Glob(filepath.Join(filepath.Dir(main), "mtp-*.gguf"))
	if len(d) == 0 {
		return
	}
	cp["draft"] = d[0]
	labels, _ := body["labels"].([]string)
	if !sys.ContainsStr(labels, "mtp") {
		body["labels"] = append(labels, "mtp")
	}
}

// wide16Vision reports whether a vision file (mmproj) has its first vision weight in 16-bit (BF16 / F16) or F32:
// Gufo refuses a quantized one ("invalid BF16 Qwen vision tensor", ggml-org's Q8_0 mmproj).
var wide16Vision = func(mmproj string) bool {
	t, ok := tensorType(mmproj, "v.blk.0.attn_qkv.weight")
	return !ok || t == 0 || t == 1 || t == 30 // F32, F16, BF16; unknown: keep the file
}

// vision16For finds a 16-bit vision file for the model among the other installed models' vision files with the same
// vision header (same projector and sizes, i.e. the same base model). It returns mm when there is none. (A variable
// for the tests.)
var vision16For = func(e *env.Env, m config.Model, mm string) string {
	want, err := localMeta(mm)
	if err != nil {
		return mm
	}
	for _, o := range e.O.Catalog {
		if o.ID == m.ID || o.ID == m.Base || o.IsRow() || !o.Install { // rows have their base's files
			continue
		}
		p, ok := recordedPlan(e, o)
		if !ok || p.mmproj == "" || p.mmproj == mm || !wide16Vision(p.mmproj) {
			continue
		}
		if got, err := localMeta(p.mmproj); err == nil && sameVision(want, got) {
			sys.Info("[%s] Gufo: vision file %s (16-bit, same vision model; Gufo cannot read %s)", m.ID, p.mmproj, filepath.Base(mm))
			return p.mmproj
		}
	}
	sys.Warn("[%s] Gufo cannot read the quantized vision file %s and no 16-bit one of the same model is installed: it may fail to load", m.ID, filepath.Base(mm))
	return mm
}

// sameVision: two vision headers describe the same vision model: the same model name (general.name) and every
// clip.* key equal. The name is needed: Qwen3.8-Flash-Next's vision file has the same clip.* keys as Qwen4-35B-A3B's
// but other weights.
func sameVision(a, b map[string]any) bool {
	if fmt.Sprint(a["general.name"]) != fmt.Sprint(b["general.name"]) || a["general.name"] == nil {
		return false
	}
	n := 0
	for k, v := range a {
		if strings.HasPrefix(k, "clip.") {
			n++
			if fmt.Sprint(b[k]) != fmt.Sprint(v) {
				return false
			}
		}
	}
	return n > 0
}

// tensorType is the GGML type of a named tensor in a GGUF file (read from the header; false when not found).
func tensorType(file, name string) (uint32, bool) {
	f, err := os.Open(file)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	b := make([]byte, 8<<20)
	n, _ := io.ReadFull(f, b)
	return tensorTypeIn(b[:n], name)
}

func tensorTypeIn(b []byte, name string) (uint32, bool) {
	if len(b) < 24 || string(b[:4]) != "GGUF" {
		return 0, false
	}
	r := &ggufReader{b: b, p: 4}
	r.u32()
	nt := r.u64()
	nkv := r.u64()
	for i := uint64(0); i < nkv && r.err == nil; i++ {
		r.str()
		r.value(r.u32())
	}
	for i := uint64(0); i < nt && r.err == nil; i++ {
		k := r.str()
		dims := r.u32()
		for j := uint32(0); j < dims; j++ {
			r.u64()
		}
		t := r.u32()
		r.u64() // offset
		if r.err == nil && k == name {
			return t, true
		}
	}
	return 0, false
}

// hasMTPLayer reports whether a GGUF has a multi-token prediction layer (<arch>.nextn_predict_layers > 0).
var hasMTPLayer = func(gguf string) bool {
	meta, err := localMeta(gguf)
	if err != nil {
		return false
	}
	for k, v := range meta {
		if strings.HasSuffix(k, ".nextn_predict_layers") {
			switch n := v.(type) {
			case uint32:
				return n > 0
			case int32:
				return n > 0
			case uint64:
				return n > 0
			case int64:
				return n > 0
			case float64:
				return n > 0
			}
		}
	}
	return false
}

// engineOptions are the recipe options of an engine row: the context of each slot (iGPU budget), the slots
// (parallel_requests, for the engines that take it), and for the llama.cpp forks the backend, the iGPU and the
// sampling in use. The base's own llama-server args (-lzm, -fit) are left out: older forks may not know them.
func engineOptions(m config.Model, ctx int) map[string]any {
	o := map[string]any{"ctx_size": ctx}
	samp := m.SamplingInUse().Args()
	switch m.Engine {
	case "nathanw":
		// The container does not get our GPU order (MESA_VK_DEVICE_SELECT): Vulkan numbers the GPUs by PCI address
		// there, so with the external GPU at 68:00.0 the iGPU (69:00.0) is Vulkan1 (seen: Vulkan0 was the RX 9070
		// XT).
		o["llamacpp_backend"], o["llamacpp_device"], o["llamacpp_args"] = "nathanw", fmt.Sprintf("Vulkan%d", igpuPCIIndex(igpuIDs)), samp
	case "halobox":
		// Lemonade gives the container HIP_VISIBLE_DEVICES of the gfx1151 GPU, so ROCm0 inside is the iGPU
		o["llamacpp_backend"], o["llamacpp_device"], o["llamacpp_args"] = "halobox", "ROCm0", samp
	case "rocmfpx":
		if samp != "" {
			o["rocmfpx_args"] = samp
		}
	}
	if hasSlots(m) && m.Options.Slots > 1 {
		o["parallel_requests"] = m.Options.Slots
	}
	return o
}

// registerRow registers an engine row with Lemonade (or updates it) under user.<engine>@<base> and records it in the
// state file: on the base's disk, without files of its own (its base owns them). false = not registered.
func registerRow(e *env.Env, m config.Model, installed map[string]bool) bool {
	if why := engineOffer(e, m, m.Engine, installed); why != "" {
		sys.Warn("[%s] not registered: %s", m.ID, why)
		return false
	}
	base, _ := baseOf(e.O.Catalog, m)
	p, ok := recordedPlan(e, base)
	if !ok && !e.O.DryRun {
		sys.Warn("[%s] the registered files of %s are not known: not registered (models --apply again)", m.ID, m.Base)
		return false
	}
	body := rowRegisterBody(e, m, p)
	if e.O.DryRun {
		b, _ := json.Marshal(body)
		sys.Dry("register in Lemonade: %s", b)
		return true
	}
	if out, err := lemonade.Post(e, "/api/v1/models/register", body); err != nil {
		sys.Warn("[%s] not registered: %v: %s", m.ID, err, sys.FirstLines(string(out), 3))
		return false
	}
	record(m.ID, sys.OrStr(recordedDisk(base.ID), diskOf(base)), nil)
	sys.StateSet("lemonade_name:"+m.ID, name(m))
	sys.OK("[%s] registered as %s (the files of %s)", m.ID, lemonadeID(m), m.Base)
	return true
}

// recordedEngines are the engines an older llm-provision registered a model for as user.<id>@<engine> (state file).
func recordedEngines(id string) []string {
	var l []string
	_ = json.Unmarshal([]byte(sys.StateGet("model_engines:"+id)), &l)
	return l
}

// oldEntriesGone are the old engine entries this apply deleted (modelsWriteOptions removes their options).
var oldEntriesGone []string

// removeOldEngineEntries deletes the user.<id>@<engine> entries an older llm-provision registered for a model (their
// engines are engine rows now, registered under user.<engine>@<id>).
func removeOldEngineEntries(e *env.Env, m config.Model) {
	l := recordedEngines(m.ID)
	sort.Strings(l)
	var left []string // not deleted: tried again on the next apply
	for _, x := range l {
		n := "user." + config.OldEngineEntry(m.ID, x)
		if e.O.DryRun {
			sys.Dry("lemonade delete %s (the older name of %s)", n, config.RowID(x, m.ID))
			oldEntriesGone = append(oldEntriesGone, n)
			continue
		}
		if err := lemonade.CLI("delete", n); err != nil {
			sys.Warn("[%s] Lemonade did not delete %s (%v)", m.ID, n, err)
			left = append(left, x)
			continue
		}
		oldEntriesGone = append(oldEntriesGone, n)
		sys.OK("[%s] %s removed (now %s)", m.ID, n, "user."+config.RowID(x, m.ID))
	}
	if !e.O.DryRun {
		b, _ := json.Marshal(left)
		sys.StateSet("model_engines:"+m.ID, map[bool]string{true: "", false: string(b)}[len(left) == 0])
	}
}
