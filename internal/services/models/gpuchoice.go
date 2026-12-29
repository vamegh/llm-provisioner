package models

// The GPU choice of every model the models menu can run (llm-provision provides the choice; where a model or engine
// cannot use a GPU, the one it can use is selected and the note says why). Tested per engine:
//   - llama.cpp: both GPUs, per model (options.device, the Vulkan / ROCm device names; gpuActs).
//   - ComfyUI: both GPUs, per model by restart on demand: ComfyUI holds one GPU per process, so the image MCP
//     server and the bench move it to the model's GPU (comfyui.UseGPU) before its job.
//   - stable-diffusion.cpp (Lemonade's sd-cpp): both GPUs, per model (sd-cpp_device; its ROCm<n> counts the GPUs in
//     Lemonade's HIP order, not Lemonade's hip_index).
//   - TheNoise: both GPUs, but one build at a time for every TheNoise model: Lemonade installs one build (for the
//     RX 9070 XT when it is connected) and TheNoise has no build with kernels for both GPUs; the iGPU needs
//     TheNoise's gfx1151 build (downloaded here, thenoise.rocm_bin). thenoise_device takes rocm<hip_index>.
//   - Gufo, Loom, Strata and Lemonade's container engines: the iGPU only (limitGPU says why).
// options.device of an image / video model is igpu, egpu or "" (automatic).

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/services/comfyui"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/sys"
)

// mediaGPU is an image / video model's GPU choice (igpu | egpu; "" = automatic).
func mediaGPU(m config.Model) string {
	if d := m.Options.Device; d == "igpu" || d == "egpu" {
		return d
	}
	return ""
}

// limitGPU is the only GPU a model can run on and why ("" = it can use both, or there is no external GPU).
func limitGPU(e *env.Env, m config.Model) (gpu, why string) {
	if !e.HW.HaveDGPU {
		return "", ""
	}
	eng := m.Recipe
	if m.IsRow() {
		eng = m.Engine
	}
	switch eng {
	case "gufo":
		return "igpu", "Gufo has kernels for the iGPU (gfx1151) only, and Lemonade 2026.52 has no device option for it (tested: asked for the RX 9070 XT, it ran on the iGPU)"
	case "loom":
		return "igpu", "Lemonade 2026.52 starts Loom on one GPU for every Loom model (the iGPU, HAL_AMD_GPU_ASSIGNMENT); on the RX 9070 XT the Qwen4 packages have no RDNA4 kernels and the LFM2.5 package's preset needs more than 16 GB. Lemonade #4548 (not released) adds a device choice"
	case "strata":
		return "igpu", "Lemonade lists no Strata model while the RX 9070 XT is connected (it installs Strata's RX 9070 build and sizes the models for 16 GB)"
	case "halogen", "ds4", "rocmfpx", "nathanw", "halobox":
		return "igpu", "Lemonade runs its container engines on the iGPU only"
	case "flm":
		return "npu", "an NPU model"
	}
	if m.Media() && len(e.HW.DGPUs) > 0 && !ranOn(m, "egpu") && float64(m.RAMGiB) > e.HW.DGPUs[0].VRAMGiB {
		return "igpu", fmt.Sprintf("it needs about %d GiB, more than the external GPU's %.0f GiB", m.RAMGiB, e.HW.DGPUs[0].VRAMGiB)
	}
	return "", ""
}

// mediaGPUActs are the GPU choices of an image / video model (BENCH field).
func (m *menu) mediaGPUActs(r *config.Model) []act {
	if !m.e.HW.HaveDGPU {
		return nil
	}
	if g, why := limitGPU(m.e, *r); g != "" {
		if r.Recipe == "thenoise" { // the shared build: say what it does to the others
			why += "; Lemonade runs one TheNoise build, so on automatic every TheNoise model runs on the iGPU while this one is installed (set another TheNoise model to the external GPU and this one cannot run)"
		}
		return []act{{label: stDim.Render("GPU: " + gpuLabel(g) + " only: " + why)}}
	}
	note := map[string]string{
		"comfyui":  "ComfyUI moves to this GPU when the model is asked for (a restart of a few seconds, after the running jobs)",
		"sd-cpp":   "per model (Lemonade's sd-cpp_device)",
		"thenoise": "for EVERY TheNoise model: Lemonade runs one TheNoise build; the iGPU uses TheNoise's gfx1151 build (downloaded on Apply). Automatic: the iGPU while a TheNoise model that fits only there is installed",
	}[r.Recipe]
	ig, eg := m.e.HW.IGPU, &m.e.HW.DGPUs[0]
	set := func(dev string) func() {
		return func() {
			if r.Recipe == "thenoise" { // one build for all of them
				for i := range m.rows {
					if m.rows[i].Recipe == "thenoise" {
						m.rows[i].Options.Device = dev
					}
				}
			}
			r.Options.Device = dev
			m.md = mdNone
			m.msg = r.ID + ": GPU " + sys.OrStr(gpuLabel(dev), "automatic") + " on apply"
		}
	}
	auto := "the external GPU"
	if r.Comfy() {
		auto = "where ComfyUI runs (" + m.comfyGPU() + ")"
	}
	return []act{
		{label: "GPU: automatic", on: mediaGPU(*r) == "", note: auto + "; " + note, do: set("")},
		{label: "GPU: iGPU" + gpuName(ig), on: mediaGPU(*r) == "igpu", note: note, do: set("igpu")},
		{label: "GPU: external GPU" + gpuName(eg), on: mediaGPU(*r) == "egpu", note: note, do: set("egpu")},
	}
}

