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
	h := catalogModel(t, "unsloth-qwen35-4b-helper")
	if !h.Helper || !h.Has("vision") || !strings.Contains(h.Options.Args, "--reasoning off") || !strings.Contains(h.Options.Args, "--spec-type draft-mtp") || h.Sampling.Args() != "--temp 0.7 --top-p 0.8 --top-k 20 --min-p 0 --repeat-penalty 1 --presence-penalty 1.5" {
		t.Fatalf("helper: %+v", h)
	}
	for id, typ := range map[string]string{"lemonade-kokoro-v1": "tts", "lemonade-whisper-large-v3-turbo": "stt"} {
		m := catalogModel(t, id)
		if m.Type != typ || !pulled(m) || !m.Has(typ) || lemonadeID(m) != m.Pull {
			t.Errorf("%s: %+v", id, m)
		}
	}
	if m := catalogModel(t, "unsloth-flashnext-q4kxl"); !m.Has("vision") || m.Helper {
		t.Errorf("Flash-Next has vision through its mmproj: %+v", m.Abilities)
	}
	if m := catalogModel(t, "unsloth-gpt-oss-20b"); m.Has("vision") {
		t.Error("unsloth-gpt-oss-20b has no vision")
	}
}

// The helpers of a chat model: the model itself by default; only helpers that fit next to it are offered, best place
// first (the recommended helper first); a helper of the main role on the external GPU gets that GPU.
func TestHelperChoice(t *testing.T) {
	e := menuEnv(t, false)
	e.HW.GTT = 120
	h := catalogModel(t, "unsloth-qwen35-4b-helper")
	h.Install = true
	small := config.Model{ID: "small", Type: "chat", Source: "o/r:Q", RAMGiB: 40, Install: true, Options: config.ModelOptions{Ctx: 32768}}
	big := config.Model{ID: "big", Type: "chat", Source: "o/r:Q", RAMGiB: 113, Install: true, Options: config.ModelOptions{Ctx: 32768}}
	big2 := config.Model{ID: "big2", Type: "chat", Source: "o/r:Q", RAMGiB: 113, Install: true, Options: config.ModelOptions{Ctx: 32768}}
	rows := []config.Model{small, big, big2, h}
	p := resolveHelpers(e, rows, small)
	if !p[0].Self || p[0].Chosen {
		t.Fatalf("default main helper is the model itself: %+v", p[0])
	}
	if p[2].Model.ID != h.ID || p[2].Place != placeIGPU {
		t.Fatalf("default vision helper of a model without vision: the smallest vision model that fits: %+v", p[2])
	}
	c := helperCandidates(e, rows, big, roleMain)
	if !c[0].Self {
		t.Fatalf("this model itself is the top choice: %+v", c[0])
	}
	for _, x := range c {
		if x.Model.ID == "big2" || x.Model.ID == "small" {
			t.Errorf("%s does not fit next to a 113 GiB model: %+v", x.Model.ID, x)
		}
	}
	c = helperCandidates(e, rows, small, roleMain)
	if len(c) < 2 || c[1].Model.ID != h.ID {
		t.Fatalf("the recommended helper comes right after the model itself: %+v", c)
	}
	if n, _ := loadedAtOnce(e, rows); n != 2 {
		t.Errorf("default helpers: the vision helper of small next to it: %d", n)
	}
	small.Helpers = &config.HelperSet{Main: h.ID}
	rows[0] = small
	p = resolveHelpers(e, rows, small)
	if p[0].Model.ID != h.ID || !p[0].Fits || p[2].Model.ID != h.ID || !strings.Contains(p[2].Why, "main helper has vision") {
		t.Fatalf("chosen main helper, vision from it: %+v / %+v", p[0], p[2])
	}
	if n, _ := loadedAtOnce(e, rows); n != 2 {
		t.Errorf("main model + one helper: %d", n)
	}
	// with the dock: the helper runs on the external GPU, first in the list
	e.HW.HaveDGPU, e.HW.DGPUs = true, []hw.GPU{{VRAMGiB: 16}}
	c = helperCandidates(e, rows, big, roleMain)
	if len(c) < 2 || c[1].Model.ID != h.ID || c[1].Place != placeEGPU {
		t.Fatalf("dock: %+v", c)
	}
	e.O.Catalog = rows
	if o := modelOpts(e, h); o.Device != "Vulkan1" || o.Backend != "vulkan" {
		t.Errorf("helper on the dock: %+v", o)
	}
	if o := modelOpts(e, big); o.Device == "Vulkan1" {
		t.Errorf("a main model is not moved to the dock: %+v", o)
	}
	// a model split over both GPUs leaves the external GPU busy
	split := config.Model{ID: "split", Type: "chat", Source: "o/r:Q", RAMGiB: 125, KVGiBPer100k: 1, NativeCtx: 131072, Install: true, Options: config.ModelOptions{Ctx: 32768}}
	for _, x := range helperCandidates(e, append(rows, split), split, roleMain) {
		if x.Place == placeEGPU {
			t.Errorf("split model: no helper on the external GPU: %+v", x)
		}
	}
	// built in: vision of a model with vision
	vis := catalogModel(t, "unsloth-flashnext-q4kxl")
	vis.Install = true
	if p := resolveHelpers(e, append(rows, vis), vis); !p[2].BuiltIn {
		t.Errorf("Flash-Next has vision built in: %+v", p[2])
	}
}

