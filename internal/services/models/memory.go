package models

// Memory at a context size and the choice of GPUs. A catalog entry's ram_gib is the memory
// at its recommended context (options.ctx); kv_gib_per_100k says how much each further 100,000 tokens of context
// add. With that value the tool knows the largest context per GPU set and picks the smallest set that fits.
// Without it (0 = unknown) the model keeps its fixed ram_gib and its static dgpu options.

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
)

// headroomGiB is kept free below each GPU memory limit.
const headroomGiB = 2

// minCtx is the context used to ask "does this model fit at all".
const minCtx = 4096

func kvKnown(m config.Model) bool { return m.KVGiBPer100k > 0 }

// memAt is the memory in GiB the model needs at a context size.
func memAt(m config.Model, ctx int) float64 {
	if !kvKnown(m) {
		return float64(m.RAMGiB)
	}
	return float64(m.RAMGiB) + m.KVGiBPer100k*float64(ctx-m.Options.Ctx)/100000
}

// limitOne is the GPU memory the iGPU alone can use (GiB).
func limitOne(e *env.Env) int { return e.HW.GTT }

// limitBoth is the memory of the iGPU plus the external GPU (its VRAM minus 1 GiB); ok is false without one.
func limitBoth(e *env.Env) (int, bool) {
	if !e.HW.HaveDGPU || len(e.HW.DGPUs) == 0 || e.HW.DGPUs[0].VRAMGiB <= 0 {
		return 0, false
	}
	return e.HW.GTT + int(e.HW.DGPUs[0].VRAMGiB) - 1, true
}

// bestLimit is the most memory the machine offers a model.
func bestLimit(e *env.Env) int {
	if b, ok := limitBoth(e); ok {
		return b
	}
	return limitOne(e)
}

// maxCtx is the largest context that fits in limit GiB (0 = does not fit, or unknown). It is rounded down to a
// multiple of 1024 and capped at the model's native context.
func maxCtx(m config.Model, limit int) int {
	if !kvKnown(m) {
		return 0
	}
	room := float64(limit-headroomGiB) - memAt(m, 0)
	if room < 0 {
		return 0
	}
	c := int(room / m.KVGiBPer100k * 100000)
	if m.NativeCtx > 0 && c > m.NativeCtx {
		c = m.NativeCtx
	}
	return c / 1024 * 1024
}

// Where a model runs at a given context.
const (
	setOne   = "one"    // the iGPU alone
	setEGPU  = "egpu"   // the external GPU (a model set there)
	setBoth  = "both"   // both GPUs, layer split
	setNever = "toobig" // more than even the best set holds
)

// pickSet chooses the smallest GPU set that holds the model at o.Ctx and sets the device (and, for two GPUs, the
// Vulkan backend: ROCm has no support for the external GPU here). Only for models with kv_gib_per_100k.
func pickSet(e *env.Env, m config.Model, o config.ModelOptions) (config.ModelOptions, string) {
	o.Device = strings.Split(o.Device, ",")[0]
	need := memAt(m, o.TotalCtx())
	if need <= float64(limitOne(e)-headroomGiB) {
		return o, setOne
	}
	b, ok := limitBoth(e)
	if !ok {
		return o, setNever
	}
	o.Backend, o.Device = "vulkan", "Vulkan0,Vulkan1"
	if need <= float64(b-headroomGiB) {
		return o, setBoth
	}
	return o, setNever
}

// selectable: the model can run on this machine at some context (it is not too big for the best GPU set).
// It returns the memory needed and the limit used.
func selectable(e *env.Env, m config.Model) (need, limit int, ok bool) {
	need, limit = m.RAMGiB, e.HW.GTT
	if kvKnown(m) && engineOnly(m) { // the container engines run on the iGPU only
		need, limit = int(memAt(m, minCtx)+0.999), limitOne(e)-headroomGiB
	} else if kvKnown(m) {
		need, limit = int(memAt(m, minCtx)+0.999), bestLimit(e)-headroomGiB
	}
	return need, limit, need <= limit
}

// ---- KV cache estimate from the GGUF header -------------------------------------------------------------

const (
	kvMissingNote   = "ram_gib is the file size plus 4 GiB (no KV figure yet: kv_gib_per_100k is missing)."
	kvEstimatedNote = "ram_gib is the file size plus 4 GiB; kv_gib_per_100k is estimated from the GGUF header."
)

// kvSuffixes are the <arch>.* keys the KV estimate reads.
var kvSuffixes = []string{".block_count", ".nextn_predict_layers", ".embedding_length", ".attention.head_count",
	".attention.head_count_kv", ".attention.key_length", ".attention.value_length", ".attention.kv_lora_rank",
	".rope.dimension_count", ".full_attention_interval", ".attention.recurrent_layers", ".attention.sliding_window",
	".attention.sliding_window_pattern", ".attention.indexer.head_count", ".attention.compress_ratios"}

