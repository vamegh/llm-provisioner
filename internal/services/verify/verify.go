// Package verify checks the finished system.
package verify

import (
	"fmt"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/kernel"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/services/comfyui"
	"llm-provisioner/internal/services/dsh"
	"llm-provisioner/internal/services/harden"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/services/models"
	"llm-provisioner/internal/services/npu"
	"llm-provisioner/internal/services/vllm"
	"llm-provisioner/internal/sys"
	"os"
	"os/exec"
	"strings"
)

func Run(e *env.Env) bool {
	if os.Geteuid() != 0 {
		sys.Warn("not root: some checks cannot read KFD/ROCm state")
	}
	e.HW.DetectAll()
	sys.Step("Verify")
	v := &sys.Checker{}
	if e.HW.IsStrixHalo {
		v.Pass("Strix Halo detected (%s)", e.HW.CPUModel)
	} else {
		v.Warn("Strix Halo not detected")
	}
	switch e.HW.CWSR {
	case "yes":
		v.Pass("kernel %s exports the CWSR properties (cwsr_size, ctl_stack_size) that ROCm on gfx1151 needs", e.HW.Kernel)
	case "no":
		v.Fail("kernel %s does not export cwsr_size/ctl_stack_size: ROCm can crash on gfx1151. Needs 6.18.4 or newer (or a backport)", e.HW.Kernel)
	default:
		v.Warn("KFD properties not readable (amdgpu not loaded, or not root)")
	}
	if e.HW.DKMS {
		v.Fail("amdgpu-dkms is installed: remove it")
	} else {
		v.Pass("no amdgpu-dkms shadowing the in-kernel driver")
	}
	if m := kernel.CmdlineMissing(e); len(m) == 0 {
		v.Pass("kernel command line has all managed parameters")
	} else {
		v.Fail("running kernel is missing: %s (reboot, or the boot loader was not updated)", strings.Join(m, " "))
	}
	if e.HW.HaveDGPU {
		if sys.ReadTrim("/sys/module/amdgpu/parameters/runpm") == "0" {
			v.Pass("amdgpu runpm = 0")
		} else {
			v.Fail("amdgpu runpm is not 0 (module option missing from the initramfs? rebuild it, then cold boot)")
		}
	}
	want := e.HW.GTT * 262144
	if got := sys.ReadTrim("/sys/module/ttm/parameters/pages_limit"); got == "" {
		v.Warn("ttm pages_limit not readable")
	} else if sys.Atoi(got) == want {
		v.Pass("ttm pages_limit = %s (%d GiB)", got, e.HW.GTT)
	} else {
		v.Fail("ttm pages_limit is %s, expected %d", got, want)
	}
	if e.HW.IGPU != nil {
		if s := sys.ReadTrim("/sys/bus/pci/devices/" + e.HW.IGPU.BDF + "/mem_info_gtt_total"); s != "" {
			gtt := int(int64(atoi64(s)) / (1 << 30))
			if gtt >= e.HW.GTT-1 {
				v.Pass("GPU sees %d GiB of GTT", gtt)
			} else {
				v.Fail("GPU sees only %d GiB of GTT (expected about %d)", gtt, e.HW.GTT)
			}
		}
	}
	if e.HW.UMAKnown {
		if e.HW.UMAGiB <= 2.1 {
			v.Pass("BIOS frame buffer is %.1f GiB", e.HW.UMAGiB)
		} else {
			v.Warn("BIOS frame buffer is %.1f GiB: set UMA/iGPU memory to the minimum, otherwise that RAM is lost to Linux", e.HW.UMAGiB)
		}
	}
	if sys.Have("dpkg") && strings.HasPrefix(sys.Out("dpkg-query", "-W", "-f=${Version}", "firmware-amd-graphics"), "20251125") {
		v.Fail("firmware 20251125 (breaks ROCm on gfx1151)")
	}
	if sys.Have("vulkaninfo") {
		var vk []string
		for _, l := range sys.Lines(sys.Out("vulkaninfo", "--summary")) {
			if i := strings.Index(l, "deviceName"); i >= 0 {
				n := strings.TrimSpace(strings.SplitN(l[i:], "=", 2)[1])
				if !strings.Contains(strings.ToLower(n), "llvmpipe") {
					vk = append(vk, n)
				}
			}
		}
		if len(vk) > 0 {
			v.Pass("Vulkan devices: %s", strings.Join(vk, ", "))
		} else {
			v.Fail("vulkaninfo shows no GPU")
		}
	} else {
		v.Warn("vulkaninfo not installed")
	}
	if e.O.ROCm {
		ri := "/opt/rocm/bin/rocminfo"
		if !sys.FileExists(ri) && sys.Have("rocminfo") {
			ri = "rocminfo"
		}
		if sys.FileExists(ri) || sys.Have(ri) {
			seen := map[string]bool{}
			var g []string
			for _, l := range sys.Lines(sys.Out(ri)) {
				f := strings.Fields(l)
				if len(f) >= 2 && f[0] == "Name:" && strings.HasPrefix(f[1], "gfx") && !seen[f[1]] {
					seen[f[1]] = true
					g = append(g, f[1])
				}
			}
			if len(g) > 0 {
				v.Pass("ROCm agents: %s", strings.Join(g, ","))
			} else {
				v.Warn("rocminfo found no GPU agent (needs root or render group)")
			}
		} else {
			v.Warn("rocminfo not installed")
		}
	}
	if e.HW.HaveDGPU {
		switch s := sys.ReadTrim(paths.GPUOrderEnv); {
		case s == "":
			v.Fail("external GPU present but %s is empty (systemctl status llm-gpu-order)", paths.GPUOrderEnv)
		case !strings.Contains(s, "HIP_VISIBLE_DEVICES="):
			v.Fail("%s has no ROCm order (HIP_VISIBLE_DEVICES): ROCm0 may be the external GPU (sudo systemctl restart llm-gpu-order lemond)", paths.GPUOrderEnv)
		default:
			v.Pass("GPU order for lemond: %s", strings.ReplaceAll(s, "\n", " "))
		}
		if f := comfyui.EnvFile; sys.FileExists(comfyui.Unit) && !strings.Contains(sys.ReadFile(f), "HIP_VISIBLE_DEVICES=") {
			v.Fail("%s has no ROCm GPU choice: ComfyUI sees every GPU (sudo systemctl restart llm-gpu-order comfyui)", f)
		}
	}
	bin := e.LlamaBin
	if bin == "" {
		bin = paths.LlamaLink + "/llama-server"
		if !sys.FileExists(bin) && lemonade.ConfiguredLlamaBin() != "" {
			bin = lemonade.ConfiguredLlamaBin()
			v.Warn("%s missing; Lemonade uses %s (not installed by this tool)", paths.LlamaLink, bin)
		}
	}
	if sys.FileExists(bin) {
		ver := ""
		for _, l := range sys.Lines(sys.OutBoth(bin, "--version")) {
			if strings.Contains(strings.ToLower(l), "version") {
				ver = l
				break
			}
		}
		v.Pass("llama.cpp: %s", sys.OrStr(ver, bin))
		var devs []string
		// as Lemonade sees them: with the GPU order of gpu-order (HIP_VISIBLE_DEVICES, MESA_VK_DEVICE_SELECT), which
		// can number them differently from a plain llama-server run
		cmd := exec.Command(bin, "--list-devices")
		cmd.Env = os.Environ()
		for _, l := range sys.Lines(sys.ReadFile(paths.GPUOrderEnv)) {
			if strings.Contains(l, "=") && !strings.HasPrefix(strings.TrimSpace(l), "#") {
				cmd.Env = append(cmd.Env, strings.TrimSpace(l))
			}
		}
		out, _ := cmd.CombinedOutput()
		for _, l := range sys.Lines(string(out)) {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, "Vulkan") || strings.HasPrefix(t, "ROCm") {
				if len(t) > 70 {
					t = t[:70]
				}
				devs = append(devs, t)
			}
		}
		if len(devs) > 0 {
			v.Pass("llama.cpp devices (Lemonade's GPU order): %s", strings.Join(devs, "; "))
		} else {
			v.Warn("llama-server lists no GPU devices")
		}
	} else {
		v.Fail("llama-server not found at %s", bin)
	}
	if lemonade.Active() {
		v.Pass("lemond is running")
		list, err := lemonade.Models(e)
		if err == nil {
			v.Pass("API answers on port %d", e.O.Port)
		} else {
			v.Fail("API does not answer (%v; key problem? journalctl -u lemond)", err)
		}
		if e.O.Listen == "lan" && lemonade.APIKey() == "" && os.Geteuid() == 0 {
			v.Warn("listening on the LAN without an API key")
		}
		lemonade.VerifyROCm(v)
		if c := sys.ReadFile(paths.LemonadeConfig); c != "" {
			if strings.Contains(c, "llama-server") {
				v.Pass("Lemonade points at llama-server")
			} else {
				v.Warn("Lemonade config has no custom llama-server path")
			}
		}
		n := 0
		for _, m := range list {
			if m.Downloaded {
				n++
			}
		}
		if n > 0 {
			v.Pass("%d model(s) downloaded", n)
		} else {
			v.Warn("no models downloaded yet (llm-provision models)")
		}
	} else {
		v.Fail("lemond is not running")
	}
	if strings.Contains(" "+sys.Out("id", "-nG", "lemonade")+" ", " render ") {
		v.Pass("user lemonade is in the render group")
	} else {
		v.Warn("user lemonade is not in the render group (no GPU access)")
	}
	if sys.Quiet("systemctl", "is-active", "--quiet", "earlyoom") {
		v.Pass("earlyoom is running (opt-in)")
	} else {
		v.Pass("earlyoom not enabled (opt-in: setup, Optional)")
	}
	comfyui.Verify(v)
	dsh.Verify(e, v)
	modelsVerify(e, v)
	npu.Verify(e, v)
	vllm.Verify(e, v)
	lemonade.VerifyEngines(e, v) // one check per ticked engine
	for _, t := range []string{"amdgpu_top", "radeontop", "btop", "vulkaninfo", "rocminfo", "rocm-smi", "llama-bench", "smartctl", "sensors", "fwupdmgr"} {
		if !sys.Have(t) && !sys.FileExists("/opt/rocm/bin/"+t) {
			v.Warn("tool missing: %s (sudo llm-provision setup, Update)", t)
		}
	}
	harden.Verify(v)
	pass, warns, fails := v.Counts()
	fmt.Printf("\n  %d passed, %d warnings, %d failed\n", pass, warns, fails)
	return fails == 0
}

