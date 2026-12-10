package eval

import (
	"strings"
	"testing"
)

func TestParseBench(t *testing.T) {
	out := `ggml_vulkan: found 1 device
[
  {"model_type": "x", "n_prompt": 4096, "n_gen": 0, "avg_ts": 612.5},
  {"model_type": "x", "n_prompt": 0, "n_gen": 128, "avg_ts": 26.1}
]`
	pp, tg, ok := ParseBench(out)
	if !ok || pp != 612.5 || tg != 26.1 {
		t.Fatalf("pp %v tg %v ok %v", pp, tg, ok)
	}
	if _, _, ok := ParseBench("error: failed to load"); ok {
		t.Fatal("no JSON parsed as a result")
	}
}

func TestBenchArgs(t *testing.T) {
	if a := strings.Join(benchArgs("-lm mmap -lzm on --temp 1"), " "); a != "-lm mmap -lzm on" {
		t.Fatalf("args %q", a)
	}
}

func TestPerplexityKinds(t *testing.T) {
	if k := PerplexityKinds("winogrande"); len(k) != 1 || k[0] != "winogrande" {
		t.Fatalf("%v", k)
	}
	if k := PerplexityKinds(""); len(k) != 2 {
		t.Fatalf("%v", k)
	}
}
