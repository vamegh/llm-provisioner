package models

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/hw"
	"llm-provisioner/internal/sys"
)

// gufoBase is a Qwen4 model Gufo has kernels for, and its Gufo row.
func gufoBase() config.Model {
	return config.Model{ID: "ggml-org-qwen4-35b-a3b-q8_0", Type: "chat", Description: "Qwen4-35B-A3B Q8_0", Install: true,
		Source: "ggml-org/Qwen4-35B-A3B-GGUF:Q8_0", MMProj: "mmproj-Qwen4-35B-A3B-Q8_0.gguf", SizeGB: 37, RAMGiB: 45, KVGiBPer100k: 1.9,
		NativeCtx: 1 << 20, Options: config.ModelOptions{Ctx: 65536, Backend: "rocm"}}
}

// An engine row is named engine first, in the tool and in Lemonade.
func TestRowLemonadeID(t *testing.T) {
	menuEnv(t, false) // a fresh state file
	r := config.NewRow(gufoBase(), "gufo")
	if r.ID != "gufo@ggml-org-qwen4-35b-a3b-q8_0" || lemonadeID(r) != "user.gufo@ggml-org-qwen4-35b-a3b-q8_0" || LemonadeID(r) != lemonadeID(r) {
		t.Fatalf("%s %s", r.ID, lemonadeID(r))
	}
	if routerName(r) != "user.gufo@ggml-org-qwen4-35b-a3b-q8_0-Vision" {
		t.Fatal(routerName(r))
	}
}

// The register body of a row: its base's files under the engine's recipe. Gufo gets a 16-bit vision file of the
// same model instead of a quantized one, and the separate mtp-*.gguf as its draft with the mtp label.
func TestRowRegisterBody(t *testing.T) {
	e := menuEnv(t, false)
	d := t.TempDir()
	main := filepath.Join(d, "Qwen4-35B-A3B-Q8_0-00001-of-00002.gguf")
	_ = os.WriteFile(main, nil, 0644)
	_ = os.WriteFile(filepath.Join(d, "mtp-Qwen4-35B-A3B-Q8_0.gguf"), nil, 0644)
	oldMTP, oldWide, oldV16 := hasMTPLayer, wide16Vision, vision16For
	defer func() { hasMTPLayer, wide16Vision, vision16For = oldMTP, oldWide, oldV16 }()
	hasMTPLayer = func(string) bool { return false }
	wide16Vision = func(f string) bool { return strings.Contains(f, "BF16") }
	vision16For = func(_ *env.Env, _ config.Model, mm string) string { return "/other/mmproj-BF16.gguf" }
	p := fileplan{main: main, mmproj: filepath.Join(d, "mmproj-Q8_0.gguf")}
	b := rowRegisterBody(e, config.NewRow(gufoBase(), "gufo"), p)
	cp := b["checkpoints"].(map[string]string)
	if b["model_name"] != "user.gufo@ggml-org-qwen4-35b-a3b-q8_0" || b["recipe"] != "gufo" || b["source"] != "local_path" || cp["main"] != main {
		t.Fatalf("gufo: %v", b)
	}
	if cp["mmproj"] != "/other/mmproj-BF16.gguf" || cp["draft"] != filepath.Join(d, "mtp-Qwen4-35B-A3B-Q8_0.gguf") {
		t.Fatalf("gufo files: %v", cp)
	}
	if l := b["labels"].([]string); strings.Join(l, ",") != "vision,mtp" {
		t.Fatalf("gufo labels: %v", l)
	}
	n := rowRegisterBody(e, config.NewRow(gufoBase(), "nathanw"), p) // the fork keeps the quantized vision file, no draft
	if cp := n["checkpoints"].(map[string]string); n["recipe"] != "llamacpp" || cp["mmproj"] != p.mmproj || cp["draft"] != "" || strings.Join(n["labels"].([]string), ",") != "vision" {
		t.Fatalf("nathanw: %v", n)
	}
	if cp := rowRegisterBody(e, config.NewRow(gufoBase(), "ds4"), p)["checkpoints"].(map[string]string); cp["mmproj"] != "" {
		t.Fatalf("ds4 got an mmproj: %v", cp)
	}
	hasMTPLayer = func(string) bool { return true } // the MTP block is in the GGUF: label, no separate draft
	g := rowRegisterBody(e, config.NewRow(gufoBase(), "gufo"), fileplan{main: main})
	if cp := g["checkpoints"].(map[string]string); cp["draft"] != "" || strings.Join(g["labels"].([]string), ",") != "mtp" {
		t.Fatalf("gufo with an MTP layer: %v", g)
	}
	if l, _ := rowRegisterBody(e, config.NewRow(gufoBase(), "nathanw"), fileplan{main: main})["labels"].([]string); l != nil {
		t.Fatalf("nathanw labels: %v", l)
	}
}

