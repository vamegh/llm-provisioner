package models

// Memory at a context size and the choice of GPUs. A catalog entry's ram_gib is the memory
// at its recommended context (options.ctx); kv_gib_per_100k says how much each further 100,000 tokens of context
// add. With that value the tool knows the largest context per GPU set and picks the smallest set that fits.
// Without it (0 = unknown) the model keeps its fixed ram_gib and its static dgpu options.

import (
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
	setBoth  = "both"   // both GPUs, layer split
	setNever = "toobig" // more than even the best set holds
)

// pickSet chooses the smallest GPU set that holds the model at o.Ctx and sets the device (and, for two GPUs, the
// Vulkan backend: ROCm has no support for the external GPU here). Only for models with kv_gib_per_100k.
func pickSet(e *env.Env, m config.Model, o config.ModelOptions) (config.ModelOptions, string) {
	o.Device = strings.Split(o.Device, ",")[0]
	need := memAt(m, o.Ctx)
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
	if kvKnown(m) {
		need, limit = int(memAt(m, minCtx)+0.999), bestLimit(e)-headroomGiB
	}
	return need, limit, need <= limit
}
