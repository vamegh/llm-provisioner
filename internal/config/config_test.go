package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The built-in template must load with every key known.
func TestTemplateLoads(t *testing.T) {
	o := Defaults()
	if err := decodeStrict(templateYAML, &o.Settings); err != nil {
		t.Fatalf("template does not load: %v", err)
	}
}

func TestLoadRejectsUnknownKey(t *testing.T) {
	var s Settings
	if err := decodeStrict([]byte("gtt_gib: \"auto\"\nno_such_key: 1\n"), &s); err == nil {
		t.Fatal("unknown key was accepted")
	}
}

func TestLoadNumberIntoText(t *testing.T) {
	var s Settings
	if err := decodeStrict([]byte("gtt_gib: 112\nport: 8000\n"), &s); err != nil {
		t.Fatal(err)
	}
	if s.GTTGiB != "112" || s.Port != 8000 {
		t.Fatalf("got gtt_gib=%q port=%d", s.GTTGiB, s.Port)
	}
}

// Save keeps the user's comments and only replaces changed values.
func TestSaveKeepsComments(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "config.yaml")
	in := "# llm-provision configuration\n# my own note\nport: 13305 # the API port\n\n# GPU memory\ngtt_gib: \"auto\"\n"
	if err := os.WriteFile(f, []byte(in), 0644); err != nil {
		t.Fatal(err)
	}
	o := Defaults()
	o.ConfigFile = f
	Load(o, f)
	o.Port = 8080
	Save(o)
	b, _ := os.ReadFile(f)
	out := string(b)
	for _, want := range []string{"# my own note", "# the API port", "# GPU memory", "port: 8080", `gtt_gib: "auto"`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if !strings.HasPrefix(out, Header) {
		t.Errorf("header missing")
	}
	baks, _ := filepath.Glob(f + ".bak-llmprov-*")
	if len(baks) != 1 {
		t.Errorf("want 1 backup, got %d", len(baks))
	}
	// unchanged run: no new write, no new backup
	Save(o)
	baks2, _ := filepath.Glob(f + ".bak-llmprov-*")
	if len(baks2) != 1 {
		t.Errorf("second save with no change wrote again (%d backups)", len(baks2))
	}
	// the saved file loads back to the same values
	o2 := Defaults()
	Load(o2, f)
	if o2.Port != 8080 || o2.GTTGiB != "auto" {
		t.Errorf("reload: port=%d gtt=%q", o2.Port, o2.GTTGiB)
	}
}

// A new file is made from the template (with its comments).
func TestSaveCreatesFromTemplate(t *testing.T) {
	f := filepath.Join(t.TempDir(), "config.yaml")
	o := Defaults()
	o.ConfigFile = f
	o.ReserveGB = 42
	Save(o)
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	out := string(b)
	if !strings.Contains(out, "reserve_gb: 42") || !strings.Contains(out, "How it works") {
		t.Errorf("unexpected file:\n%.600s", out)
	}
}

// A changed block value (the model list) is replaced as a block; the next key and its comment stay; a key that is
// not in the file yet is appended.
func TestMergeBlockAndAppend(t *testing.T) {
	in := "# llm-provision configuration\nmodel_catalog:\n  - id: old\n    source: x\n\n# the port\nport: 13305\n"
	var s Settings
	if err := decodeStrict([]byte(in), &s); err != nil {
		t.Fatal(err)
	}
	s.ModelCatalog = []Model{{ID: "new", Source: "y"}}
	s.ReserveGB = 7
	out, err := merged([]byte(in), s)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"id: new", "# the port\nport: 13305", "reserve_gb: 7"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "id: old") {
		t.Errorf("old entry kept:\n%s", out)
	}
	var back Settings
	if err := decodeStrict([]byte(out), &back); err != nil {
		t.Fatalf("result does not load: %v\n%s", err, out)
	}
}

// A new config has the full catalog from the template, with the three default models marked install (the helper is
// unticked: the user ticks it in the menu).
func TestDefaultCatalog(t *testing.T) {
	o := Defaults()
	LoadCatalog(o)
	if len(o.Catalog) < 20 {
		t.Fatalf("catalog has %d models", len(o.Catalog))
	}
	var on []string
	for _, m := range o.Catalog {
		if m.Install {
			on = append(on, m.ID)
		}
	}
	want := "unsloth-flashnext-q4kxl,unsloth-qwen38-27b,huihui-ai-abl-flashnext-q4kxl"
	if strings.Join(on, ",") != want {
		t.Fatalf("install: %v, want %s", on, want)
	}
}