// Slots are Lemonade's parallel_requests: ctx_size stays the context of one request, -np is gone; only the
// recipes that take it get it.
func TestSlotsOptions(t *testing.T) {
	o := llamaOptions(config.ModelOptions{Ctx: 65536, Slots: 4, Backend: "vulkan", Device: "Vulkan0"}, nil)
	if o["ctx_size"] != 65536 || o["parallel_requests"] != 4 || o["llamacpp_args"] != "-ngl all -fit off" {
		t.Fatalf("4 slots: %v", o)
	}
	if o := llamaOptions(config.ModelOptions{Ctx: 65536}, nil); o["parallel_requests"] != nil {
		t.Fatalf("1 slot: %v", o)
	}
	r := config.NewRow(gufoBase(), "gufo")
	r.Options.Slots = 3
	if o := engineOptions(r, 1000); len(o) != 2 || o["ctx_size"] != 1000 || o["parallel_requests"] != 3 {
		t.Fatalf("gufo options %v", o)
	}
	h := config.NewRow(gufoBase(), "halobox")
	if o := engineOptions(h, 65536); o["llamacpp_backend"] != "halobox" || o["llamacpp_device"] != "ROCm0" || o["parallel_requests"] != nil {
		t.Fatalf("halobox options %v", o)
	}
	x := config.NewRow(gufoBase(), "rocmfpx")
	x.Options.Slots = 3
	if o := engineOptions(x, 1000); o["parallel_requests"] != nil || hasSlots(x) {
		t.Fatalf("rocmfpx has no parallel_requests: %v", o)
	}
	if !hasSlots(r) || !hasSlots(gufoBase()) || hasSlots(config.Model{ID: "k", Pull: "kokoro-v1", Type: "tts"}) {
		t.Fatal("hasSlots")
	}
}

// The memory counts every slot: the KV cache of slots x context, in the menu, the helpers and the iGPU cap of a row.
func TestSlotsMemory(t *testing.T) {
	e := menuEnv(t, false)
	m := kvModel()
	m.Options.Slots = 4
	if memCtxOf(m) != 4*131072 || helperMem(e, m) != memAt(m, 4*131072) || mainPool(e, m).igpu != memAt(m, 4*131072) {
		t.Fatalf("4 slots: %d %v", memCtxOf(m), helperMem(e, m))
	}
	r := config.NewRow(gufoBase(), "gufo")
	r.ContextSize = 1 << 20
	one := modelOpts(e, r).Ctx
	r.Options.Slots = 4
	four := modelOpts(e, r).Ctx
	if one <= four || four > maxCtx(r, limitOne(e))/4 || memAt(r, four*4) > float64(limitOne(e)-headroomGiB) {
		t.Fatalf("iGPU cap: 1 slot %d, 4 slots %d", one, four)
	}
	mm := testMenu(t, false)
	big := kvModel()
	big.Options.Slots = 8
	if mm.fit(kvModel()) == setNever || mm.fit(big) != setNever {
		t.Fatalf("fit with 8 slots: %s", mm.fit(big))
	}
}

