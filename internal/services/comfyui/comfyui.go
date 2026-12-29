// Package comfyui installs and checks the optional ComfyUI service.
package comfyui

import (
	"fmt"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/hw"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/platform"
	"llm-provisioner/internal/sys"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	comfyRoot    = "/opt/comfyui"
	comfyCode    = comfyRoot + "/ComfyUI"
	comfyVenv    = comfyRoot + "/venv"
	comfyBase    = "/var/lib/comfyui" // input, output, user, custom_nodes, models
	comfyModels  = paths.ExtraRoot + "/comfyui"
	comfyPaths   = comfyBase + "/extra_model_paths.yaml" // generated for ComfyUI, kept with its data (not in /etc)
	comfyUnit    = "/etc/systemd/system/comfyui.service"
	comfyEnv     = "/run/llm-provisioner/comfyui.env"
	comfyRepo    = "https://github.com/comfyanonymous/ComfyUI"
	comfyGGUF    = "https://github.com/city96/ComfyUI-GGUF"
	comfyPort    = 8188
	comfyUser    = "comfyui"
	comfyDefIdx  = "https://download.pytorch.org/whl/rocm10.0"
	comfyModelSD = "checkpoints clip clip_vision controlnet diffusion_models embeddings loras text_encoders unet upscale_models vae"
	// sysHSA is the system ROCm's HSA runtime. ComfyUI loads it instead of the one bundled in the PyTorch ROCm
	// wheels: that one (ROCR 1.21 local build) busy-spins one CPU core in rocr::core::Runtime::AsyncEventsLoop
	// after the first GPU op, for the life of the process (ROCm/TheRock#7051, Comfy-Org/ComfyUI#16339). Measured
	// on a Strix Halo box: with the bundled runtime one core stayed busy at idle, with the system runtime none.
	sysHSA = "/opt/rocm/lib/libhsa-runtime64.so.1"
)

// hsaPreload is the unit line that preloads the system HSA runtime ("" when the system ROCm is not installed).
func hsaPreload() string {
	if !sys.FileExists(sysHSA) {
		return ""
	}
	return "Environment=LD_PRELOAD=" + sysHSA + "\n"
}

func Index(e *env.Env) string {
	if e.O.ComfyUITorchIndex != "" {
		return e.O.ComfyUITorchIndex
	}
	return comfyDefIdx
}

// HIPIndex returns the ROCm device index ComfyUI should use ("" = all).
func HIPIndex(e *env.Env) (string, string) { return HIPIndexFor(e, e.O.ComfyUIGPU) }

// HIPIndexFor is the KFD (ROCm) index of a GPU: igpu, egpu or auto (the external GPU when there is one).
func HIPIndexFor(e *env.Env, want string) (string, string) {
	gpus := hw.ListGPUs()
	var igpuDev string
	hasDGPU := false
	for _, g := range gpus {
		isI := false
		if g.Vendor == "1002" {
			for _, id := range strings.Fields(e.O.IGPUIDs) {
				if g.Device == id {
					isI, igpuDev = true, id
				}
			}
		}
		if !isI && g.Vendor == "1002" {
			hasDGPU = true
		}
	}
	if want == "auto" || want == "" {
		want = "igpu"
		if hasDGPU {
			want = "egpu"
		}
	}
	if want == "egpu" && !hasDGPU {
		return "", "igpu (no external AMD GPU found)"
	}
	wantID, _ := strconv.ParseInt(igpuDev, 16, 64)
	nodes, _ := filepath.Glob("/sys/class/kfd/kfd/topology/nodes/*")
	idx := 0
	for _, n := range sortedNodes(nodes) {
		p := map[string]string{}
		for _, x := range strings.Split(sys.ReadFile(n+"/properties"), "\n") {
			if f := strings.Fields(x); len(f) == 2 {
				p[f[0]] = f[1]
			}
		}
		if sys.Atoi(p["gfx_target_version"]) == 0 {
			continue
		}
		isI := int64(sys.Atoi(p["device_id"])) == wantID
		if (want == "igpu" && isI) || (want == "egpu" && !isI) {
			return strconv.Itoa(idx), want + " (" + hw.GFXName(sys.Atoi(p["gfx_target_version"])) + ")"
		}
		idx++
	}
	return "", want + " (not found in KFD; all GPUs visible)"
}

