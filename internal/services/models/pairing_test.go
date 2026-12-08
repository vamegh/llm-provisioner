package models

import (
	"strings"
	"testing"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/hw"
)

func catalogModel(t *testing.T, id string) config.Model {
	o := config.Defaults()
	config.LoadCatalog(o)
	for _, m := range o.Catalog {
		if m.ID == id {
			return m
		}
	}
	t.Fatalf("no %s in the template catalog", id)
	return config.Model{}
}

// The template catalog has the helper (vision, thinking off) and the two speech models (pulled by Lemonade).
func TestTemplateHelperAndSpeech(t *testing.T) {
	h := catalogModel(t, "qwen35-4b-helper")
	if !h.Helper || !h.Has("vision") || !strings.Contains(h.Options.Args, "--reasoning off") || !strings.Contains(h.Options.Args, "--spec-type draft-mtp") || h.Sampling.Args() != "--temp 0.7 --top-p 0.8 --top-k 20 --min-p 0 --repeat-penalty 1 --presence-penalty 1.5" {
		t.Fatalf("helper: %+v", h)
	}
	for id, typ := range map[string]string{"kokoro-v1": "tts", "whisper-large-v3-turbo": "stt"} {
		m := catalogModel(t, id)
		if m.Type != typ || !pulled(m) || !m.Has(typ) || lemonadeID(m) != m.Pull {
			t.Errorf("%s: %+v", id, m)
		}
	}
	if m := catalogModel(t, "flashnext-q4kxl"); !m.Has("vision") || m.Helper {
		t.Errorf("Flash-Next has vision through its mmproj: %+v", m.Abilities)
	}
	if m := catalogModel(t, "gpt-oss-20b"); m.Has("vision") {
		t.Error("gpt-oss-20b has no vision")
	}
}

// Two chat models at once only when the helper fits next to the biggest main model (or the dock holds it).
func TestPairing(t *testing.T) {
	e := menuEnv(t, false)
	e.HW.GTT = 120
	h := catalogModel(t, "qwen35-4b-helper")
	small := config.Model{ID: "small", Type: "chat", Source: "o/r:Q", RAMGiB: 40, Options: config.ModelOptions{Ctx: 32768}}
	big := config.Model{ID: "big", Type: "chat", Source: "o/r:Q", RAMGiB: 115, Options: config.ModelOptions{Ctx: 32768}}
	if n, _ := pairing(e, []config.Model{small}); n != 1 {
		t.Errorf("no helper: %d", n)
	}
	if n, why := pairing(e, []config.Model{small, h}); n != 2 || !strings.Contains(why, "next to") {
		t.Errorf("40 + 8 GiB: %d %s", n, why)
	}
	if n, why := pairing(e, []config.Model{big, h}); n != 1 || !strings.Contains(why, "swaps") {
		t.Errorf("115 + 8 GiB: %d %s", n, why)
	}
	e.HW.HaveDGPU, e.HW.DGPUs = true, []hw.GPU{{VRAMGiB: 16}}
	if n, why := pairing(e, []config.Model{big, h}); n != 2 || !strings.Contains(why, "external GPU") {
		t.Errorf("dock: %d %s", n, why)
	}
	split := config.Model{ID: "split", Type: "chat", Source: "o/r:Q", RAMGiB: 128, KVGiBPer100k: 1, NativeCtx: 131072, Options: config.ModelOptions{Ctx: 32768}}
	if n, why := pairing(e, []config.Model{split, h}); n != 1 || !strings.Contains(why, "both GPUs") {
		t.Errorf("a model split over both GPUs leaves no room for the helper: %d %s", n, why)
	}
	if o := modelOpts(e, h); o.Device != "Vulkan1" || o.Backend != "vulkan" {
		t.Errorf("helper on the dock: %+v", o)
	}
	e.O.GPUFirst = "egpu"
	if o := modelOpts(e, h); o.Device != "Vulkan0" {
		t.Errorf("helper on the dock when it is device 0: %+v", o)
	}
}

// A main model without vision gets a router that sends images to the helper; a model with vision gets none.
func TestRouters(t *testing.T) {
	h := catalogModel(t, "qwen35-4b-helper")
	noVis := catalogModel(t, "gpt-oss-20b")
	vis := catalogModel(t, "flashnext-q4kxl")
	r := routers([]config.Model{noVis, vis, h})
	if len(r) != 1 {
		t.Fatalf("want one router, got %d", len(r))
	}
	p := r[0]
	rt := p["routing"].(map[string]any)
	c := rt["candidates"].([]string)
	if p["model_name"] != "user.gpt-oss-20b-GGUF-Vision" || p["recipe"] != "collection.router" || c[0] != "user.gpt-oss-20b-GGUF" || c[1] != "user.Qwen3.5-4B-MTP-Helper" || rt["default_model"] != c[0] {
		t.Fatalf("policy: %+v", p)
	}
	rule := rt["rules"].([]any)[0].(map[string]any)
	if rule["match"].(map[string]any)["has_images"] != true || rule["route_to"] != c[1] {
		t.Fatalf("rule: %+v", rule)
	}
	if len(routers([]config.Model{noVis})) != 0 {
		t.Error("router without any vision model")
	}
	if v, ok := visionModel([]config.Model{noVis, vis}); !ok || v.ID != vis.ID {
		t.Error("without a helper the smallest vision chat model takes the images")
	}
}

func TestMainFile(t *testing.T) {
	menuEnv(t, false)
	record("m", "system", []string{"/x/m/mmproj-F16.gguf", "/x/m/M-00002-of-00002.gguf", "/x/m/M-00001-of-00002.gguf", "/x/m/README.txt"})
	if f := MainFile(config.Model{ID: "m"}); f != "/x/m/M-00001-of-00002.gguf" {
		t.Fatalf("main file: %q", f)
	}
}
