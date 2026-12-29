package models

// llm-provision eval --helper: which models are helpers, how one is loaded where it runs as a helper, and how its
// helper score shows in the models menu (the EVAL cell of a helper row, its help, the HELPER candidate list).

import (
	"fmt"
	"strings"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
)

// IsHelperModel: the model is the recommended helper (helper: true), or the main or the agent helper (user.Agent,
// subagent and explore work) some chat model in list chose. A model naming itself is not a helper ("self" does
// the same), and the default agent helper is the main helper, so an empty agent field adds no model.
func IsHelperModel(list []config.Model, m config.Model) bool {
	if m.Helper {
		return true
	}
	for _, c := range list {
		if c.Helpers == nil || c.ID == m.ID {
			continue
		}
		if c.Helpers.Main == m.ID || c.Helpers.Agent == m.ID {
			return true
		}
	}
	return false
}

// HelperLoad is the Lemonade load body of a model as it runs as a helper (helperDevice: the external GPU when
// there is one, its backend kept when llama.cpp's ROCm build drives that GPU, else Vulkan) and the device it names
// ("" = Lemonade's own choice: a model Lemonade pulls, or an engine row).
func HelperLoad(e *env.Env, m config.Model) (map[string]any, string) {
	id := lemonadeID(m)
	if pulled(m) || m.IsRow() {
		return map[string]any{"model_name": id}, ""
	}
	o := helperDevice(e, baseOpts(e, m))
	l := map[string]any{"model_name": id, "llamacpp_backend": o.Backend}
	if o.Device != "" {
		l["llamacpp_device"] = o.Device
	}
	if o.Ctx > 0 {
		l["ctx_size"] = o.Ctx
	}
	return l, o.Device
}

// helperEvalCell is the EVAL cell of a helper row with a helper result (its helper score with an h, e.g. 78h), ""
// for any other row.
func helperEvalCell(rows []config.Model, r config.Model) string {
	if r.HelperEval == nil || !IsHelperModel(rows, r) {
		return ""
	}
	return fmt.Sprintf("%.0fh", r.HelperEval.Score)
}

// helperEvalHelp is the EVAL help of a helper row: what llm-provision eval --helper measured.
func helperEvalHelp(rows []config.Model, r config.Model) string {
	if !IsHelperModel(rows, r) {
		return ""
	}
	var b strings.Builder
	b.WriteString("EVAL of a helper: the number with an h is its helper score (0-100) from " + stVal.Render("llm-provision eval --helper") +
		": the jobs a helper does next to the main model, run where it runs as a helper (the external GPU when there is one). " +
		"Tools 20 (two tool loops on a small repo, 3 runs each), explore 30 (three questions on an embedded copy of this tool's source, " +
		"list_dir / grep / read_file, 3 runs each), code 15 (a firewall code question and an off-by-one bug), JSON 10 (fields from a log), " +
		"title 5 (a 6-word title, a 5-bullet summary), vision 20 (a screenshot and a table; models without vision: the rest scaled to 100). " +
		"Thinking gives no points: a helper should answer at once. The rank below is the chat eval.\n\n")
	h := r.HelperEval
	if h == nil {
		b.WriteString(stDim.Render("No helper result yet: sudo llm-provision eval --helper "+r.ID) + "\n\n")
		return b.String()
	}
	m := config.HelperEvalMax
	fmt.Fprintf(&b, "%s %s (tested %s, %d min%s)\n", hdr("Helper score"), stVal.Render(fmt.Sprintf("%.0f", h.Score)), h.Date, h.Minutes,
		map[bool]string{true: ", on " + h.Device, false: ""}[h.Device != ""])
	fmt.Fprintf(&b, "  tools %.1f/%.0f, explore %.1f/%.0f, code %.1f/%.0f, json %.1f/%.0f, title %.1f/%.0f", h.Tools, m.Tools, h.Explore, m.Explore, h.Code, m.Code, h.JSON, m.JSON, h.Title, m.Title)
	if h.HasVision {
		fmt.Fprintf(&b, ", vision %.1f/%.0f", h.Vision, m.Vision)
	}
	fmt.Fprintf(&b, "\n  %.1f s a short answer", h.Seconds)
	if h.TPS > 0 {
		fmt.Fprintf(&b, ", writes %.0f t/s", h.TPS)
	}
	if h.Thinking {
		b.WriteString(stWarn.Render(fmt.Sprintf(", it thinks (%d characters of reasoning): slower than it needs to be", h.ReasoningChars)))
	} else {
		b.WriteString(", no thinking")
	}
	b.WriteString("\n")
	if h.Failed > 0 {
		b.WriteString(stWarn.Render(fmt.Sprintf("  %d request(s) failed (server errors): the score is too low; run it again.", h.Failed)) + "\n")
	}
	return b.String() + "\n"
}

// helperScoreNote is the HELPER candidate note of a model with a helper result ("" without one).
func helperScoreNote(r config.Model) string {
	if r.HelperEval == nil {
		return ""
	}
	return fmt.Sprintf(", helper score %.0f, %.1f s", r.HelperEval.Score, r.HelperEval.Seconds)
}
