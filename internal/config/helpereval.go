package config

import "fmt"

// helperSave is the helper result SaveHelperEval writes (save keeps every other model's helper_eval: as on disk).
var helperSave *HelperEvalResult

// SaveHelperEval writes the llm-provision eval --helper result of one model into the config file (like SaveEval).
func SaveHelperEval(o *Options, id string, r HelperEvalResult) {
	f := Defaults()
	f.ConfigFile, f.DryRun = o.ConfigFile, o.DryRun
	Load(f, f.ConfigFile)
	helperSave = &r
	save(f, id, nil, nil, nil)
	helperSave = nil
	for i := range o.ModelCatalog {
		if o.ModelCatalog[i].ID == id {
			o.ModelCatalog[i].HelperEval = &r
		}
	}
	LoadCatalog(o)
}

// HelperEvalMax is what each group of the helper score can give (the weights; vision only for models with vision).
var HelperEvalMax = struct{ Tools, Explore, Code, JSON, Title, Vision float64 }{20, 30, 15, 10, 5, 20}

// Summary is the one-line helper result.
func (r HelperEvalResult) Summary() string {
	m := HelperEvalMax
	s := fmt.Sprintf("helper score %.0f: tools %.1f/%.0f, explore %.1f/%.0f, code %.1f/%.0f, json %.1f/%.0f, title %.1f/%.0f",
		r.Score, r.Tools, m.Tools, r.Explore, m.Explore, r.Code, m.Code, r.JSON, m.JSON, r.Title, m.Title)
	if r.HasVision {
		s += fmt.Sprintf(", vision %.1f/%.0f", r.Vision, m.Vision)
	} else {
		s += " (no vision: scaled to 100)"
	}
	s += fmt.Sprintf("; %.1f s a short answer", r.Seconds)
	if r.TPS > 0 {
		s += fmt.Sprintf(", %.0f t/s", r.TPS)
	}
	if r.Thinking {
		s += fmt.Sprintf(", thinks (%d characters)", r.ReasoningChars)
	}
	if r.Failed > 0 {
		s += fmt.Sprintf(", %d request(s) failed", r.Failed)
	}
	return s + fmt.Sprintf(" (%s, %d min)", r.Date, r.Minutes)
}
