package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"llm-provisioner/internal/sys"
)

// An older file: engines: [gufo] and options.parallel. It loads, and the models become the new ones.
const oldRowsFile = Header + `
engines: [gufo, halogen]
model_catalog:
  - id: ggml-org-qwen4-35b-a3b-q8_0
    description: 'Qwen4-35B-A3B Q8_0'
    install: true
    context_size: 1048576
    source: ggml-org/Qwen4-35B-A3B-GGUF:Q8_0
    size_gb: 37
    ram_gib: 45
    kv_gib_per_100k: 1.9
    engines: [gufo]
    bench:
      date: "2026-12-26"
      method: api
      rocm_tg: 50
      engines:
        - engine: gufo
          tg: 130
        - engine: nathanw
          notes: load failed
      minutes: 9
    options:
      ctx: 65536
  - id: unsloth-qwen35-4b-helper
    install: true
    source: unsloth/Qwen3.5-4B-GGUF:Q4_K_M
    options:
      ctx: 32768
      parallel: 4
`

func TestMigrateRows(t *testing.T) {
	var s Settings
	if err := decodeStrict([]byte(oldRowsFile), &s); err != nil {
		t.Fatal(err)
	}
	msgs := migrateRows(&s)
	if len(msgs) != 3 { // the row, the nathanw result without a row (dropped), the slots
		t.Fatalf("messages %v", msgs)
	}
	if len(s.ModelCatalog) != 3 || s.ModelCatalog[1].ID != "gufo@ggml-org-qwen4-35b-a3b-q8_0" {
		t.Fatalf("catalog %+v", s.ModelCatalog)
	}
	base, row, helper := s.ModelCatalog[0], s.ModelCatalog[1], s.ModelCatalog[2]
	if base.Engines != nil || row.Engine != "gufo" || row.Base != base.ID || !row.Install || row.ContextSize != 1048576 {
		t.Fatalf("row %+v base engines %v", row, base.Engines)
	}
	if len(base.Bench.Engines) != 0 || base.Bench.ROCmTG != 50 || row.Bench == nil || row.Bench.Engines[0].TG != 130 || row.Bench.Date != "2026-12-26" {
		t.Fatalf("bench: base %+v row %+v", base.Bench, row.Bench)
	}
	if helper.Options.Slots != 4 || helper.Options.Parallel != 0 {
		t.Fatalf("helper options %+v", helper.Options)
	}
	if len(migrateRows(&s)) != 0 { // once
		t.Fatal("migrated twice")
	}
}

// The row resolves to its base's files; Own keeps only its own fields; LoadCatalog checks it.
func TestResolveRow(t *testing.T) {
	var s Settings
	_ = decodeStrict([]byte(oldRowsFile), &s)
	o := &Options{Settings: s, ConfigFile: "test"}
	LoadCatalog(o)
	var row Model
	for _, m := range o.Catalog {
		if m.IsRow() {
			row = m
		}
	}
	if row.Source != "ggml-org/Qwen4-35B-A3B-GGUF:Q8_0" || row.SizeGB != 0 || row.RAMGiB != 45 || row.Options.Ctx != 65536 || row.Type != "chat" || row.Bench.ROCmTG != 0 {
		t.Fatalf("resolved %+v", row)
	}
	row.Options.Slots = 2
	own := Own(row)
	if own.Source != "" || own.RAMGiB != 0 || own.Options.Ctx != 0 || own.Options.Slots != 2 || own.ContextSize != 1048576 || own.Description != "" {
		t.Fatalf("own %+v", own)
	}
	n := NewRow(o.Catalog[0], "nathanw")
	if n.ID != "nathanw@ggml-org-qwen4-35b-a3b-q8_0" || !n.Install || n.ContextSize != 1048576 || !strings.Contains(n.Description, "llama.cpp nathanw") {
		t.Fatalf("new row %+v", n)
	}
}

// Load reads an older file the new way (also in a dry run); the next save writes the rows, slots and no engines:.
func TestMigrateFileOnSave(t *testing.T) {
	sys.StatePath = filepath.Join(t.TempDir(), "state.json")
	f := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(f, []byte(oldRowsFile), 0644); err != nil {
		t.Fatal(err)
	}
	o := Defaults()
	o.ConfigFile = f
	Load(o, f)
	LoadCatalog(o)
	if !o.Catalog[1].IsRow() || o.Catalog[1].RAMGiB != 45 { // the builtins come after the file's models
		t.Fatalf("catalog %v", o.Catalog[1])
	}
	Save(o)
	b, _ := os.ReadFile(f)
	var raw struct {
		ModelCatalog []map[string]any `yaml:"model_catalog"`
	}
	if err := yaml.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	txt := string(b)
	if strings.Contains(txt, "    engines: [gufo]") || strings.Contains(txt, "parallel:") || !strings.Contains(txt, "slots: 4") || !strings.Contains(txt, "engines: [gufo, halogen]") {
		t.Fatalf("saved:\n%s", txt)
	}
	var row map[string]any
	for _, m := range raw.ModelCatalog {
		if m["id"] == "gufo@ggml-org-qwen4-35b-a3b-q8_0" {
			row = m
		}
	}
	if row == nil || row["engine"] != "gufo" || row["base"] != "ggml-org-qwen4-35b-a3b-q8_0" || row["source"] != nil || row["install"] != true || row["bench"] == nil {
		t.Fatalf("row in the file %v\n%s", row, txt)
	}
	again := Defaults()
	again.ConfigFile = f
	Load(again, f)
	LoadCatalog(again) // strict: the written row loads
	if r := BenchResults(f)["gufo@ggml-org-qwen4-35b-a3b-q8_0"]; r == nil || r.Engines[0].TG != 130 {
		t.Fatalf("bench of the row %v", r)
	}
}

// The start of a run as root writes the migration into the file once (a dry run does not).
func TestMigrateEngineRowsFile(t *testing.T) {
	dir := t.TempDir()
	sys.StatePath = filepath.Join(dir, "state.json")
	f := filepath.Join(dir, "config.yaml")
	_ = os.WriteFile(f, []byte(oldRowsFile), 0644)
	old := isRoot
	defer func() { isRoot = old }()
	isRoot = func() bool { return true }
	if MigrateEngineRows(f, true) {
		t.Fatal("a dry run wrote the file")
	}
	if !MigrateEngineRows(f, false) || MigrateEngineRows(f, false) {
		t.Fatal("not migrated once")
	}
	b, _ := os.ReadFile(f)
	txt := string(b)
	if !strings.Contains(txt, "- id: gufo@ggml-org-qwen4-35b-a3b-q8_0\n    engine: gufo\n    base: ggml-org-qwen4-35b-a3b-q8_0\n    install: true\n    context_size: 1048576") || strings.Contains(txt, "parallel: 4") || !strings.Contains(txt, "slots: 4") {
		t.Fatalf("file:\n%s", txt)
	}
}

func TestNewRowCopiesHelpers(t *testing.T) {
	base := Model{ID: "b", Source: "o/r:Q", Helpers: &HelperSet{Main: "h", Vision: "v"}}
	r := NewRow(base, "gufo")
	if r.Helpers == nil || r.Helpers.Main != "h" || r.Helpers.Vision != "v" {
		t.Fatalf("helpers %+v", r.Helpers)
	}
	r.Helpers.Main = "x"
	if base.Helpers.Main != "h" {
		t.Fatal("the row shares the base's helper set")
	}
}