// A change to one model keeps every comment inside model_catalog; only the changed lines are edited.
func TestMergeKeepsCommentsInCatalog(t *testing.T) {
	in := strings.Replace(string(templateYAML), "  - id: unsloth-qwen38-27b\n", "  # my note: keep this one\n  - id: unsloth-qwen38-27b\n", 1)
	in = strings.Replace(in, "    install: false\n", "    install: false # why not\n", 1)
	var s Settings
	if err := decodeStrict([]byte(in), &s); err != nil {
		t.Fatal(err)
	}
	s.ModelCatalog[1].Install = true      // the line with the trailing comment
	s.ModelCatalog[2].ContextSize = 65536 // a new key in an entry
	s.ModelCatalog[2].Disk = "data"       // another new key
	out, err := merged([]byte(in), s)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# my note: keep this one\n  - id: unsloth-qwen38-27b", "install: true # why not", "context_size: 65536", "disk: data"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	if d := strings.Count(out, "\n") - strings.Count(in, "\n"); d != 2 {
		t.Errorf("expected 2 added lines, got %d", d)
	}
	var back Settings
	if err := decodeStrict([]byte(out), &back); err != nil {
		t.Fatal(err)
	}
	if !back.ModelCatalog[1].Install || back.ModelCatalog[2].ContextSize != 65536 || back.ModelCatalog[2].Disk != "data" {
		t.Errorf("values not saved: %+v", back.ModelCatalog[2])
	}
	// going back: the keys that are no longer set are removed, nothing else changes
	back.ModelCatalog[1].Install = false
	back.ModelCatalog[2].ContextSize = 0
	back.ModelCatalog[2].Disk = ""
	out2, err := merged([]byte(out), back)
	if err != nil {
		t.Fatal(err)
	}
	if out2 != in {
		t.Errorf("round trip changed the file")
	}
}

// New entries are added after the last one, entries that are gone are removed, comments stay.
func TestMergeAddAndRemoveEntries(t *testing.T) {
	in := "# llm-provision configuration\nmodel_catalog:\n  # first\n  - id: a\n    source: x/y:A\n    install: true\n  # second\n  - id: b\n    source: x/y:B\n    install: false\n# the port\nport: 13305\n"
	var s Settings
	if err := decodeStrict([]byte(in), &s); err != nil {
		t.Fatal(err)
	}
	s.ModelCatalog[1].Install = true
	s.ModelCatalog = append(s.ModelCatalog, Model{ID: "c", Source: "x/y:C", Install: true})
	out, err := merged([]byte(in), s)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# first\n  - id: a", "# second\n  - id: b", "install: true\n  - id: c", "# the port\nport: 13305"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	var back Settings
	if err := decodeStrict([]byte(out), &back); err != nil || len(back.ModelCatalog) != 3 || !back.ModelCatalog[1].Install {
		t.Fatalf("reload: %v %+v", err, back.ModelCatalog)
	}
	back.ModelCatalog = back.ModelCatalog[1:] // drop a
	out2, err := merged([]byte(out), back)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out2, "id: a") || !strings.Contains(out2, "# second\n  - id: b") || !strings.Contains(out2, "# the port") {
		t.Errorf("remove failed:\n%s", out2)
	}
	if err := decodeStrict([]byte(out2), &back); err != nil {
		t.Fatal(err)
	}
}

// Saving the unchanged defaults leaves the template byte for byte as it is.
func TestTemplateRoundTrip(t *testing.T) {
	out, err := merged(templateYAML, Defaults().Settings)
	if err != nil {
		t.Fatal(err)
	}
	if out != string(templateYAML) {
		t.Error("merging the defaults into the template changed it")
	}
}