// Engines run on the iGPU only: a model that needs both GPUs gets no engine, and an engine-only model or row never
// counts as fitting both GPUs.
func TestEngineMemory(t *testing.T) {
	e := menuEnv(t, false)
	e.O.Engines = []string{"gufo", "nathanw", "halogen"}
	m := gufoBase()
	if engineOffer(e, m, "gufo", nil) != "" || engineOffer(e, m, "halogen", nil) == "" || engineOffer(e, m, "halobox", nil) == "" {
		t.Fatal("offer: gufo runs it, halogen runs no GGUF, halobox is not ticked in setup")
	}
	big := config.Model{ID: "big", Source: "o/r:Q", RAMGiB: 130}
	if fitsIGPU(e, big) == "" || engineOffer(e, big, "nathanw", nil) == "" {
		t.Fatal("a model bigger than the iGPU was offered an engine")
	}
	e.O.Engines = append(e.O.Engines, "loom", "strata")
	if engineOffer(e, m, "loom", nil) == "" || engineOffer(e, m, "strata", nil) == "" {
		t.Fatal("loom / strata offered for a GGUF of ours (they run only their registry models)")
	}
	if !engineOnly(config.Model{ID: "s", Pull: "Qwen3.6-35B-A3B-Strata", Recipe: "strata"}) || !engineOnly(config.Model{ID: "l", Pull: "Qwen3.5-4B-Loom", Recipe: "loom"}) {
		t.Fatal("Loom / Strata models are not engine-only (iGPU budget)")
	}
	if engineOffer(e, m, "nathanw", map[string]bool{"gufo": true}) == "" {
		t.Fatal("an engine Lemonade has not installed was offered")
	}
	em := config.Model{ID: "lemonade-h", Pull: "H", Recipe: "halogen", RAMGiB: 116}
	mm := testMenu(t, false)
	mm.e.HW.HaveDGPU = true
	if !engineOnly(em) || mm.fit(em) != setOne {
		t.Fatalf("engine-only fit %s", mm.fit(em))
	}
	em.RAMGiB = 125
	if mm.fit(em) != setNever {
		t.Fatalf("engine-only model over the iGPU: %s", mm.fit(em))
	}
	row := config.NewRow(config.Model{ID: "b", Type: "chat", Source: "o/r:Q", RAMGiB: 125}, "nathanw")
	if !engineOnly(row) || mm.fit(row) != setNever || onEGPU(mm.e, row) {
		t.Fatalf("a row over the iGPU: %s", mm.fit(row))
	}
	if backendMissing(e, config.Model{ID: "d", Pull: "D", Recipe: "ds4"}) == "" {
		t.Fatal("a ds4 model without the ds4 engine is not refused")
	}
}

