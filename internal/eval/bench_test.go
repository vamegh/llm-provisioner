package eval

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/hw"
	"llm-provisioner/internal/sys"
)

// A llama.cpp stream: the role chunk, text chunks, then usage and timings; timings win over the times measured here.
func TestStreamStatsTimings(t *testing.T) {
	var s streamStats
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	s.add(`data: {"choices":[{"delta":{"role":"assistant","content":null}}]}`, ms(5))
	s.add(`data: {"choices":[{"delta":{"content":"one"}}]}`, ms(4000))
	s.add(`data: {"choices":[{"delta":{"content":", two"}}]}`, ms(4100))
	s.add(`data: {"choices":[],"usage":{"prompt_tokens":4100,"completion_tokens":128},"timings":{"prompt_n":4100,"prompt_ms":3900,"predicted_n":128,"predicted_ms":5000}}`, ms(9000))
	s.add("data: [DONE]", ms(9001))
	if s.first != ms(4000) || s.chunks != 2 || s.genN != 128 {
		t.Fatalf("%+v", s)
	}
	if pp := s.promptSpeed(); pp < 1051 || pp > 1052 {
		t.Fatalf("prompt speed %v", pp)
	}
	if tg := s.writeSpeed(); tg != 25.6 {
		t.Fatalf("writing speed %v", tg)
	}
}

// Without timings (other engines) the speeds come from usage and the arrival times.
func TestStreamStatsNoTimings(t *testing.T) {
	var s streamStats
	s.add(`data: {"choices":[{"delta":{"reasoning_content":"x"}}]}`, 2*time.Second)
	s.add(`data: {"choices":[{"delta":{"content":"y"}}]}`, 7*time.Second)
	s.add(`data: {"choices":[],"usage":{"prompt_tokens":4000,"completion_tokens":11}}`, 7*time.Second)
	s.add(": keep-alive", 8*time.Second)
	if pp := s.promptSpeed(); pp != 2000 {
		t.Fatalf("prompt speed %v", pp)
	}
	if tg := s.writeSpeed(); tg != 2 {
		t.Fatalf("writing speed %v", tg)
	}
	var n streamStats
	if n.promptSpeed() != 0 || n.writeSpeed() != 0 {
		t.Fatal("an empty answer has speeds")
	}
}

// The prompts are the same every time, about the asked size in words, and two seeds share no prefix.
func TestBenchPrompt(t *testing.T) {
	a, b := benchPrompt(4096, 1), benchPrompt(4096, 1)
	if a != b {
		t.Fatal("not deterministic")
	}
	if n := len(strings.Fields(a)); n < 4000 || n > 4200 {
		t.Fatalf("%d words", n)
	}
	if c := benchPrompt(32768, 2); c[:12] == a[:12] {
		t.Fatalf("same start: %q", c[:20])
	}
	body := benchBody("user.x@gufo", a)
	if body["stream"] != true || body["max_tokens"] != benchGen || body["enable_thinking"] != false || body["temperature"] != 0 {
		t.Fatalf("body %v", body)
	}
}

// ROCm and Vulkan keep their fields (comparable with llama-bench results); engines are listed apart.
func TestBenchPut(t *testing.T) {
	var b config.BenchResult
	put(&b, "rocm", false, variantResult{pp: 600, tg: 30, cached: 0.2, long: 400}, "")
	put(&b, "vulkan", false, variantResult{pp: 500, tg: 25}, "")
	put(&b, "gufo", true, variantResult{pp: 900, tg: 40}, "x")
	if b.ROCmPP != 600 || b.ROCmPP32k != 400 || b.VulkanTG != 25 || len(b.Engines) != 1 || b.Engines[0].Engine != "gufo" {
		t.Fatalf("%+v", b)
	}
	if b.PickFastest() != "rocm" || !measured(b) || measured(config.BenchResult{}) {
		t.Fatalf("fastest %s", b.PickFastest())
	}
	if !longFits(0) || !longFits(40960) || longFits(32768) {
		t.Fatal("longFits")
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

// An engine row is measured as itself: one variant, its own Lemonade name, the iGPU context; no ROCm / Vulkan.
func TestBenchVariantsRow(t *testing.T) {
	sys.StatePath = filepath.Join(t.TempDir(), "state.json")
	o := config.Defaults()
	h := hw.New(o)
	h.GTT = 120
	e := &env.Env{O: o, HW: h}
	base := config.Model{ID: "b", Type: "chat", Source: "ggml-org/Qwen4-35B-A3B-GGUF:Q8_0", RAMGiB: 52, KVGiBPer100k: 1.91, NativeCtx: 1 << 20,
		Options: config.ModelOptions{Ctx: 32768}, ContextSize: 1 << 20}
	vs, dev, why := benchVariants(e, config.NewRow(base, "gufo"))
	if len(vs) != 1 || vs[0].key != "gufo" || vs[0].load["model_name"] != "user.gufo@b" || vs[0].ctx == 0 || vs[0].load["llamacpp_backend"] != nil || dev != "" || why != "" {
		t.Fatalf("%+v %q %q", vs, dev, why)
	}
}

// A pulled Loom model is loaded without ctx_size (its package fixes the context; the 32k prompt is tried), a
// Strata one with the iGPU context.
func TestBenchVariantsLoomStrata(t *testing.T) {
	sys.StatePath = filepath.Join(t.TempDir(), "state.json")
	o := config.Defaults()
	h := hw.New(o)
	h.GTT = 120
	e := &env.Env{O: o, HW: h}
	loom := config.Model{ID: "lemonade-qwen3.5-4b-loom", Type: "chat", Pull: "Qwen3.5-4B-Loom", Recipe: "loom", RAMGiB: 8, Options: config.ModelOptions{Ctx: 65536}}
	vs, _, _ := benchVariants(e, loom)
	if len(vs) != 1 || vs[0].key != "loom" || vs[0].load["model_name"] != "Qwen3.5-4B-Loom" || vs[0].load["ctx_size"] != nil || vs[0].ctx != 0 || !longFits(vs[0].ctx) {
		t.Fatalf("loom: %+v", vs)
	}
	strata := config.Model{ID: "lemonade-qwen3.6-35b-a3b-strata", Type: "chat", Pull: "Qwen3.6-35B-A3B-Strata", Recipe: "strata", RAMGiB: 34, Options: config.ModelOptions{Ctx: 65536}}
	vs, _, _ = benchVariants(e, strata)
	if len(vs) != 1 || vs[0].key != "strata" || vs[0].ctx == 0 || vs[0].load["ctx_size"] != vs[0].ctx {
		t.Fatalf("strata: %+v", vs)
	}
}

// An answer without usage or timings (a backend that ignores include_usage): the prompt speed uses the prompt's
// built size, the writing speed the text chunks.
func TestStreamStatsNoUsage(t *testing.T) {
	s := streamStats{nominalN: 4096}
	s.add(`data: {"choices":[{"delta":{"content":"one"}}]}`, 2*time.Second)
	s.add(`data: {"choices":[{"delta":{"content":", two"}}]}`, 3*time.Second)
	s.add(`data: {"choices":[{"delta":{"content":", three"}}]}`, 4*time.Second)
	if s.counted() || s.promptSpeed() != 2048 || s.writeSpeed() != 1 {
		t.Fatalf("%v %v %v", s.counted(), s.promptSpeed(), s.writeSpeed())
	}
	s.add(`data: {"choices":[],"usage":{"prompt_tokens":4000,"completion_tokens":3}}`, 4*time.Second)
	if !s.counted() || s.promptSpeed() != 2000 {
		t.Fatalf("usage ignored: %v", s.promptSpeed())
	}
}