// A chat model without vision gets a router that sends images to its vision helper; one with vision gets none.
func TestRouters(t *testing.T) {
	e := menuEnv(t, false)
	e.HW.GTT = 120
	h := catalogModel(t, "unsloth-qwen35-4b-helper")
	noVis := catalogModel(t, "unsloth-gpt-oss-20b")
	vis := catalogModel(t, "unsloth-flashnext-q4kxl")
	h.Install, noVis.Install, vis.Install = true, true, true
	r := routers(e, []config.Model{noVis, vis, h})
	if len(r) != 1 {
		t.Fatalf("want one router, got %d", len(r))
	}
	p := r[0]
	rt := p["routing"].(map[string]any)
	c := rt["candidates"].([]string)
	if p["model_name"] != "user.unsloth-gpt-oss-20b-Vision" || p["recipe"] != "collection.router" || c[0] != "user.unsloth-gpt-oss-20b" || c[1] != "user.unsloth-qwen35-4b-helper" || rt["default_model"] != c[0] {
		t.Fatalf("policy: %+v", p)
	}
	rule := rt["rules"].([]any)[0].(map[string]any)
	if rule["match"].(map[string]any)["has_images"] != true || rule["route_to"] != c[1] {
		t.Fatalf("rule: %+v", rule)
	}
	if len(routers(e, []config.Model{noVis})) != 0 {
		t.Error("router without any vision model")
	}
	noVis.Helpers = &config.HelperSet{Vision: "none"}
	if len(routers(e, []config.Model{noVis, vis, h})) != 0 {
		t.Error("vision: none means no router")
	}
}

// user.Helper sends every request to one model; the loaded main model is the unpinned chat model.
func TestHelperRouterAndLoadedMain(t *testing.T) {
	p := helperRouterPolicy("user.X", "")
	rt := p["routing"].(map[string]any)
	if p["model_name"] != HelperRouter || rt["default_model"] != "user.X" || len(rt["rules"].([]any)) != 1 {
		t.Fatalf("policy: %+v", p)
	}
	e := menuEnv(t, false)
	e.HW.GTT = 120
	cat := []config.Model{{ID: "big", Type: "chat", LemonadeName: "Big", Source: "o/r:Q", RAMGiB: 40, Install: true}, {ID: "h", Type: "chat", LemonadeName: "H", Source: "o/r:Q", RAMGiB: 4, Install: true}}
	l := []loadedModel{{Name: "h", Pinned: true}, {Name: "lemonade-kokoro-v1"}, {Name: "user.big"}}
	if m, ok := loadedMain(e, cat, l); !ok || m.ID != "big" {
		t.Fatalf("main %v %v", m, ok)
	}
	if _, ok := loadedMain(e, cat, l[:2]); ok {
		t.Fatal("only the pinned helper is loaded: no main model")
	}
	// both unpinned: the helper of the other one is not the main model, whatever the order
	cat[0].Helpers = &config.HelperSet{Main: "h"}
	for _, l := range [][]loadedModel{{{Name: "user.big"}, {Name: "h"}}, {{Name: "h"}, {Name: "user.big"}}} {
		if m, _ := loadedMain(e, cat, l); m.ID != "big" {
			t.Fatalf("main with an unpinned helper (%v): %v", l, m.ID)
		}
	}
	// two catalog entries for one Lemonade model: the one with helpers
	dup := cat[0]
	dup.ID, dup.Helpers = "big-copy", nil
	if m, _ := loadedMain(e, []config.Model{dup, cat[0], cat[1]}, []loadedModel{{Name: "user.big"}}); m.ID != "big" {
		t.Fatalf("duplicate entry: %v", m.ID)
	}
}

func TestMainFile(t *testing.T) {
	menuEnv(t, false)
	record("m", "system", []string{"/x/m/mmproj-F16.gguf", "/x/m/M-00002-of-00002.gguf", "/x/m/M-00001-of-00002.gguf", "/x/m/README.txt"})
	if f := MainFile(config.Model{ID: "m"}); f != "/x/m/M-00001-of-00002.gguf" {
		t.Fatalf("main file: %q", f)
	}
}

// user.Default sends everything to the default model; without vision, images go to its vision helper.
func TestDefaultRouterPolicy(t *testing.T) {
	p := defaultRouterPolicy("user.a", "")
	rt := p["routing"].(map[string]any)
	if p["model_name"] != DefaultRouter || rt["default_model"] != "user.a" || len(p["components"].([]string)) != 1 {
		t.Fatalf("policy %+v", p)
	}
	if helperRouterPolicy("user.h", "")["model_name"] != HelperRouter { // the copy must not change the helper's policy
		t.Fatal("helper policy changed")
	}
	v := defaultRouterPolicy("user.a", "user.v")
	r := v["routing"].(map[string]any)["rules"].([]any)[0].(map[string]any)
	if r["route_to"] != "user.v" || r["match"].(map[string]any)["has_images"] != true {
		t.Fatalf("vision rule %+v", r)
	}
}

func TestHelperRouterImages(t *testing.T) {
	p := helperRouterPolicy("user.lfm", "user.4b")
	r := p["routing"].(map[string]any)
	rules := r["rules"].([]any)
	if len(rules) != 2 || rules[0].(map[string]any)["route_to"] != "user.4b" || rules[1].(map[string]any)["route_to"] != "user.lfm" {
		t.Fatalf("rules %v", rules)
	}
	if c := p["components"].([]string); len(c) != 2 {
		t.Fatalf("components %v", c)
	}
	if rs := helperRouterPolicy("user.4b", "user.4b")["routing"].(map[string]any)["rules"].([]any); len(rs) != 1 {
		t.Fatalf("self image rule: %v", rs)
	}
}