func atoi64(s string) int64 {
	var n int64
	fmt.Sscan(strings.TrimSpace(s), &n)
	return n
}

// modelsVerify checks the model parts beyond the chat models: the helper model, the vision routers, the speech models and
// Lemonade's MCP server (OpenCode and dsh use it for voice, speech to text and images).
func modelsVerify(e *env.Env, v *sys.Checker) {
	if !lemonade.Active() {
		return
	}
	list, err := lemonade.Models(e)
	if err != nil {
		return
	}
	have := map[string]bool{} // by name without "user.": Lemonade 2026.50.7 lists registered models without it
	for _, m := range list {
		if m.Downloaded {
			have[strings.TrimPrefix(m.ID, "user.")] = true
		}
	}
	in := func(id string) bool { return have[strings.TrimPrefix(id, "user.")] }
	switch t := models.HelperTarget(); {
	case !sys.Quiet("systemctl", "is-active", "--quiet", models.HelperUnit):
		v.Fail("%s is not running: %s does not follow the loaded model (journalctl -u %s)", models.HelperUnit, models.HelperRouter, models.HelperUnit)
	case t == "":
		v.Warn("%s is not registered yet (%s registers it when a chat model is loaded)", models.HelperRouter, models.HelperUnit)
	case in(models.HelperRouter):
		v.Pass("%s points at %s (chat models loaded at once: %s)", models.HelperRouter, t, lemonade.MaxLoaded())
	default:
		v.Fail("%s is recorded (-> %s) but Lemonade does not list it (sudo systemctl restart %s)", models.HelperRouter, t, models.HelperUnit)
	}
	for _, r := range models.RouterNames() {
		if in(r) {
			v.Pass("vision router %s is registered", r)
		} else {
			v.Fail("vision router %s is recorded but Lemonade does not list it (sudo llm-provision models --apply)", r)
		}
	}
	for _, m := range models.Speech(e) {
		if in(models.LemonadeID(m)) {
			v.Pass("%s model %s is in Lemonade", m.Type, models.LemonadeID(m))
		} else {
			v.Warn("%s model %s is set to install but not in Lemonade yet (sudo llm-provision models)", m.Type, models.LemonadeID(m))
		}
	}
	out, err := lemonade.Post(e, "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	if err != nil {
		v.Fail("Lemonade's MCP server (/mcp) does not answer (%v)", err)
		return
	}
	n := strings.Count(string(out), `"name":"lemonade_`) + strings.Count(string(out), `"name": "lemonade_`)
	if n == 0 {
		v.Fail("Lemonade's MCP server answers without tools: %s", sys.FirstLines(string(out), 2))
		return
	}
	v.Pass("Lemonade MCP server answers on /mcp (%d tools: voice, speech to text, images, ...)", n)
}
