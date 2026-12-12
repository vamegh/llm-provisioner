package eval

import (
	"errors"
	"testing"
)

func TestParsePerplexity(t *testing.T) {
	h := "llama_model_loader: loaded meta data\nhellaswag_score : calculating over 400 tasks\n1\t100.00000000%\t[20.6%, 100.0%]\n399\t75.18796992%\n400\t75.25000000%\t[70.8%, 79.2%]\n\nllama_perf_context_print: total time"
	if v, ok := ParseHellaSwag(h); !ok || v != 75.25 {
		t.Errorf("hellaswag: %v %v", v, ok)
	}
	w := "winogrande_score : tasks\nFinal Winogrande score(400 tasks): 71.7500 +/- 2.2539\n"
	if v, ok := ParseWinoGrande(w); !ok || v != 71.75 {
		t.Errorf("winogrande: %v %v", v, ok)
	}
	if _, ok := ParseWinoGrande("nothing"); ok {
		t.Error("score from nothing")
	}
}

func TestScore(t *testing.T) {
	r := Result{ReasoningFound: 18, ReasoningWrong: 2, PlanFound: 30, PlanWrong: 6, CodingFinal: 100, CodingTotal: 145}
	if s := r.Score(); s < 74.3 || s > 74.4 { // 25*16/20 + 25*27/34 + 50*100/145 = 20 + 19.85 + 34.48
		t.Errorf("score %v", s)
	}
	r.ReasoningSkipped, r.PlanSkipped = "context", "context"
	if s := r.Score(); s > 34.5 || s < 34.4 {
		t.Errorf("skipped reasoning: %v", s)
	}
}

// A failed run keeps its first error or assert line, without the temporary build folder.
func TestFailReason(t *testing.T) {
	out := "llama_model_loader: loaded meta data\n" +
		"/var/tmp/llm-provision-llama.cpp-b13209-188862160/llama.cpp/src/models/qwen4exp.cpp:1455: GGML_ASSERT(ubatch->n_seq_id[i] == 1 && \"PLE n-gram embeddings do not support tokens shared by multiple sequences\") failed\n" +
		"#5  0x00007f7cd2d391fe in ggml_abort () from /opt/llama.cpp-b13209/libggml-base.so.1\n"
	got := failReason(out, errors.New("signal: aborted"))
	if got != "src/models/qwen4exp.cpp:1455: GGML_ASSERT(ubatch->n_seq_id[i] == 1 && \"PLE n-gram embeddings do not support tokens shared by multiple sequences\") failed" {
		t.Fatalf("reason %q", got)
	}
	if got := failReason("nothing useful\n", errors.New("exit status 1")); got != "exit status 1" {
		t.Fatalf("fallback %q", got)
	}
}
