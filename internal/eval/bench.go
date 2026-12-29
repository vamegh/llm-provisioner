package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/services/models"
	"llm-provisioner/internal/sys"
)

// `llm-provision bench`: every backend variant of a model (ROCm and Vulkan; an engine row or a model Lemonade pulls
// as it is) is loaded through Lemonade (its other models are unloaded first) and measured over the
// OpenAI API with streamed chat completions: (a) a config.BenchPrompt-token prompt with benchGen written tokens
// (prompt and writing speed), (b) the same request again (time to the first token with the prompt cached), (c) a
// config.BenchLong-token prompt (prompt speed at long context). llama.cpp's timings are used when the answer has
// them, else the times measured here. The faster of ROCm and Vulkan (least time for config.BenchPrompt prompt +
// config.BenchAnswer generated tokens) becomes the model's backend unless the user chose one.
const benchGen = 128

// benchCtx is the context the bench loads a model with: the long prompt, the answer and room for tokenizers that
// make more tokens of the filler than it has words.
const benchCtx = config.BenchLong + 8192

// benchWait is the longest one load or one request may take (a 32k prompt on a slow engine).
const benchWait = time.Hour

// benchWords are the filler words: common English words, one token each in the usual tokenizers, so the prompt
// has about as many tokens as words.
var benchWords = strings.Fields("the a of to and in is it that was for on are with as at be by this had not but from or have an they which one you were her all she there would their we him been has when who will more no if out so said what up its about into than them can only other new some could time these two may then do first any my now such like our over man me even most made after also did many before must through back years where much your way well down should because each just those people how too little state good very make world still own see men work long get here between both life being under never day same another know while last might us great old year off come since against go came right used take three")

// benchPrompt is a deterministic prompt of about n tokens: filler words in a fixed pseudo-random order (seeded by
// seed, so two prompts share no prefix and one does not reuse the other's cache), then a request for a fixed, long,
// plain answer that needs no reasoning.
func benchPrompt(n int, seed uint32) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Speed test %d. The text below is filler: do not summarise it.\n\n", seed)
	x := seed*2654435761 + 1
	for i := 0; i < n-80; i++ {
		x = x*1664525 + 1013904223
		b.WriteString(benchWords[(x>>8)%uint32(len(benchWords))])
		if i%16 == 15 {
			b.WriteString(".\n")
		} else {
			b.WriteByte(' ')
		}
	}
	b.WriteString("\n\nIgnore the filler above. Write the numbers from one to three hundred in English words, separated by commas, and nothing else.")
	return b.String()
}

// benchBody is the chat request of one bench run: deterministic, thinking off (Lemonade's enable_thinking, which it
// turns into each backend's own control), at most benchGen tokens, streamed with the token counts at the end.
func benchBody(model, prompt string) map[string]any {
	return map[string]any{"model": model, "messages": []any{map[string]any{"role": "user", "content": prompt}},
		"max_tokens": benchGen, "temperature": 0, "stream": true, "stream_options": map[string]any{"include_usage": true},
		"enable_thinking": false}
}

// streamStats are the measurements of one streamed answer.
type streamStats struct {
	first, last       time.Duration // since the request was sent: the first and the last chunk with text
	chunks            int           // chunks with text (a token each, when usage is missing)
	promptN, genN     int           // usage.prompt_tokens, usage.completion_tokens
	tPromptN, tGenN   int           // llama.cpp timings: prompt tokens processed, tokens predicted
	tPromptMS, tGenMS float64
	nominalN          int // the prompt's size in tokens as built (benchPrompt), for answers without token counts
}

// counted: the answer had token counts (usage or llama.cpp timings). Lemonade asks llama.cpp, Gufo and Loom for
// usage itself (chat_context.cpp); other backends, such as Strata's Python server, pass on what they send.
func (s streamStats) counted() bool { return s.promptN > 0 || s.tPromptN > 0 }

