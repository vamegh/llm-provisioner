package models

// Image and video models. ComfyUI models: this tool downloads their files into ComfyUI's model folders (hf: with
// the folder as dir) and writes their API workflow (a built-in one with the model's files filled in) and the index
// the image MCP server reads. Lemonade's image engines (TheNoise, sd-cpp): pull models like the others.

import (
	"fmt"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/services/comfyui"
)

// comfyFiles are a ComfyUI model's files per ComfyUI folder, as its loaders name them (the repo path below the
// folder), in the order of hf.files.
func comfyFiles(m config.Model) map[string][]string {
	out := map[string][]string{}
	if m.HF == nil {
		return out
	}
	for _, f := range m.HF.Files {
		out[f.Dir] = append(out[f.Dir], f.Include...)
	}
	return out
}

// writeWorkflow writes a ComfyUI model's workflow (api-workflows/<id>.json).
func writeWorkflow(e *env.Env, m config.Model) error {
	w, err := comfyui.Render(m.Workflow, comfyFiles(m))
	if err != nil {
		return fmt.Errorf("workflow: %v", err)
	}
	comfyui.WriteWorkflow(e, m.ID, w)
	return nil
}

// writeMediaIndex writes the index of the installed ComfyUI models for the image MCP server.
func writeMediaIndex(e *env.Env) {
	if !e.O.ComfyUI {
		return
	}
	var l []comfyui.IndexEntry
	for _, m := range e.O.Catalog {
		if !m.Comfy() || !m.Install || recordedDisk(m.ID) == "" {
			continue
		}
		x := comfyui.IndexEntry{ID: m.ID, Type: m.Type, Description: m.Description, GPU: mediaGPU(m)}
		if g := m.Generation; g != nil {
			x.Width, x.Height, x.Steps, x.CFG, x.Frames, x.FPS, x.Negative = g.Width, g.Height, g.Steps, g.CFG, g.Frames, g.FPS, g.Negative
		}
		l = append(l, x)
	}
	comfyui.WriteIndex(e, l)
}

// mediaEngineMissing is why an image model cannot be used on this setup ("" = it can): ComfyUI off, or the
// Lemonade image engine not installed (setup, Optional: engines).
func mediaEngineMissing(e *env.Env, m config.Model) string {
	if m.Comfy() && !e.O.ComfyUI {
		return m.ID + " runs in ComfyUI, which is off: turn it on in sudo llm-provision setup, Optional"
	}
	return ""
}

// bestMedia is a model's fastest bench result: seconds per image or clip, and where (0 = not measured).
func bestMedia(r config.Model) (float64, string) {
	if r.Bench == nil {
		return 0, ""
	}
	best, where := 0.0, ""
	for _, x := range r.Bench.Media {
		if x.Seconds > 0 && (best == 0 || x.Seconds < best) {
			best, where = x.Seconds, x.Where
		}
	}
	return best, where
}

// mediaVRAM is the GPU memory a ComfyUI model needs: the most the bench measured on the external GPU, else its
// catalog estimate (ram_gib).
func mediaVRAM(m config.Model) int {
	if m.Bench != nil {
		for _, x := range m.Bench.Media {
			if x.Where == "egpu" && x.VRAMGiB > 0 {
				return int(x.VRAMGiB + 0.99)
			}
		}
	}
	return m.RAMGiB
}

// Arch is a GGUF file's general.architecture ("" when it cannot be read).
func Arch(file string) string {
	m, err := localMeta(file)
	if err != nil {
		return ""
	}
	a, _ := m["general.architecture"].(string)
	return a
}
