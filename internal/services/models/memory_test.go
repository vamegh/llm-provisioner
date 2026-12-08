package models

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"testing"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/hw"
)

// A model with 90 GiB at 128k context and 4 GiB per 100k tokens of context; native maximum 1M.
func kvModel() config.Model {
	return config.Model{ID: "kv", Source: "o/r:Q", SizeGB: 80, RAMGiB: 90, KVGiBPer100k: 4, NativeCtx: 1 << 20,
		Options: config.ModelOptions{Ctx: 131072, Backend: "vulkan"}}
}

func withDock(t *testing.T) *menu {
	e := menuEnv(t, false)
	e.HW.GTT = 120
	e.HW.HaveDGPU = true
	e.HW.DGPUs = []hw.GPU{{VRAMGiB: 16}}
	return newMenu(e)
}

func TestMemoryAtContext(t *testing.T) {
	m := kvModel()
	if got := memAt(m, 131072); got != 90 {
		t.Errorf("at the recommended context: %v", got)
	}
	if got := memAt(m, 131072+100000); got != 94 {
		t.Errorf("100k more: %v", got)
	}
	m.KVGiBPer100k = 0 // unknown: the fixed value
	if got := memAt(m, 524288); got != 90 {
		t.Errorf("unknown kv: %v", got)
	}
}

func TestLargestContextPerSet(t *testing.T) {
	mn := withDock(t)
	e, m := mn.e, kvModel()
	one := maxCtx(m, limitOne(e)) // (120-2-90)/4*100k + 131072
	both, ok := limitBoth(e)
	if !ok || both != 135 {
		t.Fatalf("both GPUs: %d %v", both, ok)
	}
	if one != 831072/1024*1024 {
		t.Errorf("one GPU: %d", one)
	}
	if two := maxCtx(m, both); two != 1<<20 { // 135-2-90 = 43 GiB -> 1.2M, capped at the native 1M
		t.Errorf("both GPUs: %d", two)
	}
	m.RAMGiB = 200
	if maxCtx(m, limitOne(e)) != 0 {
		t.Error("a model that does not fit has a context")
	}
	if maxCtx(config.Model{RAMGiB: 10}, 120) != 0 {
		t.Error("unknown kv gave a context")
	}
}

func TestPickSetFollowsContext(t *testing.T) {
	mn := withDock(t)
	e, m := mn.e, kvModel()
	m.NativeCtx = 0
	o := config.ModelOptions{Ctx: 131072, Backend: "rocm", Device: "ROCm0"}
	if got, set := pickSet(e, m, o); set != setOne || got.Device != "ROCm0" || got.Backend != "rocm" {
		t.Errorf("small context: %s %+v", set, got)
	}
	o.Ctx = 1000000 // 90 + 34.7 GiB: more than the iGPU, within both
	if got, set := pickSet(e, m, o); set != setBoth || got.Device != "Vulkan0,Vulkan1" || got.Backend != "vulkan" {
		t.Errorf("large context: %s %+v", set, got)
	}
	o.Ctx = 5000000
	if _, set := pickSet(e, m, o); set != setNever {
		t.Errorf("huge context: %s", set)
	}
	// without the external GPU there is only one set
	e.HW.HaveDGPU = false
	o.Ctx = 1000000
	if _, set := pickSet(e, m, o); set != setNever {
		t.Errorf("one GPU, large context: %s", set)
	}
}

// modelOpts chooses the GPUs from the context for a model with kv_gib_per_100k; a model without it keeps its dgpu entry.
func TestModelOptsUsesContext(t *testing.T) {
	mn := withDock(t)
	e, m := mn.e, kvModel()
	m.NativeCtx = 0
	if o := modelOpts(e, m); o.Device != "Vulkan0" {
		t.Errorf("recommended context: %+v", o)
	}
	m.ContextSize = 1000000
	if o := modelOpts(e, m); o.Device != "Vulkan0,Vulkan1" || o.Ctx != 1000000 {
		t.Errorf("large context: %+v", o)
	}
	old := kvModel()
	old.KVGiBPer100k = 0
	old.DGPU = &config.ModelOptions{Ctx: 524288, Device: "Vulkan0,Vulkan1"}
	if o := modelOpts(e, old); o.Device != "Vulkan0,Vulkan1" || o.Ctx != 524288 {
		t.Errorf("model without kv: %+v", o)
	}
}