// BENCH: ticking an engine adds the row <engine>@<id> under its base (set to install); unticking a row that was
// never applied drops it, an installed one is removed on apply; unticking the base takes its rows with it.
func TestMenuEngineTick(t *testing.T) {
	m := testMenu(t, false)
	m.e.O.Engines = []string{"gufo", "nathanw", "halogen"}
	m.engines = map[string]bool{"gufo": true, "halogen": true}
	base := "unsloth-qwen38-27b"
	id := "gufo@" + base
	r := m.goTo(t, base)
	record(base, "system", nil) // installed
	open := func() int {
		m.goTo(t, base)
		m.col, m.md = colSpeed, mdNone
		m.Update(key("enter"))
		at := -1
		var labels []string
		for i, a := range m.acts {
			if a.check {
				labels = append(labels, a.label)
				at = i
			}
		}
		if len(labels) != 1 || !strings.Contains(labels[0], "Gufo") { // nathanw is not installed, halogen runs no GGUF
			t.Fatalf("engines offered: %v", labels)
		}
		m.actCur = at
		return at
	}
	if r.Install != true {
		t.Fatal("the template model is not set to install")
	}
	open()
	m.Update(key("enter")) // tick
	i := m.rowIndex(id)
	if i < 0 || !m.rows[i].Install || m.rows[i].Base != base || m.rowChange(m.rows[i]).sign != "+" || !m.pending() {
		t.Fatalf("row not added: %d pending %v", i, m.pending())
	}
	for k, it := range m.items { // listed right under its base
		if it.kind == itModel && m.rows[it.row].ID == base && (k+1 >= len(m.items) || m.rows[m.items[k+1].row].ID != id) {
			t.Fatal("the row is not under its base")
		}
	}
	if got := ansi.Strip(m.itemLine(m.itemOf(id), 150)); !strings.Contains(got, "↳ "+id) || !strings.Contains(got, "gufo") {
		t.Fatalf("row line: %q", got)
	}
	if !m.acts[open()].on {
		t.Fatal("the engine is not ticked")
	}
	m.Update(key("enter")) // untick: never applied, so it goes
	if m.rowIndex(id) >= 0 || m.pending() {
		t.Fatalf("unticked row still there (pending %v)", m.pending())
	}
	open()
	m.Update(key("enter"))
	record(id, "system", nil) // applied
	open()
	m.Update(key("enter"))
	if i := m.rowIndex(id); i < 0 || m.rows[i].Install || m.rowChange(m.rows[i]).sign != "−" {
		t.Fatalf("an installed row is not removed on apply: %d", i)
	}
	open()
	m.Update(key("enter")) // ticked again
	m.goTo(t, base)
	m.md, m.col = mdNone, colInst
	m.Update(key("enter")) // [x] -> [D]
	m.Update(key("enter")) // [D] -> [ ]: the base and its rows
	if i := m.rowIndex(id); m.rows[m.rowIndex(base)].Install || i < 0 || m.rows[i].Install {
		t.Fatal("unticking the base kept its row")
	}
	own := config.OwnRows(m.rows)[m.rowIndex(id)] // what the config file gets
	if own.Source != "" || own.RAMGiB != 0 || own.Engine != "gufo" || own.Base != base {
		t.Fatalf("saved row %+v", own)
	}
}

// itemOf is the list line of a model (-1 = not shown).
func (m *menu) itemOf(id string) int {
	for i, it := range m.items {
		if it.kind == itModel && m.rows[it.row].ID == id {
			return i
		}
	}
	return -1
}

// A row needs its base: not selected without it, and removed (its Lemonade entry) when the base is removed.
func TestSelectRows(t *testing.T) {
	dir := t.TempDir()
	sys.StatePath = filepath.Join(dir, "state.json")
	e := testEnv()
	e.O.DataMount = dir
	e.HW = hw.New(e.O)
	e.HW.GTT = 120
	e.O.ReserveGB = 0
	e.O.Engines = []string{"gufo"}
	b := gufoBase()
	b.SizeGB = 1
	e.O.ModelCatalog = []config.Model{{ID: "gufo@" + b.ID, Engine: "gufo", Base: b.ID, Install: true}, b}
	Select(e)
	if len(e.Selected) != 2 || e.O.Catalog[e.Selected[1]].ID != "gufo@"+b.ID || e.O.Catalog[e.Selected[1]].SizeGB != 0 {
		t.Fatalf("selected %v", e.Selected)
	}
	e.O.ModelCatalog[1].Install = false
	record("gufo@"+b.ID, "system", nil)
	Select(e)
	if len(e.Selected) != 0 || len(toRemove(e)) != 1 || toRemove(e)[0].ID != "gufo@"+b.ID {
		t.Fatalf("selected %v, remove %v", e.Selected, toRemove(e))
	}
}

