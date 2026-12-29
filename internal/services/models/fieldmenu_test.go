package models

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"llm-provisioner/internal/config"
)

func TestBenchFastest(t *testing.T) {
	b := config.BenchResult{ROCmPP: 627, ROCmTG: 34.7, VulkanPP: 570, VulkanTG: 32.4}
	if f := b.PickFastest(); f != "rocm" {
		t.Fatalf("fastest %s (rocm %.1f s, vulkan %.1f s)", f, b.Seconds("rocm"), b.Seconds("vulkan"))
	}
	b = config.BenchResult{VulkanPP: 100, VulkanTG: 10}
	if f := b.PickFastest(); f != "vulkan" {
		t.Fatalf("only vulkan measured: %s", f)
	}
	if f := (config.BenchResult{}).PickFastest(); f != "" {
		t.Fatalf("nothing measured: %s", f)
	}
}

// The user's backend wins over the measured one; the GPU number stays.
func TestBackendChoice(t *testing.T) {
	m := config.Model{Bench: &config.BenchResult{Fastest: "rocm"}}
	if b := BackendChoice(m); b != "rocm" {
		t.Fatalf("measured: %s", b)
	}
	m.Backend = "vulkan"
	if b := BackendChoice(m); b != "vulkan" {
		t.Fatalf("chosen: %s", b)
	}
	if d := deviceFor("Vulkan1", "rocm"); d != "ROCm1" {
		t.Fatalf("device: %s", d)
	}
	if d := deviceFor("ROCm0", "vulkan"); d != "Vulkan0" {
		t.Fatalf("device: %s", d)
	}
}

func TestSamplingOverride(t *testing.T) {
	one, z := 1.0, 0
	m := config.Model{Sampling: &config.Sampling{Temp: &one, TopK: &z}}
	var s config.Sampling
	if err := sampSet(&s, "temp", "0.6"); err != nil {
		t.Fatal(err)
	}
	if err := sampSet(&s, "top_p", "2"); err == nil {
		t.Fatal("top_p 2 accepted")
	}
	m.SamplingSet = &s
	if a := m.SamplingInUse().Args(); a != "--temp 0.6 --top-k 0" {
		t.Fatalf("in use: %q", a)
	}
	if *m.Sampling.Temp != 1 {
		t.Fatal("the maker's values changed")
	}
}

// Enter on SAMP opens its menu; a changed value is a pending change and shows in the help with the maker's value.
func TestMenuSamplingField(t *testing.T) {
	m := testMenu(t, false)
	r := m.goTo(t, "unsloth-qwen38-27b")
	m.col = colSamp
	m.Update(key("enter"))
	if m.md != mdAct || len(m.acts) != len(sampParams)+1 {
		t.Fatalf("md %v acts %d msg %q", m.md, len(m.acts), m.msg)
	}
	m.Update(key("enter")) // temperature: the input field
	if m.md != mdInput || m.inputFor != "samp:temp" {
		t.Fatalf("md %v input %q", m.md, m.inputFor)
	}
	m.input.SetValue("0.6")
	m.Update(key("enter"))
	if m.md != mdAct || sampGet(r.SamplingSet, "temp") != "0.6" || !m.pending() {
		t.Fatalf("md %v own %v pending %v msg %q", m.md, r.SamplingSet, m.pending(), m.msg)
	}
	_, text := m.help()
	s := ansi.Strip(text)
	for _, want := range []string{"maker", "yours", "0.6", "Recommended by", "Changed"} {
		if !strings.Contains(s, want) {
			t.Fatalf("help missing %q:\n%s", want, s)
		}
	}
	m.actCur = len(m.acts) - 1 // reset
	m.Update(key("enter"))
	if r.SamplingSet != nil || m.pending() {
		t.Fatalf("reset: %v pending %v", r.SamplingSet, m.pending())
	}
}

// Enter on BENCH offers the run and the backends; choosing one is a pending change.
func TestMenuBenchField(t *testing.T) {
	m := testMenu(t, false)
	r := m.goTo(t, "unsloth-qwen38-27b")
	r.Bench = &config.BenchResult{Date: "2026-12-09", ROCmPP: 335, ROCmTG: 12, VulkanPP: 357, VulkanTG: 12.3, Fastest: "vulkan", Minutes: 3}
	m.orig[r.ID] = *r
	m.col = colSpeed
	if c := m.benchText(*r); c != "12V" {
		t.Fatalf("cell %q", c)
	}
	m.Update(key("enter"))
	if m.md != mdAct || !strings.Contains(m.acts[1].label, "fastest measured (vulkan)") || !m.acts[1].on {
		t.Fatalf("acts %+v", m.acts)
	}
	m.actCur = 2 // ROCm
	m.Update(key("enter"))
	if r.Backend != "rocm" || !m.pending() || m.md != mdNone {
		t.Fatalf("backend %q pending %v", r.Backend, m.pending())
	}
	_, text := m.help()
	if s := ansi.Strip(text); !strings.Contains(s, "Fastest: vulkan") || !strings.Contains(s, "your choice") {
		t.Fatalf("help:\n%s", s)
	}
}

// The quick eval ranks with q and its score is 50 ledger + 50 coding.
func TestQuickEval(t *testing.T) {
	e := config.EvalResult{Mode: config.EvalQuick, LedgerFound: 20, CodingFinal: 26, CodingTotal: 52}
	l, p, c := e.Points()
	if l != 50 || p != 0 || c != 25 {
		t.Fatalf("points %v %v %v", l, p, c)
	}
	r := config.Model{Rank: "3", Eval: &e}
	if evalText(r) != "3q" {
		t.Fatalf("cell %q", evalText(r))
	}
	if !strings.Contains(e.Summary(), "quick eval") {
		t.Fatalf("summary %q", e.Summary())
	}
}

// A quick result shows the ledger out of 50, no plan points and the 3 coding tasks.
func TestQuickEvalDetail(t *testing.T) {
	e := config.EvalResult{Mode: config.EvalQuick, LedgerFound: 18, LedgerWrong: 2, CodingFirst: 49, CodingFinal: 49, CodingTotal: 52, Minutes: 14}
	s := ansi.Strip(evalDetail(e))
	for _, want := range []string{"40.0 / 50", "not part of the quick eval", "49 of 52 test cases of 3 tasks", "47.1 / 50"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "/ 25") {
		t.Fatalf("a quick result has no 25-point parts:\n%s", s)
	}
}

func TestShortGPUName(t *testing.T) {
	for in, want := range map[string]string{
		"Advanced Micro Devices, Inc. [AMD/ATI] Strix Halo [Radeon Graphics / Radeon 8050S Graphics / Radeon 8060S Graphics] (rev c1)": "Radeon 8060S",
		"Advanced Micro Devices, Inc. [AMD/ATI] Navi 48 [RX 9070/9070 XT] (rev c0)":                                                    "RX 9070/9070 XT",
		"Some GPU": "Some GPU",
	} {
		if got := shortGPUName(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}