func TestHelpPaneContext(t *testing.T) {
	mn := withDock(t)
	r := kvModel()
	r.NativeCtx = 0
	h := ansi.Strip(mn.helpCtx(r))
	for _, want := range []string{"iGPU maximum", "811k", "both GPUs max", "1177k", "Chosen: 128k tokens → iGPU alone"} {
		if !strings.Contains(h, want) {
			t.Errorf("missing %q in:\n%s", want, h)
		}
	}
	r.ContextSize = 1000000
	h = ansi.Strip(mn.helpCtx(r))
	if !strings.Contains(h, "both GPUs") || !strings.Contains(h, "811k or less keeps the second GPU free") {
		t.Errorf("both-GPU text:\n%s", h)
	}
	// one GPU only: just the single limit
	mn.e.HW.HaveDGPU = false
	r.ContextSize = 0
	if h = ansi.Strip(mn.helpCtx(r)); strings.Contains(h, "both GPUs max") || !strings.Contains(h, "iGPU maximum") {
		t.Errorf("single GPU pane:\n%s", h)
	}
	// unknown kv: no maximum rows
	r.KVGiBPer100k = 0
	if h = ansi.Strip(mn.helpCtx(r)); strings.Contains(h, "iGPU maximum") || !strings.Contains(h, "No KV figure") {
		t.Errorf("model without kv:\n%s", h)
	}
}

// The RAM column follows the chosen context; the toggle refuses only a model that cannot run at any context.
func TestRAMShownAndSelectable(t *testing.T) {
	mn := withDock(t)
	r := kvModel()
	if ramShown(r) != 90 {
		t.Errorf("ram %d", ramShown(r))
	}
	r.ContextSize = 231072
	if ramShown(r) != 94 {
		t.Errorf("ram at 231k: %d", ramShown(r))
	}
	if !fitsMachine(mn.e, r) {
		t.Error("model refused")
	}
	r.RAMGiB = 140 // more than 120 + 16 - 1 - 2
	if fitsMachine(mn.e, r) {
		t.Error("a model above both limits was accepted")
	}
	r.RAMGiB = 125 // fits only with the second GPU
	if !fitsMachine(mn.e, r) {
		t.Error("a model that fits both GPUs was refused")
	}
	mn.e.HW.HaveDGPU = false
	if fitsMachine(mn.e, r) {
		t.Error("without the second GPU it does not fit")
	}
}

// Every catalog model has the numbers the menu needs, they agree with each other, and the recommended context
// runs on the GPU set the model is meant for (one GPU, or both for needs_dgpu models).
func TestCatalogNumbers(t *testing.T) {
	mn := withDock(t)
	e := mn.e
	for _, m := range e.O.Catalog {
		if pulled(m) { // models Lemonade runs itself (speech, vLLM, NPU): no KV numbers
			okType := m.Type == "tts" || m.Type == "stt" || (m.Type == "chat" && backendModel(m))
			if m.Family == "" || m.Family == "Other" || !okType || m.RAMGiB <= 0 || m.Notes == "" {
				t.Errorf("%s: family %q type %q ram %d", m.ID, m.Family, m.Type, m.RAMGiB)
			}
			continue
		}
		if m.Family == "" || m.Family == "Other" || m.Type != "chat" {
			t.Errorf("%s: family %q type %q", m.ID, m.Family, m.Type)
		}
		if m.KVGiBPer100k <= 0 || m.NativeCtx <= 0 || m.Notes == "" || m.RAMGiB <= 0 {
			t.Errorf("%s: kv %v native %d ram %d notes %q", m.ID, m.KVGiBPer100k, m.NativeCtx, m.RAMGiB, m.Notes)
		}
		if m.TestedCtx > m.NativeCtx || m.Options.Ctx > m.NativeCtx {
			t.Errorf("%s: ctx above the native maximum (rec %d, tested %d, native %d)", m.ID, m.Options.Ctx, m.TestedCtx, m.NativeCtx)
		}
		if m.SpeedEst && m.SpeedTPS == 0 {
			t.Errorf("%s: speed_estimate without speed_tps", m.ID)
		}
		if m.DGPU != nil {
			t.Errorf("%s: dgpu entry left (the GPU set follows the context)", m.ID)
		}
		_, set := pickSet(e, m, modelOpts(e, m))
		want := setOne
		if m.NeedsDGPU {
			want = setBoth
		}
		if set != want && !(m.NeedsDGPU && set == setOne) {
			t.Errorf("%s: recommended context %d runs on %q, want %q (%.0f GiB)", m.ID, m.Options.Ctx, set, want, memAt(m, m.Options.Ctx))
		}
		if !fitsMachine(e, m) {
			t.Errorf("%s: does not fit the machine", m.ID)
		}
	}
}