// The old engine entries user.<id>@<engine> are deleted by the next apply (dry run: listed) with their options.
func TestRemoveOldEngineEntries(t *testing.T) {
	e := menuEnv(t, false)
	e.O.DryRun = true
	sys.StateSet("model_engines:"+gufoBase().ID, `["gufo"]`)
	oldEntriesGone = nil
	removeOldEngineEntries(e, gufoBase())
	if strings.Join(oldEntriesGone, ",") != "user.ggml-org-qwen4-35b-a3b-q8_0@gufo" {
		t.Fatalf("%v", oldEntriesGone)
	}
}

// nathanw's Vulkan number is the iGPU's position among the AMD GPUs by PCI address.
func TestIGPUPCIIndex(t *testing.T) {
	root := t.TempDir()
	old := drmRoot
	defer func() { drmRoot = old }()
	drmRoot = root
	mk := func(card, addr, id string) {
		dev := filepath.Join(root, "devices", addr)
		_ = os.MkdirAll(dev, 0755)
		_ = os.WriteFile(filepath.Join(dev, "vendor"), []byte("0x1002\n"), 0644)
		_ = os.WriteFile(filepath.Join(dev, "device"), []byte("0x"+id+"\n"), 0644)
		_ = os.MkdirAll(filepath.Join(root, card), 0755)
		_ = os.Symlink(dev, filepath.Join(root, card, "device"))
	}
	mk("card0", "0000:69:00.0", "1586") // the iGPU listed first by the kernel
	mk("card1", "0000:68:00.0", "7550") // the RX 9070 XT at the lower address
	if i := igpuPCIIndex([]string{"1586"}); i != 1 {
		t.Fatalf("with the eGPU: %d", i)
	}
	if i := igpuPCIIndex([]string{"ffff"}); i != 0 {
		t.Fatalf("unknown iGPU: %d", i)
	}
}

// A separate mtp-*.gguf next to the main file becomes the draft of a Gufo entry, with the mtp label.
func TestAddMTPDraft(t *testing.T) {
	d := t.TempDir()
	main := filepath.Join(d, "M-Q8_0-00001-of-00003.gguf")
	_ = os.WriteFile(main, nil, 0644)
	old := hasMTPLayer
	defer func() { hasMTPLayer = old }()
	hasMTPLayer = func(string) bool { return false }
	body := map[string]any{"checkpoints": map[string]string{"main": main}, "labels": []string{"vision"}}
	addMTPDraft(body, main)
	if body["checkpoints"].(map[string]string)["draft"] != "" {
		t.Fatal("draft without an mtp file")
	}
	_ = os.WriteFile(filepath.Join(d, "mtp-M-Q8_0.gguf"), nil, 0644)
	addMTPDraft(body, main)
	if cp := body["checkpoints"].(map[string]string); cp["draft"] != filepath.Join(d, "mtp-M-Q8_0.gguf") {
		t.Fatalf("draft: %v", cp)
	}
	if l := body["labels"].([]string); len(l) != 2 || l[1] != "mtp" {
		t.Fatalf("labels: %v", l)
	}
}

// Two vision headers match when every clip.* key is equal.
func TestSameVision(t *testing.T) {
	a := map[string]any{"clip.projector_type": "qwen3vl_merger", "clip.vision.block_count": 27.0, "general.name": "Qwen4-35B-A3B"}
	b := map[string]any{"clip.projector_type": "qwen3vl_merger", "clip.vision.block_count": 27.0, "general.name": "Qwen4-35B-A3B"}
	if !sameVision(a, b) {
		t.Fatal("same")
	}
	b["general.name"] = "Qwen3.8-Flash-Next" // same clip.* keys, other weights
	if sameVision(a, b) {
		t.Fatal("another model's vision file")
	}
	b["general.name"] = "Qwen4-35B-A3B"
	b["clip.vision.block_count"] = 24.0
	if sameVision(a, b) || sameVision(map[string]any{}, b) {
		t.Fatal("different")
	}
}
