package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Which catalog models an engine may run: the forks any GGUF, Gufo its models, DS4 antirez's, Halogen none.
func TestEngineRuns(t *testing.T) {
	qwen := Model{ID: "q", Source: "unsloth/Qwen4-35B-A3B-GGUF:Q8_0"}
	gemma := Model{ID: "g", Source: "unsloth/gemma-4-31B-it-GGUF:UD-Q4_K_XL"}
	hf := Model{ID: "d", HF: &HFSpec{Files: []HFFile{{Repo: "ISTA-DASLab/DeepSeek-V4.1-Flash-1017-GSQ-RCO-GGUF"}}}}
	for _, c := range []struct {
		m      Model
		engine string
		ok     bool
	}{{qwen, "gufo", true}, {gemma, "gufo", false}, {hf, "gufo", true}, {gemma, "nathanw", true}, {gemma, "halobox", true},
		{gemma, "rocmfpx", true}, {qwen, "halogen", false}, {qwen, "ds4", false}, {Model{Source: "antirez/deepseek-v4-gguf:x.gguf"}, "ds4", true},
		{Model{Pull: "kokoro-v1", Type: "tts"}, "nathanw", false}, {qwen, "nope", false},
		{qwen, "loom", false}, {Model{Source: "unsloth/Qwen3.8-Flash-Next-GGUF:UD-Q4_K_XL"}, "strata", false}} {
		if got := EngineRuns(c.m, c.engine) == ""; got != c.ok {
			t.Errorf("%s on %s: %v (%s)", c.m.ID+c.m.Source, c.engine, got, EngineRuns(c.m, c.engine))
		}
	}
	if RowID("gufo", "unsloth-qwen4-35b") != "gufo@unsloth-qwen4-35b" || OldEngineEntry("unsloth-qwen4-35b", "gufo") != "unsloth-qwen4-35b@gufo" {
		t.Fatal(RowID("gufo", "unsloth-qwen4-35b"))
	}
	if x, ok := EngineOfRecipe("halogen"); !ok || x.Backend != "halogen:rocm" {
		t.Fatalf("%v %v", x, ok)
	}
	if _, ok := EngineOfRecipe("llamacpp"); ok {
		t.Fatal("llamacpp is an engine recipe")
	}
}

// An older config file without engines loads; ticked engines are saved, and unticking the last one is saved too.
func TestEnginesSetting(t *testing.T) {
	f := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(f, []byte("# llm-provision configuration\nport: 13305\nvllm: false\n"), 0644); err != nil {
		t.Fatal(err)
	}
	o := Defaults()
	o.ConfigFile = f
	Load(o, f)
	if len(o.Engines) != 0 {
		t.Fatalf("engines %v", o.Engines)
	}
	o.Engines = []string{"gufo", "halobox"}
	Save(o)
	again := Defaults()
	Load(again, f)
	if strings.Join(again.Engines, ",") != "gufo,halobox" {
		t.Fatalf("saved engines %v", again.Engines)
	}
	again.ConfigFile, again.Engines = f, nil
	Save(again)
	last := Defaults()
	Load(last, f)
	if len(last.Engines) != 0 {
		b, _ := os.ReadFile(f)
		t.Fatalf("unticked engines kept: %v\n%s", last.Engines, b)
	}
	var s Settings
	if err := decodeStrict([]byte("model_catalog:\n  - id: m\n    source: o/r:Q\n    engines: [gufo, nathanw]\n"), &s); err != nil || strings.Join(s.ModelCatalog[0].Engines, ",") != "gufo,nathanw" {
		t.Fatalf("model engines %v %v", err, s.ModelCatalog)
	}
}

// Loom and Strata are engines setup installs (loom:hrx, strata:rocm) whose models are registry entries; only Loom
// takes no ctx_size.
func TestLoomStrataEngines(t *testing.T) {
	for n, backend := range map[string]string{"loom": "loom:hrx", "strata": "strata:rocm"} {
		x, ok := EngineByName(n)
		if !ok || x.Backend != backend || x.Recipe != n {
			t.Fatalf("%s: %v %v", n, x, ok)
		}
		if r, ok := EngineOfRecipe(n); !ok || r.Name != n || !strings.Contains(strings.Join(PullRecipes, ","), n) {
			t.Fatalf("%s is not a pull engine recipe", n)
		}
	}
	if EngineTakesCtx("loom") || !EngineTakesCtx("strata") || !EngineTakesCtx("halogen") {
		t.Fatal("ctx_size: Loom takes none, the others do")
	}
}

// The template's Loom and Strata entries load as engine-only pull models: not installed, 65536 context, and a size
// and memory figure for the iGPU check.
func TestLoomStrataCatalog(t *testing.T) {
	o := Defaults()
	if err := yaml.Unmarshal(templateYAML, &o.Settings); err != nil {
		t.Fatal(err)
	}
	o.ConfigFile = "template.yaml"
	LoadCatalog(o)
	want := map[string]string{
		"lemonade-qwen4-35b-a3b-ud-q4_k_xl-loom": "Qwen4-35B-A3B-UD-Q4_K_XL-Loom", "lemonade-qwen4-35b-a3b-ud-q8_k_xl-loom": "Qwen4-35B-A3B-UD-Q8_K_XL-Loom",
		"lemonade-lfm2.5-24b-a2b-loom": "LFM2.5-24B-A2B-Loom", "lemonade-qwen3.5-4b-loom": "Qwen3.5-4B-Loom",
		"lemonade-qwen3.8-flash-next-unsloth-ud-q4_k_xl-strata": "Qwen3.8-Flash-Next-Unsloth-UD-Q4_K_XL-Strata", "lemonade-qwen3.6-35b-a3b-strata": "Qwen3.6-35B-A3B-Strata",
	}
	for _, m := range o.Catalog {
		pull, ok := want[m.ID]
		if !ok {
			continue
		}
		delete(want, m.ID)
		recipe := strings.ToLower(pull[strings.LastIndex(pull, "-")+1:])
		if m.Pull != pull || m.Recipe != recipe || m.Install || m.Type != "chat" || m.Options.Ctx != 65536 || m.SizeGB == 0 || m.RAMGiB < m.SizeGB*9/10 {
			t.Errorf("%s: %+v", m.ID, m)
		}
	}
	if len(want) > 0 {
		t.Fatalf("missing from the template: %v", want)
	}
}
