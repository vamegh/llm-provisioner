package models

// The models menu's ComfyUI GPU switch (key i): ComfyUI moves to the other GPU at once (a restart of comfyui, a
// few seconds), like the setting comfyui_gpu in setup and `llm-provision comfyui gpu`.

import (
	"strings"

	"llm-provisioner/internal/services/comfyui"
)

// comfyGPU is the GPU ComfyUI uses ("external GPU (gfx1201)", "iGPU (gfx1151)"; read once, it reads sysfs).
func (m *menu) comfyGPU() string {
	if m.comfyAt == "" {
		m.comfyAt = comfyui.GPUNow(m.e)
	}
	return m.comfyAt
}

// switchComfyGPU moves ComfyUI to the other GPU and saves comfyui_gpu.
func (m *menu) switchComfyGPU() {
	if !m.e.O.ComfyUI {
		m.msg = "ComfyUI is off: turn it on in sudo llm-provision setup, Optional"
		return
	}
	if !m.e.HW.HaveDGPU {
		m.msg = "ComfyUI runs on the iGPU: there is no external GPU to switch to"
		return
	}
	want := "egpu"
	if strings.HasPrefix(m.comfyGPU(), "external") {
		want = "igpu"
	}
	which, err := comfyui.SwitchGPU(m.e, want)
	if err != nil {
		m.msg = err.Error()
		return
	}
	m.comfyAt = ""
	m.msg = "ComfyUI now runs on " + which + " (restarted; i switches back)"
}
