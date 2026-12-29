package models

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
)

func kvStr(k string, v string) []byte {
	b := binary.LittleEndian.AppendUint64(nil, uint64(len(k)))
	b = append(b, k...)
	b = binary.LittleEndian.AppendUint32(b, 8)
	b = binary.LittleEndian.AppendUint64(b, uint64(len(v)))
	return append(b, v...)
}

func kvNum(k string, t uint32, raw []byte) []byte {
	b := binary.LittleEndian.AppendUint64(nil, uint64(len(k)))
	b = append(b, k...)
	b = binary.LittleEndian.AppendUint32(b, t)
	return append(b, raw...)
}

func TestParseGGUFMeta(t *testing.T) {
	f32 := binary.LittleEndian.AppendUint32(nil, math.Float32bits(0.95))
	u32 := binary.LittleEndian.AppendUint32(nil, 20)
	var kv []byte
	kv = append(kv, kvStr("general.architecture", "qwen4exp")...)
	kv = append(kv, kvNum("general.sampling.top_p", 6, f32)...)
	kv = append(kv, kvNum("general.sampling.top_k", 4, u32)...)
	kv = append(kv, kvNum("qwen4exp.context_length", 4, binary.LittleEndian.AppendUint32(nil, 262144))...)
	kv = append(kv, kvStr("tokenizer.ggml.model", "gpt2")...)
	h := append([]byte("GGUF"), binary.LittleEndian.AppendUint32(nil, 3)...)
	h = binary.LittleEndian.AppendUint64(h, 10) // tensors
	h = binary.LittleEndian.AppendUint64(h, 5)  // keys
	h = append(h, kv...)
	m, err := parseGGUFMeta(h)
	if err != nil {
		t.Fatal(err)
	}
	if m["general.architecture"] != "qwen4exp" || m["qwen4exp.context_length"] != 262144.0 {
		t.Fatalf("meta %v", m)
	}
	s := samplingFromMeta(m)
	if s == nil || *s.TopP != 0.95 || *s.TopK != 20 || s.Temp != nil {
		t.Fatalf("sampling %+v", s)
	}
	if _, err := parseGGUFMeta(h[:len(h)-40]); err == nil {
		t.Error("a cut header was accepted")
	}
	if samplingFromMeta(map[string]any{}) != nil {
		t.Error("sampling from nothing")
	}
}

func TestPickVariant(t *testing.T) {
	files := []hfFile{
		{"file", "M-UD-Q4_K_XL-00001-of-00002.gguf", 30e9}, {"file", "M-UD-Q4_K_XL-00002-of-00002.gguf", 20e9},
		{"file", "M-UD-IQ4_XS.gguf", 40e9}, {"file", "M-BF16.gguf", 90e9}, {"file", "mmproj-BF16.gguf", 1e9},
		{"file", "Q8_0/M-Q8_0-00001-of-00002.gguf", 60e9}, {"file", "README.md", 1},
		{"file", "patch-unsloth/patch-all.gguf", 3e9}, {"file", "dspark/draft.gguf", 9e9},
	}
	g := variants(files)
	if g["UD-Q4_K_XL"] != 50 || g["UD-IQ4_XS"] != 40 || g["BF16"] != 90 || g["Q8_0"] != 60 || len(g) != 4 {
		t.Fatalf("groups %v", g)
	}
	if v, sz, ok := pickVariant(g, 100); !ok || v != "UD-Q4_K_XL" || sz != 50 {
		t.Errorf("fits: %s %v %v", v, sz, ok)
	}
	if v, _, ok := pickVariant(g, 45); !ok || v != "UD-IQ4_XS" {
		t.Errorf("smaller: %s %v", v, ok)
	}
	if _, _, ok := pickVariant(g, 30); ok {
		t.Error("nothing fits in 30 GB")
	}
	if visionFile(files) != "mmproj-BF16.gguf" {
		t.Error("vision file")
	}
}

func TestArchKnown(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "libllama.so"), []byte("xx\x00qwen35moe\x00yy\x00gpt-oss\x00"), 0644)
	for arch, want := range map[string]bool{"qwen35moe": true, "gpt-oss": true, "qwen35": false, "inkling": false} {
		if known, checked := archKnown(d, arch); known != want || !checked {
			t.Errorf("%s: known %v checked %v", arch, known, checked)
		}
	}
	if _, checked := archKnown(t.TempDir(), "qwen35"); checked {
		t.Error("nothing to check, but checked")
	}
}

func TestFamilyOf(t *testing.T) {
	for _, c := range [][3]string{
		{"qwen4exp", "unsloth/Qwen3.8-Flash-Next-GGUF", "Qwen"}, {"deepseek41", "x/y", "DeepSeek"},
		{"hy_v4_flash", "peasantsmith/Hy4-Flash-Maya-GGUF", "Hunyuan"}, {"glm5-next", "peasantsmith/GLM-5.3-Flash-Maya-GGUF", "GLM"},
		{"ernie55", "peasantsmith/ERNIE-5.5-Flash-Preview-Maya-GGUF", "ERNIE"}, {"", "huihui-ai/Huihui-Foo-7B-abliterated-GGUF", "Foo"},
		{"newarch", "someone/Zeta-3-GGUF", "Zeta"},
	} {
		if got := familyOf(c[0], c[1]); got != c[2] {
			t.Errorf("%s %s: %s, want %s", c[0], c[1], got, c[2])
		}
	}
}