func gpuLabel(g string) string {
	return map[string]string{"igpu": "iGPU", "egpu": "external GPU", "npu": "NPU"}[g]
}

// ---- Apply: Lemonade's image engines ----------------------------------------------------------------------------

// lemonadeHIP is Lemonade's hip_index of each GPU (igpu, egpu), from its system-info.
func lemonadeHIP(e *env.Env) map[string]int {
	out := map[string]int{}
	b, err := lemonade.Get(e, "/api/v1/system-info")
	if err != nil {
		return out
	}
	var si struct {
		Devices struct {
			AMD []struct {
				Integrated bool `json:"integrated"`
				HIP        *int `json:"hip_index"`
			} `json:"amd_gpu"`
		} `json:"devices"`
	}
	if json.Unmarshal(b, &si) != nil {
		return out
	}
	for _, g := range si.Devices.AMD {
		if g.HIP != nil {
			out[map[bool]string{true: "igpu", false: "egpu"}[g.Integrated]] = *g.HIP
		}
	}
	return out
}

// gpuOrderFile is gpu-order's output (a variable for the tests).
var gpuOrderFile = paths.GPUOrderEnv

// sdcppDevice is sd-cpp_device for a GPU: sd-cpp counts the GPUs in the order Lemonade makes visible
// (HIP_VISIBLE_DEVICES of gpu-order, e.g. 1,0 = the iGPU first), so ROCm<place of the GPU's index in that list>
// (tested: ROCm0 ran on the iGPU, ROCm1 on the RX 9070 XT).
func sdcppDevice(hip map[string]int, gpu string) string {
	n, ok := hip[gpu]
	if !ok {
		return ""
	}
	for _, l := range strings.Split(sys.ReadFile(gpuOrderFile), "\n") {
		v, found := strings.CutPrefix(strings.TrimSpace(l), "HIP_VISIBLE_DEVICES=")
		if !found {
			continue
		}
		for i, x := range strings.Split(v, ",") {
			if strings.TrimSpace(x) == strconv.Itoa(n) {
				return "ROCm" + strconv.Itoa(i)
			}
		}
	}
	return "ROCm" + strconv.Itoa(n)
}

// theNoiseGPU is the GPU of the TheNoise models (Lemonade runs one TheNoise build, so they share it): the choice of
// the first installed one that has one, else the iGPU while an installed one fits only there (Krea 2, LTX 2.5 ran
// out of memory on the 16 GB RX 9070 XT, where automatic had put every TheNoise model), else automatic (the
// external GPU when it is there).
func theNoiseGPU(e *env.Env) string {
	for _, m := range e.O.Catalog {
		if m.Recipe == "thenoise" && m.Install {
			if g := mediaGPU(m); g != "" {
				return comfyui.Resolve(e, g)
			}
		}
	}
	for _, m := range e.O.Catalog {
		if m.Recipe == "thenoise" && m.Install {
			if g, _ := limitGPU(e, m); g == "igpu" {
				return "igpu"
			}
		}
	}
	return comfyui.Resolve(e, "")
}

// LimitGPU is the only GPU a model can run on ("" = both, or no external GPU), for the bench.
func LimitGPU(e *env.Env, m config.Model) string { g, _ := limitGPU(e, m); return g }

// TheNoiseUse points Lemonade at TheNoise's build for gpu (igpu | egpu) and returns the thenoise_device of that GPU,
// for the bench, which runs each TheNoise model on every GPU it fits; models --apply sets the build of theNoiseGPU
// again. Unload the TheNoise models first: a loaded one keeps its build.
func TheNoiseUse(e *env.Env, gpu string) (string, error) {
	bin := "builtin" // Lemonade's own build: the RX 9070 XT's when it is connected
	if gpu == "igpu" {
		b, err := theNoiseBuild(e, "gfx1151")
		if err != nil {
			return "", err
		}
		bin = b
	}
	if err := lemonade.LiveConfigSet(e, "thenoise.rocm_bin="+bin); err != nil {
		return "", fmt.Errorf("thenoise.rocm_bin: %v", err)
	}
	n, ok := lemonadeHIP(e)[gpu]
	if !ok {
		return "", fmt.Errorf("Lemonade's GPU number of the %s is not known", gpu)
	}
	return "rocm" + strconv.Itoa(n), nil
}

// theNoiseRoot is where this tool keeps TheNoise's own builds (one folder per build).
var theNoiseRoot = paths.StateDir + "/thenoise"

