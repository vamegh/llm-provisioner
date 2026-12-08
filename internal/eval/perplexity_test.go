package eval

import "testing"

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
	if s := r.Score(); s < 71.3 || s > 71.4 { // 25*16/20 + 25*27/40 + 50*100/145 = 20 + 16.875 + 34.48
		t.Errorf("score %v", s)
	}
	r.ReasoningSkipped, r.PlanSkipped = "context", "context"
	if s := r.Score(); s > 34.5 || s < 34.4 {
		t.Errorf("skipped reasoning: %v", s)
	}
}