// add reads one line of the event stream that arrived at time t since the request.
func (s *streamStats) add(line string, t time.Duration) {
	data, ok := strings.CutPrefix(strings.TrimSpace(line), "data:")
	data = strings.TrimSpace(data)
	if !ok || data == "" || data == "[DONE]" {
		return
	}
	var c struct {
		Choices []struct {
			Delta struct {
				Content   string `json:"content"`
				Reasoning string `json:"reasoning_content"`
			} `json:"delta"`
		} `json:"choices"`
		Usage *struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
		} `json:"usage"`
		Timings *struct {
			PromptN     int     `json:"prompt_n"`
			PromptMS    float64 `json:"prompt_ms"`
			PredictedN  int     `json:"predicted_n"`
			PredictedMS float64 `json:"predicted_ms"`
		} `json:"timings"`
	}
	if json.Unmarshal([]byte(data), &c) != nil {
		return
	}
	for _, ch := range c.Choices {
		if ch.Delta.Content != "" || ch.Delta.Reasoning != "" {
			if s.chunks == 0 {
				s.first = t
			}
			s.last = t
			s.chunks++
		}
	}
	if c.Usage != nil {
		s.promptN, s.genN = c.Usage.Prompt, c.Usage.Completion
	}
	if c.Timings != nil {
		s.tPromptN, s.tPromptMS, s.tGenN, s.tGenMS = c.Timings.PromptN, c.Timings.PromptMS, c.Timings.PredictedN, c.Timings.PredictedMS
	}
}

// promptSpeed is prompt tokens/s: llama.cpp's own timing, else the prompt tokens over the time to the first token
// (without usage: the prompt's built size, about one token per filler word).
func (s streamStats) promptSpeed() float64 {
	if s.tPromptN > 0 && s.tPromptMS > 0 {
		return float64(s.tPromptN) / s.tPromptMS * 1000
	}
	n := s.promptN
	if n == 0 {
		n = s.nominalN
	}
	if n > 0 && s.first > 0 {
		return float64(n) / s.first.Seconds()
	}
	return 0
}

// writeSpeed is generated tokens/s: llama.cpp's own timing, else the tokens after the first over the time they took.
func (s streamStats) writeSpeed() float64 {
	if s.tGenN > 1 && s.tGenMS > 0 {
		return float64(s.tGenN) / s.tGenMS * 1000
	}
	n := s.genN
	if n == 0 {
		n = s.chunks
	}
	if d := (s.last - s.first).Seconds(); n > 1 && d > 0 {
		return float64(n-1) / d
	}
	return 0
}

// streamChat sends one bench request of about n tokens and measures its answer.
func streamChat(e *env.Env, model, prompt string, n int) (streamStats, error) {
	s := streamStats{nominalN: n}
	t0 := time.Now()
	err := lemonade.PostStream(e, "/api/v1/chat/completions", benchBody(model, prompt), benchWait, func(l string) { s.add(l, time.Since(t0)) })
	if err == nil && s.chunks == 0 {
		err = fmt.Errorf("the answer had no text")
	}
	return s, err
}

// variant is one way Lemonade runs a model in the bench.
type variant struct {
	key  string         // rocm | vulkan | an engine name | the recipe of a pulled model
	load map[string]any // the POST /api/v1/load body (options for this load only: not saved)
	ctx  int            // the context it is loaded with (0 = its own, unknown here)
}

// variantResult is what the three runs of a variant measured.
type variantResult struct {
	pp, tg, cached, long float64
	notes                []string
}

// benchVariants are the variants of a model: ROCm and Vulkan on the GPUs BenchDevices chooses, or the model itself
// on its engine: an engine row (the iGPU budget) or a model Lemonade pulled (vLLM, NPU and engine models).
func benchVariants(e *env.Env, m config.Model) (l []variant, device, why string) {
	id := models.LemonadeID(m)
	if m.IsRow() {
		c := models.BenchCtx(e, m, benchCtx, true, false)
		return []variant{{key: m.Engine, ctx: c, load: map[string]any{"model_name": id, "ctx_size": c}}}, "", ""
	}
	if m.Pull != "" {
		v := variant{key: m.Recipe, load: map[string]any{"model_name": id}}
		_, eng := config.EngineOfRecipe(m.Recipe)
		switch {
		case eng && !config.EngineTakesCtx(m.Recipe): // Loom: the package's preset fixes the context (unknown here: 32k tried)
		case eng: // the engines take a context; vLLM and the NPU run as they are
			v.ctx = models.BenchCtx(e, m, benchCtx, true, false)
			v.load["ctx_size"] = v.ctx
		default:
			v.ctx = models.Opts(e, m).Ctx
		}
		return []variant{v}, "", ""
	}
	rdev, vdev, why := models.BenchDevices(e, m)
	both := strings.Contains(vdev, "/")
	for _, b := range []struct{ key, dev string }{{"rocm", rdev}, {"vulkan", vdev}} {
		if b.dev == "" {
			continue
		}
		c := models.BenchCtx(e, m, benchCtx, false, both)
		l = append(l, variant{key: b.key, ctx: c, load: map[string]any{"model_name": id, "llamacpp_backend": b.key,
			"llamacpp_device": strings.ReplaceAll(b.dev, "/", ","), "ctx_size": c}})
	}
	return l, strings.ReplaceAll(vdev, "/", ","), why
}

