package models

import (
	"strings"
	"testing"

	"llm-provisioner/internal/config"
)

func istaFiles() []hfFile {
	return []hfFile{
		{"file", "Qwen4-35B-A3B-GSQ-RCO-IQ3_XXS-00001-of-00002.gguf", 15_540_000_000},
		{"file", "Qwen4-35B-A3B-GSQ-RCO-Q4_K_S-00001-of-00002.gguf", 20_920_000_000},
		{"file", "mmproj-Qwen4-35B-A3B-BF16.gguf", 900_000_000},
		{"file", "ngram/Qwen4-35B-A3B-ngram-BF16.gguf", 40_960_000_000},
		{"file", "ngram/Qwen4-35B-A3B-ngram-Q8_0.gguf", 21_760_000_000},
		{"file", "Other-Q4_K_M-00001-of-00002.gguf", 10_000_000_000},
		{"file", "Other-Q4_K_M-00002-of-00002.gguf", 10_000_000_000},
	}
}

func TestSplitBuilds(t *testing.T) {
	f := istaFiles()
	g := variants(f)
	for k := range g {
		if strings.Contains(strings.ToLower(k), "ngram") {
			t.Fatalf("an n-gram table listed as a build: %q", k)
		}
	}
	inc := incompleteBuilds(f)
	if len(inc) != 2 || inc["Other-Q4_K_M"] != "" {
		t.Fatalf("incomplete: %v", inc)
	}
	tabs := splitTables(f, g)
	if len(tabs) != 4 {
		t.Fatalf("tables: %+v", tabs)
	}
	var x splitTable
	for _, s := range tabs {
		if strings.HasPrefix(s.label, "IQ3_XXS") && strings.HasSuffix(s.label, "BF16") {
			x = s
		}
	}
	if x.first == "" || int(x.sizeGB) != 56 {
		t.Fatalf("IQ3_XXS + BF16: %+v", x)
	}
	m := splitModel(config.Model{ID: "ista-daslab-qwen4-35b-a3b-gsq-rco-iq3_xxs-n-gram-bf16"}, "ISTA-DASLab/Qwen4-35B-A3B-GSQ-RCO-GGUF", x, "mmproj-Qwen4-35B-A3B-BF16.gguf")
	if m.HF == nil || len(m.HF.Files) != 3 || len(m.HF.Links) != 1 || m.Source != "" {
		t.Fatalf("model %+v", m.HF)
	}
	if l := m.HF.Links[0]; !strings.HasSuffix(l.Link, "IQ3_XXS-00002-of-00002.gguf") || !strings.HasSuffix(l.Target, "ngram/Qwen4-35B-A3B-ngram-BF16.gguf") {
		t.Fatalf("link %+v", l)
	}
	if c := completeVariants(f); len(c) != 1 {
		t.Fatalf("complete variants: %v", c)
	}
}