// A config file written by an older version gets the new built-in helper and speech models; its other entries stay.
func TestLoadAddsNewBuiltins(t *testing.T) {
	f := filepath.Join(t.TempDir(), "config.yaml")
	in := "port: 13305\nmodel_catalog:\n  - id: mine\n    install: true\n    source: o/r:Q\n"
	if err := os.WriteFile(f, []byte(in), 0644); err != nil {
		t.Fatal(err)
	}
	o := Defaults()
	Load(o, f)
	LoadCatalog(o)
	var ids []string
	for _, m := range o.Catalog {
		ids = append(ids, m.ID)
	}
	if strings.Join(ids, ",") != "mine,unsloth-qwen35-4b-helper,lemonade-qwen36-35b-fp8-vllm,lemonade-qwen36-27b-fp8-vllm,lemonade-gemma4-e4b-npu,"+
		"lemonade-qwen3.8-flash-next-halogen,lemonade-qwen4-35b-a3b-halogen,lemonade-deepseek-v4-flash-iq2xxs-ds4,lemonade-deepseek-v4-flash-hybrid-q2q4-ds4,"+
		"lemonade-deepseek-v4-flash-vision-iq2xxs-ds4,lemonade-deepseek-v4-flash-vision-hybrid-q2q4-ds4,lemonade-glm-5.3-flash-q2-ds4,"+
		"lemonade-qwen3.8-27b-rocmfp4-strix-mtp,lemonade-gemma-4-26b-a4b-it-rocmfp4,lemonade-qwen3.6-35b-a3b-rocmfp4-mtp,"+
		"lemonade-qwen4-35b-a3b-ud-q4_k_xl-loom,lemonade-qwen4-35b-a3b-ud-q8_k_xl-loom,lemonade-lfm2.5-24b-a2b-loom,lemonade-qwen3.5-4b-loom,lemonade-qwen3-coder-30b-a3b-instruct-loom,"+
		"lemonade-qwen3.8-flash-next-unsloth-ud-q4_k_xl-strata,lemonade-qwen3.6-35b-a3b-strata,lemonade-kokoro-v1,lemonade-whisper-large-v3-turbo,"+
		"comfy-org-z-image-turbo,comfy-org-z-image-turbo-int8,comfy-org-z-image-turbo-heretic,comfy-org-flux2-klein-4b,comfy-org-flux2-klein-4b-heretic,comfy-org-wan2.2-ti2v-5b,"+
		"lemonade-z-image-turbo-thenoise,lemonade-flux2-klein-4b-thenoise,lemonade-qwen-image-2.1-turbo-thenoise,lemonade-krea-2-turbo-thenoise,"+
		"lemonade-wan2.2-ti2v-5b-turbo-thenoise,lemonade-ltx-2.5-22b-thenoise,lemonade-z-image-turbo-sdcpp,lemonade-flux2-klein-4b-sdcpp,lemonade-qwen-image-2512-sdcpp" {
		t.Fatalf("catalog: %v", ids)
	}
	for _, m := range o.Catalog[1:] {
		if m.Install {
			t.Fatalf("%s was added ticked", m.ID)
		}
	}
	if o.DSHPort != 3080 || o.DSH {
		t.Fatalf("dsh defaults: %v %d", o.DSH, o.DSHPort)
	}
}

func TestModelHas(t *testing.T) {
	if !(Model{MMProj: "mmproj.gguf"}).Has("vision") || (Model{}).Has("vision") || !(Model{Type: "tts"}).Has("tts") || !(Model{Abilities: []string{"tools"}}).Has("tools") {
		t.Fatal("Has")
	}
	if !(Model{HF: &HFSpec{Expose: []string{"a/mmproj-BF16.gguf"}}}).Has("vision") {
		t.Fatal("vision from hf.expose")
	}
}

// A config written before rollback_history (with keep_builds) still loads, and gets the default history.
func TestKeepBuildsObsolete(t *testing.T) {
	f := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(f, []byte(Header+"\nport: 13305\nkeep_builds: 2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	o := Defaults()
	Load(o, f)
	if o.RollbackHistory != 5 || o.Port != 13305 {
		t.Fatalf("rollback_history %d, port %d", o.RollbackHistory, o.Port)
	}
}

// Slots: the memory counts every slot's context; one slot (or none set) is one.
func TestSlots(t *testing.T) {
	o := ModelOptions{Ctx: 32768, Slots: 4}
	if o.TotalCtx() != 131072 || o.SlotCount() != 4 {
		t.Fatalf("4 slots: %d", o.TotalCtx())
	}
	o.Slots = 0
	if o.TotalCtx() != 32768 || o.SlotCount() != 1 {
		t.Fatalf("no slots set: %d", o.TotalCtx())
	}
}