// longFits: the long prompt and its answer fit a context (0 = unknown: tried).
func longFits(ctx int) bool { return ctx == 0 || ctx >= config.BenchLong+2048 }

// runVariant loads one variant (after unloading every model) and makes the three runs.
func runVariant(e *env.Env, v variant) (variantResult, error) {
	var r variantResult
	name := v.load["model_name"].(string)
	_, _ = lemonade.Post(e, "/api/v1/unload", map[string]any{})
	if out, err := lemonade.PostWait(e, "/api/v1/load", v.load, benchWait); err != nil {
		return r, fmt.Errorf("load failed: %v: %s", err, sys.FirstLines(string(out), 3))
	}
	// warm-up: one small request with another prompt first, so the first measured request
	// does not carry the one-time costs (kernel compile: Loom's first request took 2-5 x longer; graph and buffer
	// set-up) and cannot hit a cached prompt
	if _, err := streamChat(e, name, benchPrompt(256, 9), 256); err != nil {
		r.notes = append(r.notes, "warm-up: "+err.Error())
	}
	short := benchPrompt(config.BenchPrompt, 1)
	a, err := streamChat(e, name, short, config.BenchPrompt)
	if err != nil {
		return r, fmt.Errorf("%d-token prompt: %v", config.BenchPrompt, err)
	}
	r.pp, r.tg = a.promptSpeed(), a.writeSpeed()
	if !a.counted() { // e.g. Strata, if its server ignores include_usage: speeds from the clock and the text chunks
		r.notes = append(r.notes, "no token counts in the answer: prompt speed from the prompt's built size, writing speed from text chunks (low when a chunk holds several drafted tokens)")
	}
	if a.genN > 0 && a.genN < benchGen/2 {
		r.notes = append(r.notes, fmt.Sprintf("only %d tokens written", a.genN))
	}
	if b, err := streamChat(e, name, short, config.BenchPrompt); err != nil {
		r.notes = append(r.notes, "cached prompt: "+err.Error())
	} else {
		r.cached = b.first.Seconds()
	}
	if !longFits(v.ctx) {
		r.notes = append(r.notes, fmt.Sprintf("32k prompt not run: context %d", v.ctx))
		return r, nil
	}
	if c, err := streamChat(e, name, benchPrompt(config.BenchLong, 2), config.BenchLong); err != nil {
		r.notes = append(r.notes, "32k prompt: "+err.Error())
	} else {
		r.long = c.promptSpeed()
	}
	return r, nil
}

// put stores a variant's result in the model's bench result.
func put(b *config.BenchResult, key string, engine bool, r variantResult, notes string) {
	switch {
	case !engine && key == "rocm":
		b.ROCmPP, b.ROCmTG, b.ROCmCached, b.ROCmPP32k = r.pp, r.tg, r.cached, r.long
	case !engine && key == "vulkan":
		b.VulkanPP, b.VulkanTG, b.VulkanCached, b.VulkanPP32k = r.pp, r.tg, r.cached, r.long
	default:
		b.Engines = append(b.Engines, config.EngineBench{Engine: key, PP: r.pp, TG: r.tg, Cached: r.cached, PP32k: r.long, Notes: notes})
	}
}

// measured: the result holds at least one speed.
func measured(b config.BenchResult) bool {
	if b.ROCmTG > 0 || b.VulkanTG > 0 {
		return true
	}
	for _, x := range b.Engines {
		if x.TG > 0 || x.PP > 0 {
			return true
		}
	}
	return false
}