func kvKey(k string) bool {
	for _, s := range kvSuffixes {
		if strings.HasSuffix(k, s) {
			return true
		}
	}
	return false
}

// kvPlainCache are architectures with cache keys the estimate does not model (indexer, compress ratios) for which
// llama.cpp keeps a plain cache of the full-attention layers (measured: Qwen4-35B-A3B allocates 20480 MiB at
// 1048576 tokens, the estimate's value).
var kvPlainCache = map[string]bool{"qwen4exp": true}

// kvPer100k estimates the KV cache in GiB per 100,000 tokens of context from a GGUF header (llama.cpp's default
// f16 cache): per full-attention layer, KV heads x (key + value length) x 2 bytes per token, or (kv_lora_rank + rope
// dimensions) x 2 bytes for MLA models. Recurrent layers (recurrent_layers, full_attention_interval) and
// sliding-window layers (sliding_window_pattern; gpt-oss: every other layer) hold no per-token cache; multi-token
// prediction layers (nextn_predict_layers) are not loaded. 0 = unknown: a layout this does not model (an indexer or
// compressed cache, a sliding window without its layer pattern). Checked against measured values: Qwen3.8-27B 6.1,
// Qwen4-35B-A3B 1.9, gemma-4-31B 7.6, gpt-oss-20b 2.3, Mistral-Small-4 2.15.
func kvPer100k(meta map[string]any) float64 {
	arch, _ := meta["general.architecture"].(string)
	if arch == "" {
		return 0
	}
	num := func(k string) float64 { v, _ := meta[arch+"."+k].(float64); return v }
	arr := func(k string) []float64 { v, _ := meta[arch+"."+k].([]float64); return v }
	_, idx := meta[arch+".attention.indexer.head_count"]
	_, cmp := meta[arch+".attention.compress_ratios"]
	if (idx || cmp) && !kvPlainCache[arch] {
		return 0
	}
	layers := int(num("block_count") - num("nextn_predict_layers"))
	if layers <= 0 {
		return 0
	}
	kvHeads, perLayerHeads := num("attention.head_count_kv"), arr("attention.head_count_kv")
	if kvHeads == 0 && perLayerHeads == nil {
		kvHeads = num("attention.head_count")
	}
	kl := num("attention.key_length")
	if kl == 0 && num("attention.head_count") > 0 {
		kl = num("embedding_length") / num("attention.head_count")
	}
	vl := num("attention.value_length")
	if vl == 0 {
		vl = kl
	}
	rec, interval := arr("attention.recurrent_layers"), int(num("full_attention_interval"))
	swa, window := arr("attention.sliding_window_pattern"), num("attention.sliding_window")
	if window > 0 && swa == nil && arch != "gpt-oss" {
		return 0
	}
	lora := num("attention.kv_lora_rank")
	bytes := 0.0
	for i := 0; i < layers; i++ {
		switch {
		case rec != nil && i < len(rec) && rec[i] != 0, rec == nil && interval > 0 && (i+1)%interval != 0:
			continue // recurrent layer
		case swa != nil && i < len(swa) && swa[i] != 0, swa == nil && window > 0 && i%2 == 0:
			continue // sliding window: a fixed small cache
		}
		h := kvHeads
		if perLayerHeads != nil {
			h = 0
			if i < len(perLayerHeads) {
				h = perLayerHeads[i]
			}
		}
		if h == 0 {
			continue
		}
		if lora > 0 {
			bytes += (lora + num("rope.dimension_count")) * 2
		} else {
			bytes += h * (kl + vl) * 2
		}
	}
	if bytes == 0 {
		return 0
	}
	return math.Ceil(bytes*100000/(1<<30)*100) / 100
}

// FillKV estimates kv_gib_per_100k for installed llama.cpp chat models that have none (models added by the update
// check before it read the figure), from the header of their GGUF file on this machine (no download), and saves it
// in the config file. Only as root, not in a dry run.
func FillKV(o *config.Options) {
	if o.DryRun || os.Geteuid() != 0 {
		return
	}
	n := 0
	for i := range o.ModelCatalog {
		m := &o.ModelCatalog[i]
		if m.KVGiBPer100k > 0 || m.Pull != "" || m.IsRow() || (m.Type != "" && m.Type != "chat") {
			continue
		}
		f := MainFile(*m)
		if f == "" {
			continue
		}
		meta, err := localMeta(f)
		if err != nil {
			continue
		}
		if kv := kvPer100k(meta); kv > 0 {
			m.KVGiBPer100k = kv
			m.Notes = strings.Replace(m.Notes, kvMissingNote, kvEstimatedNote, 1)
			fmt.Printf("[info]  %s: kv_gib_per_100k %.2f (estimated from the GGUF header of %s)\n", m.ID, kv, filepath.Base(f))
			n++
		}
	}
	if n > 0 {
		config.SaveQuiet(o)
	}
}