// A file whose Hugging Face id changed is downloaded again; an unchanged one is not.
func TestChangedOnHF(t *testing.T) {
	hfOids["o/r"] = map[string]string{"a.gguf": "new", "b.gguf": "same"}
	rec := map[string]string{"o/r/a.gguf": "old", "o/r/b.gguf": "same"}
	if !changedOnHF(rec, dlFile{"o/r", "a.gguf", ""}) || changedOnHF(rec, dlFile{"o/r", "b.gguf", ""}) {
		t.Error("change detection")
	}
	if changedOnHF(map[string]string{}, dlFile{"o/r", "a.gguf", ""}) {
		t.Error("no record counted as a change")
	}
}

func TestNestedBuilds(t *testing.T) {
	files := []hfFile{
		{"file", "unsloth/UD-Q4_K_XL/Q-UD-Q4_K_XL-00001-of-00002.gguf", 24e9}, {"file", "unsloth/UD-Q4_K_XL/Q-UD-Q4_K_XL-00002-of-00002.gguf", 12e9},
		{"file", "unsloth/UD-IQ3_S/Q-UD-IQ3_S-00001-of-00002.gguf", 18e9}, {"file", "unsloth/UD-IQ3_S/Q-UD-IQ3_S-00002-of-00002.gguf", 11e9},
		{"file", "unsloth/mmproj-BF16.gguf", 1e9},
		{"file", "ISTA-DASLab/Q-GSQ-RCO-IQ3_S-00001-of-00002.gguf", 8e9}, {"file", "ISTA-DASLab/Q-GSQ-RCO-IQ3_S-00002-of-00002.gguf", 8e9},
		{"file", "ISTA-DASLab/Q-GSQ-RCO-Q2_K_XL-00001-of-00001.gguf", 14e9},
		{"file", "drafter/draft-Q4_K_M.gguf", 1e9}, {"file", "README.md", 1},
	}
	g := variants(files)
	want := map[string]float64{"unsloth/UD-Q4_K_XL": 36, "unsloth/UD-IQ3_S": 29, "ISTA-DASLab/IQ3_S": 16, "ISTA-DASLab/Q2_K_XL": 14}
	if len(g) != len(want) {
		t.Fatalf("groups %v", g)
	}
	for k, v := range want {
		if g[k] != v {
			t.Errorf("%s = %v, want %v (%v)", k, g[k], v, g)
		}
	}
	if v, _, ok := pickVariant(g, 100); !ok || v != "unsloth/UD-Q4_K_XL" {
		t.Errorf("default %s %v", v, ok)
	}
	if buildOf("ISTA-DASLab/Q-GSQ-RCO-IQ3_S-00002-of-00002.gguf") != "ISTA-DASLab/IQ3_S" {
		t.Error("shard 2")
	}
}

func TestBuildOfSkipsDrafts(t *testing.T) {
	for _, f := range []string{"dflash-NVIDIA-Nemotron-3.5-Bolt-E4B-Q8_0.gguf", "mtp-gemma-4-E4B-it-Q8_0.gguf", "Qwen3-4B-draft-Q8_0.gguf"} {
		if b := buildOf(f); b != "" {
			t.Errorf("%s: build %q, want none (a draft)", f, b)
		}
	}
	if b := buildOf("NVIDIA-Nemotron-3.5-Bolt-E4B-UD-Q4_K_XL.gguf"); b != "UD-Q4_K_XL" {
		t.Errorf("model file: %q", b)
	}
}

// TestNewModelRepoDate: a model the update check adds notes the day its Hugging Face repo last changed.
func TestNewModelRepoDate(t *testing.T) {
	for in, want := range map[string]string{"2026-12-20T08:15:00.000Z": "2026-12-20", "2026-11-03": "2026-11-03", "": "", "soon": ""} {
		if got := repoDate(in); got != want {
			t.Errorf("repoDate(%q) = %q, want %q", in, got, want)
		}
	}
	e := &env.Env{O: config.Defaults()}
	m := newModel(e, "unsloth/Foo-GGUF", "Q4_K_M", "", 10, map[string]any{}, "2026-12-20", "", map[string]bool{})
	if !strings.HasPrefix(m.Notes, "Hugging Face repo updated 2026-12-20. ") {
		t.Errorf("notes: %q", m.Notes)
	}
	m = newModel(e, "unsloth/Bar-GGUF", "Q4_K_M", "", 10, map[string]any{}, "", "", map[string]bool{})
	if strings.Contains(m.Notes, "repo updated") {
		t.Errorf("no date: %q", m.Notes)
	}
}
