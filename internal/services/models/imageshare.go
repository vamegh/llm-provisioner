package models

// Sharing the external GPU between the helpers and ComfyUI: both stay loaded when they fit, otherwise they are
// swapped. llm-helper checks ComfyUI's queue on every poll. When ComfyUI runs on the external GPU, a job is queued,
// and the biggest installed ComfyUI model plus the helpers there do not fit its memory, the helpers are unloaded and
// user.Helper and user.Agent point at the main model; when the queue has been empty for imageIdle, ComfyUI frees
// its models and the helpers load again.

import (
	"fmt"
	"strings"
	"time"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/services/comfyui"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/sys"
)

const imageIdle = 60 * time.Second

type imageShare struct {
	paused bool      // the helpers are unloaded for ComfyUI
	idle   time.Time // when the queue was last seen busy
	ids    []string  // the helpers unloaded
}

// comfyOnEGPU: ComfyUI is on and uses the external GPU.
func (s *imageShare) comfyOnEGPU(e *env.Env) bool {
	if !e.O.ComfyUI || !e.HW.HaveDGPU {
		return false
	}
	return comfyui.CurrentGPU() == "egpu" // where it runs now (a model can move it, see comfyui.UseGPU)
}

// imageNeedGiB is the GPU memory of the biggest installed ComfyUI model (what the bench measured, else the
// catalog's estimate).
func imageNeedGiB(cat []config.Model) int {
	n := 0
	for _, m := range cat {
		if v := mediaVRAM(m); m.Comfy() && m.Install && recordedDisk(m.ID) != "" && v > n {
			n = v
		}
	}
	return n
}

// helpersOnEGPU are the main model's helpers that run on the external GPU (all helpers do when there is one, see
// helperDevice), and their memory.
func helpersOnEGPU(e *env.Env, mm config.Model) (ids []string, gib int) {
	for _, pk := range resolveHelpers(e, e.O.Catalog, mm) {
		if pk.Self || pk.none() || pk.BuiltIn || !pk.Fits || !chatHelper(pk.Role) {
			continue
		}
		id := lemonadeID(pk.Model)
		if !sys.ContainsStr(ids, id) {
			ids, gib = append(ids, id), gib+pk.Model.RAMGiB
		}
	}
	return ids, gib
}

// step runs once per poll. It reports whether the helpers must be applied again (they were given back).
func (s *imageShare) step(e *env.Env, mm config.Model) (reapply bool) {
	if !s.comfyOnEGPU(e) {
		if s.paused { // ComfyUI moved to the iGPU (a model set there): the external GPU is free again
			s.paused, s.ids = false, nil
			fmt.Println("images: ComfyUI left the external GPU; the helpers load again")
			return true
		}
		return false
	}
	busy := comfyui.Busy()
	switch {
	case busy && !s.paused:
		ids, h := helpersOnEGPU(e, mm)
		total := int(e.HW.DGPUs[0].VRAMGiB)
		if len(ids) == 0 || imageNeedGiB(e.O.Catalog)+h <= total { // both fit: nothing to do
			return false
		}
		if err := pointHelper(e, lemonadeID(mm), ""); err != nil { // the vision helper is on the external GPU too: no image rule meanwhile
			fmt.Println("images: " + err.Error())
		}
		if err := pointAgent(e, lemonadeID(mm), ""); err != nil {
			fmt.Println("images: " + err.Error())
		}
		for _, id := range ids {
			_, _ = lemonade.Post(e, "/internal/pin", map[string]any{"model_name": id, "pinned": false})
			_, _ = lemonade.Post(e, "/api/v1/unload", map[string]any{"model_name": id})
		}
		s.paused, s.ids, s.idle = true, ids, time.Now()
		fmt.Printf("images: ComfyUI is busy on the external GPU; helpers %s unloaded, %s and %s -> %s\n", strings.Join(ids, ", "), HelperRouter, AgentRouter, lemonadeID(mm))
	case busy:
		s.idle = time.Now()
	case s.paused && time.Since(s.idle) > imageIdle:
		if err := comfyui.Free(); err != nil {
			fmt.Println("images: ComfyUI free: " + err.Error())
		}
		s.paused, s.ids = false, nil
		fmt.Println("images: ComfyUI idle; the helpers load again")
		return true
	}
	return false
}

// Paused: the helpers are unloaded for ComfyUI (llm-helper leaves them alone meanwhile).
func (s *imageShare) Paused() bool { return s.paused }
