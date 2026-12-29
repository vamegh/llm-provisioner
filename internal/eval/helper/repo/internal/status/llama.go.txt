package status

import (
	"encoding/json"
	"strconv"
	"strings"
)

// slot is one entry of llama-server's GET /slots.
type slot struct {
	ID         int  `json:"id"`
	NCtx       int  `json:"n_ctx"`
	Processing bool `json:"is_processing"`
	Task       int  `json:"id_task"`
	NPrompt    int  `json:"n_prompt_tokens"`           // the whole prompt of the request
	NProcessed int  `json:"n_prompt_tokens_processed"` // prompt tokens computed so far (not from the cache)
	NCache     int  `json:"n_prompt_tokens_cache"`     // prompt tokens reused from the cache
	Next       []struct {
		NDecoded int `json:"n_decoded"` // tokens written so far
	} `json:"next_token"`
	Speculative bool        `json:"speculative"` // speculative decoding is on for this slot's request
	Params      *slotParams `json:"params"`      // the sampling of the request in force (nil in old builds)
}

// slotParams is the part of a slot's (or /props' default) sampling settings the view shows.
type slotParams struct {
	Temp      float64 `json:"temperature"`
	TopP      float64 `json:"top_p"`
	TopK      int     `json:"top_k"`
	MinP      float64 `json:"min_p"`
	Repeat    float64 `json:"repeat_penalty"`
	MaxTokens int     `json:"max_tokens"` // -1 = no limit
	NPredict  int     `json:"n_predict"`
	SpecTypes string  `json:"speculative.types"`
}

// props is the part of llama-server's GET /props the view uses. It is read once per process: it holds the chat
// template and does not change while the model is loaded.
type props struct {
	Slots      int    `json:"total_slots"`
	Path       string `json:"model_path"`
	Build      string `json:"build_info"`
	Modalities struct {
		Vision bool `json:"vision"`
	} `json:"modalities"`
	Defaults struct {
		Params *slotParams `json:"params"`
	} `json:"default_generation_settings"`
}

func parseProps(b []byte) (*props, error) {
	var p props
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// specTypes is what /props says the speculative decoding is ("" = not published).
func (p *props) specTypes() string {
	if p == nil || p.Defaults.Params == nil {
		return ""
	}
	return p.Defaults.Params.SpecTypes
}

func parseSlots(b []byte) ([]slot, error) {
	var s []slot
	err := json.Unmarshal(b, &s)
	return s, err
}

func (s slot) decoded() int {
	if len(s.Next) == 0 {
		return 0
	}
	return s.Next[0].NDecoded
}

// phase is what the slot is doing: idle, reading the prompt (nothing written yet) or writing the answer.
func (s slot) phase() string {
	switch {
	case !s.Processing:
		return "idle"
	case s.decoded() == 0:
		return "prompt"
	}
	return "gen"
}

// used is the context the slot's request fills now: the prompt plus what was written. Newer llama-server builds
// count the written tokens in n_prompt_tokens already (it grows while writing), older ones do not; the larger of
// the two readings is right for both.
func (s slot) used() int { return max(s.NPrompt, s.NCache+s.NProcessed+s.decoded()) }

// promptLen is the prompt of the request without what was written.
func (s slot) promptLen() int { return s.NCache + s.NProcessed }

// parseMetrics reads llama-server's Prometheus text (GET /metrics) into name -> value. Labelled series
// (per draft position) are left out: the view only shows the totals.
func parseMetrics(s string) map[string]float64 {
	m := map[string]float64{}
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Fields(l)
		if len(f) < 2 || strings.Contains(f[0], "{") {
			continue
		}
		if v, err := strconv.ParseFloat(f[1], 64); err == nil {
			m[strings.TrimPrefix(f[0], "llamacpp:")] = v
		}
	}
	return m
}

// parsePerPos reads spec_decode_num_accepted_tokens_per_pos_total{position="N"}: accepted draft tokens per draft
// position, the series parseMetrics leaves out.
func parsePerPos(s string) map[int]float64 {
	m := map[int]float64{}
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "llamacpp:"))
		rest, ok := strings.CutPrefix(l, "spec_decode_num_accepted_tokens_per_pos_total{")
		if !ok {
			continue
		}
		labels, val, ok := strings.Cut(rest, "}")
		if !ok {
			continue
		}
		pos := -1
		for _, kv := range strings.Split(labels, ",") {
			k, v, _ := strings.Cut(kv, "=")
			if strings.TrimSpace(k) == "position" {
				if n, err := strconv.Atoi(strings.Trim(strings.TrimSpace(v), `"`)); err == nil {
					pos = n
				}
			}
		}
		f := strings.Fields(val)
		if pos < 0 || len(f) == 0 {
			continue
		}
		if v, err := strconv.ParseFloat(f[0], 64); err == nil {
			m[pos] = v
		}
	}
	return m
}