func sortedNodes(n []string) []string {
	out := append([]string{}, n...)
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if sys.Atoi(filepath.Base(out[j])) < sys.Atoi(filepath.Base(out[i])) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// Unit and EnvFile are ComfyUI's systemd unit and the GPU choice gpu-order writes for it (for verify).
const (
	Unit    = comfyUnit
	EnvFile = comfyEnv
)

// EnvLines is written at boot by `llm-provision gpu-order` (the comfyui_gpu setting). It also writes GPUFile.
func EnvLines(e *env.Env) []string {
	idx, which := HIPIndex(e)
	if idx == "" {
		return nil
	}
	if f := strings.Fields(which); len(f) > 0 && !e.O.DryRun { // "egpu (gfx1201)": what HIPIndex found (gpu-order has no HW detection)
		_ = os.WriteFile(GPUFile, []byte(f[0]+"\n"), 0644)
	}
	return []string{"HIP_VISIBLE_DEVICES=" + idx}
}

func comfyGit(repo, dir string) {
	if sys.IsDir(dir + "/.git") { // safe.directory: the custom nodes belong to the comfyui user, git runs as root
		_ = sys.Run("git", "-c", "safe.directory="+dir, "-C", dir, "pull", "--ff-only", "-q")
		return
	}
	sys.Must("git", "clone", "-q", "--depth", "1", repo, dir)
}

func comfyPip(args ...string) {
	if err := sys.RunEnv([]string{"PIP_DISABLE_PIP_VERSION_CHECK=1"}, comfyVenv+"/bin/pip", append([]string{"install", "-q"}, args...)...); err != nil {
		sys.Die("pip install %s failed", strings.Join(args, " "))
	}
}

func Install(e *env.Env) {
	sys.Step("ComfyUI (opt-in)")
	switch e.OS.(type) {
	case *platform.Debian:
		e.OS.PkgInstall("python3", "python3-venv", "python3-dev", "git")
	default:
		e.OS.PkgInstall("python", "git")
	}
	if !sys.Quiet("id", comfyUser) {
		sys.Must("useradd", "--system", "--home-dir", comfyBase, "--no-create-home", "--shell", "/usr/sbin/nologin", comfyUser)
	}
	groups := " " + sys.Out("id", "-nG", comfyUser) + " "
	for _, g := range []string{"render", "video"} {
		if sys.Quiet("getent", "group", g) && !strings.Contains(groups, " "+g+" ") {
			_ = sys.Run("usermod", "-aG", g, comfyUser)
		}
	}
	sys.EnsureDir(0755, "", comfyRoot)
	sys.EnsureDir(0755, comfyUser+":"+comfyUser, comfyBase, comfyBase+"/custom_nodes")
	for _, d := range []string{"system", "data"} {
		if r, err := ModelsRoot(e, d); err == nil {
			sys.EnsureDir(0755, "", r)
			for _, sd := range Folders {
				sys.EnsureDir(0755, "", r+"/"+sd)
			}
		}
	}
	installed := sys.IsDir(comfyCode+"/.git") && sys.IsDir(comfyBase+"/custom_nodes/ComfyUI-GGUF/.git") && sys.FileExists(comfyVenv+"/bin/python")
	if installed && !e.O.Updating {
		sys.OK("ComfyUI installed (newer code and PyTorch: setup --update)")
	} else {
		comfyGit(comfyRepo, comfyCode)
		comfyGit(comfyGGUF, comfyBase+"/custom_nodes/ComfyUI-GGUF")
		if !e.O.DryRun {
			_ = sys.Run("chown", "-R", comfyUser+":"+comfyUser, comfyBase+"/custom_nodes/ComfyUI-GGUF") // created by this tool
		}
		if !sys.FileExists(comfyVenv + "/bin/python") {
			sys.Must("python3", "-m", "venv", comfyVenv)
		}
		sys.Info("installing PyTorch (ROCm) from %s (about 5 GB)", Index(e))
		comfyPip("--upgrade", "pip")
		comfyPip("--upgrade", "--index-url", Index(e), "torch", "torchvision", "torchaudio")
		comfyPip("-r", comfyCode+"/requirements.txt")
		comfyPip("-r", comfyBase+"/custom_nodes/ComfyUI-GGUF/requirements.txt")
	}
	sys.EnsureDir(0755, "", filepath.Dir(comfyPaths))
	sys.WriteFile(comfyPaths, extraPaths(e), 0644, "")
	sys.WriteFile(comfyUnit, fmt.Sprintf(`[Unit]
Description=ComfyUI (managed by llm-provision)
Wants=llm-gpu-order.service
After=network-online.target llm-gpu-order.service

[Service]
User=%s
Group=%s
EnvironmentFile=-%s
%sWorkingDirectory=%s
ExecStart=%s/bin/python %s/main.py --listen 127.0.0.1 --port %d --base-directory %s --extra-model-paths-config %s
Restart=on-failure
RestartSec=10

[Install]
WantedBy=multi-user.target
`, comfyUser, comfyUser, comfyEnv, hsaPreload(), comfyCode, comfyVenv, comfyCode, comfyPort, comfyBase, comfyPaths), 0644, "")
	_ = sys.Run(paths.BinPath, "gpu-order") // writes comfyui.env for the chosen GPU
	_ = sys.Run("systemctl", "daemon-reload")
	_ = sys.Run("systemctl", "enable", "comfyui.service")
	_ = sys.Run("systemctl", "restart", "comfyui.service")
	_, which := HIPIndex(e)
	sys.StateSet("comfyui", "yes")
	sys.OK("ComfyUI on http://127.0.0.1:%d (GPU: %s). Models: %s/<type>/. From another machine: ssh -L %d:127.0.0.1:%d <server>", comfyPort, which, comfyModels, comfyPort, comfyPort)
	if e.O.SSHHarden || sys.FileExists(paths.SSHDDropin) {
		sys.Warn("ssh hardening sets AllowTcpForwarding no, which blocks the ssh tunnel to ComfyUI")
	}
}

func Verify(v *sys.Checker) {
	if !sys.FileExists(comfyUnit) {
		v.Pass("ComfyUI not installed (opt-in: setup, Optional)")
		return
	}
	if !sys.Quiet("systemctl", "is-active", "--quiet", "comfyui") {
		v.Fail("comfyui.service is not running (journalctl -u comfyui)")
		return
	}
	b, err := sys.HTTPGet(fmt.Sprintf("http://127.0.0.1:%d/system_stats", comfyPort), nil)
	if err != nil {
		v.Fail("ComfyUI does not answer on port %d (%v)", comfyPort, err)
		return
	}
	s := string(b)
	if strings.Contains(s, `"type": "cuda"`) || strings.Contains(s, `"type":"cuda"`) {
		v.Pass("ComfyUI answers and uses a GPU")
	} else {
		v.Fail("ComfyUI answers but reports no GPU device: %s", sys.FirstLines(s, 3))
	}
	if !sys.FileExists(sysHSA) {
		return
	}
	pid := strings.TrimSpace(sys.Out("systemctl", "show", "-p", "MainPID", "--value", "comfyui"))
	maps, _ := os.ReadFile("/proc/" + pid + "/maps")
	switch m := string(maps); {
	case !strings.Contains(m, "libhsa-runtime64"):
		v.Pass("ComfyUI has not used the GPU yet (HSA runtime not loaded)")
	case strings.Contains(m, "_rocm_sdk_core/lib/libhsa-runtime64"):
		v.Fail("ComfyUI uses the HSA runtime bundled with PyTorch, which keeps one CPU core busy (sudo llm-provision setup, ComfyUI)")
	default:
		v.Pass("ComfyUI uses the system HSA runtime (no busy CPU core)")
	}
}