// theNoiseBuild makes sure TheNoise's build for a GPU family (gfx1151) of the version Lemonade installed is here and
// returns its executable. TheNoise publishes one tarball per family on its GitHub releases.
func theNoiseBuild(e *env.Env, family string) (string, error) {
	ver := strings.TrimSpace(sys.ReadFile("/var/cache/lemonade/bin/thenoise/rocm/version.txt")) // thenoise-0.20.1-rocm10.3.0
	if !strings.HasPrefix(ver, "thenoise-") {
		return "", fmt.Errorf("Lemonade's TheNoise version is not known (install the thenoise engine: setup, Optional)")
	}
	dir := filepath.Join(theNoiseRoot, ver+"-"+family)
	bin := filepath.Join(dir, "bin", "thenoise")
	if sys.FileExists(bin) {
		return bin, nil
	}
	if e.O.DryRun {
		sys.Dry("download %s-%s-x64.tar.gz into %s", ver, family, dir)
		return bin, nil
	}
	url := fmt.Sprintf("https://github.com/lemonade-sdk/thenoise/releases/download/%s/%s-%s-x64.tar.gz", ver, ver, family)
	tgz := dir + ".tar.gz"
	sys.EnsureDirQuiet(dir, 0755)
	sys.Info("  downloading TheNoise's %s build (%s)", family, url)
	if _, err := sys.Download(url, tgz, nil); err != nil {
		return "", fmt.Errorf("download %s: %v", url, err)
	}
	defer os.Remove(tgz)
	if err := sys.Run("tar", "-xzf", tgz, "-C", dir); err != nil {
		return "", fmt.Errorf("unpack %s: %v", tgz, err)
	}
	_ = sys.Run("chown", "-R", "lemonade:lemonade", dir)
	if !sys.FileExists(bin) {
		return "", fmt.Errorf("%s has no bin/thenoise", tgz)
	}
	return bin, nil
}

// mediaOptions are the Lemonade options of the image engines, worked out while Lemonade runs (modelsWriteOptions
// writes them after Lemonade stops): the TheNoise build (thenoise.rocm_bin, set at once) and device, and each
// sd-cpp model's device.
type mediaOptions struct {
	hip      map[string]int
	theNoise string // thenoise_device for every TheNoise model ("" = leave it to Lemonade)
}

func prepareMediaOptions(e *env.Env) mediaOptions {
	o := mediaOptions{hip: lemonadeHIP(e)}
	has := false
	for _, m := range e.O.Catalog {
		has = has || (m.Recipe == "thenoise" && m.Install)
	}
	if !has || !e.HW.HaveDGPU {
		return o
	}
	gpu := theNoiseGPU(e)
	bin := "builtin" // Lemonade's own build: the RX 9070 XT's when it is connected
	if gpu == "igpu" {
		b, err := theNoiseBuild(e, "gfx1151")
		if err != nil {
			sys.Warn("TheNoise on the iGPU: %v (TheNoise stays on the external GPU)", err)
			gpu = "egpu"
		} else {
			bin = b
		}
	}
	if e.O.DryRun {
		sys.Dry("lemonade config set thenoise.rocm_bin=%s", bin)
	} else if err := lemonade.LiveConfigSet(e, "thenoise.rocm_bin="+bin); err != nil {
		sys.Warn("thenoise.rocm_bin: %v", err)
	}
	if n, ok := o.hip[gpu]; ok {
		o.theNoise = "rocm" + strconv.Itoa(n)
	}
	return o
}

// writeMediaOptions writes one image model's Lemonade options (registry models keep them as builtin.<name>:
// Lemonade moves a bare name there once and then ignores it).
func writeMediaOptions(e *env.Env, mo mediaOptions, m config.Model) {
	key := "builtin." + m.Pull
	switch m.Recipe {
	case "thenoise":
		if mo.theNoise != "" {
			lemonade.RecipeOptionsSet(e, key, map[string]any{"thenoise_device": mo.theNoise})
		}
	case "sd-cpp":
		if g := mediaGPU(m); g != "" && e.HW.HaveDGPU {
			if d := sdcppDevice(mo.hip, g); d != "" {
				lemonade.RecipeOptionsSet(e, key, map[string]any{"sd-cpp_device": d})
			}
		} else {
			lemonade.RecipeOptionsDelete(e, key)
		}
	}
}

// SDCPPDevice is sd-cpp_device for a GPU (igpu | egpu) on this box ("" = not known), for the bench.
func SDCPPDevice(e *env.Env, gpu string) string { return sdcppDevice(lemonadeHIP(e), gpu) }

// TheNoiseGPU is the GPU the TheNoise models are set to (igpu | egpu), for the bench.
func TheNoiseGPU(e *env.Env) string { return theNoiseGPU(e) }

// ranOn: the bench made images (or clips) of the model on that GPU, so it fits there (ComfyUI fills the GPU it has,
// so its measured memory says nothing about the least it needs).
func ranOn(m config.Model, gpu string) bool {
	if m.Bench == nil {
		return false
	}
	for _, x := range m.Bench.Media {
		if x.Where == gpu && x.Seconds > 0 {
			return true
		}
	}
	return false
}