// RunBench is `llm-provision bench [model id ...]`: every installed chat model when no id is given.
func RunBench(e *env.Env, ids []string) {
	if media, rest := splitMedia(e, ids); len(media) > 0 { // image and video models: their own bench (mediabench.go)
		runMediaBench(e, media)
		if len(rest) == 0 {
			return
		}
		ids = rest
	}
	sys.Step("Benchmark through Lemonade's API (ROCm and Vulkan, engine rows on their engine: %d-token prompt, %d written tokens, the prompt cached, a %d-token prompt)", config.BenchPrompt, benchGen, config.BenchLong)
	list := pickModels(e, ids)
	fmt.Printf("  Models: %s\n  Fastest (ROCm or Vulkan, llama.cpp models only) = least time for %d prompt + %d generated tokens.\n", strings.Join(idsOf(list), ", "), config.BenchPrompt, config.BenchAnswer)
	if e.O.DryRun {
		for _, m := range list {
			vs, _, why := benchVariants(e, m)
			for _, v := range vs {
				b, _ := json.Marshal(v.load)
				fmt.Printf("  %-22s %-8s load %s%s\n", m.ID, v.key, b, map[bool]string{true: "", false: " (no 32k prompt: context too small)"}[longFits(v.ctx)])
			}
			if why != "" {
				fmt.Printf("  %-22s %s\n", m.ID, why)
			}
		}
		sys.Dry("write the bench: block of each model in %s; models whose fastest backend changes get new Lemonade options", e.O.ConfigFile)
		return
	}
	sys.NeedRoot("bench")
	if !lemonade.Active() {
		sys.Die("lemond is not running (systemctl start lemond)")
	}
	if p := models.EvalRunning(); p != "" {
		sys.Die("eval, perplexity or bench is already running (%s)", p)
	}
	if models.ApplyRunning() {
		sys.Die("models --apply is running (%s): run bench when it is done", paths.ApplyMark)
	}
	mark := func(i int, m config.Model, step string) { // llm-helper waits while this file names a live process
		_ = os.WriteFile(paths.EvalProgress, []byte(fmt.Sprintf("%d\n%d of %d: %s, bench %s (since %s)\n", os.Getpid(), i+1, len(list), m.ID, step, time.Now().Format("15:04"))), 0644)
		models.WaitHelperIdle() // llm-helper may be loading models right now
	}
	mark(0, list[0], "starting")
	defer os.Remove(paths.EvalProgress)
	var changed []config.Model
	defer func() {
		models.RewriteOptions(e, changed) // restarts lemond and the helper
		if len(changed) == 0 {
			if err := models.PinHelper(e); err != nil { // the unload dropped the pinned helper too
				sys.Warn("helper not pinned again: %v", err)
			}
		}
	}()
	for i, m := range list {
		before := models.Opts(e, m).Backend
		vs, dev, why := benchVariants(e, m)
		sys.Info("[%s] bench: %d variant(s) (Lemonade's models are unloaded first)", m.ID, len(vs))
		t0 := time.Now()
		r := config.BenchResult{Date: time.Now().Format("2006-01-02"), Method: "api", Device: dev, Notes: why}
		for _, v := range vs {
			mark(i, m, v.key)
			engine := m.IsRow() || m.Pull != "" // its one engine (no ROCm / Vulkan choice)
			res, err := runVariant(e, v)
			notes := strings.Join(res.notes, "; ")
			if err != nil {
				sys.Warn("[%s] %s: %v", m.ID, v.key, err)
				notes = strings.TrimPrefix(notes+"; "+err.Error(), "; ")
			}
			if !engine && notes != "" {
				r.Notes = strings.TrimPrefix(r.Notes+"; "+v.key+": "+notes, "; ")
			}
			put(&r, v.key, engine, res, notes)
			if err == nil {
				fmt.Printf("    %-8s prompt %7.1f t/s, writing %6.1f t/s, cached first token %5.2f s, 32k prompt %7.1f t/s\n", v.key, res.pp, res.tg, res.cached, res.long)
			}
		}
		_, _ = lemonade.Post(e, "/api/v1/unload", map[string]any{})
		r.Minutes = int(time.Since(t0).Minutes() + 0.5)
		r.Fastest = r.PickFastest()
		if !measured(r) {
			sys.Warn("[%s] no bench result (not saved)", m.ID)
			continue
		}
		config.SaveBench(e.O, m.ID, r)
		m.Bench = &r
		now := models.Opts(e, m).Backend
		msg := fmt.Sprintf("[%s] measured (%d min)", m.ID, r.Minutes)
		if r.Fastest != "" {
			msg = fmt.Sprintf("[%s] fastest: %s (%d min)", m.ID, r.Fastest, r.Minutes)
		}
		switch {
		case m.Pull != "" || m.IsRow():
		case m.Backend != "":
			msg += "; kept your choice " + m.Backend
		case now != before:
			msg += "; Lemonade switches it from " + before + " to " + now
			changed = append(changed, m)
		}
		sys.OK("%s", msg)
	}
}
