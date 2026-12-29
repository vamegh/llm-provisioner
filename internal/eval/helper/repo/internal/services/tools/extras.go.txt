// Package tools installs the monitoring and benchmark tools and rootless podman.
package tools

import (
	"encoding/json"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/platform"
	"llm-provisioner/internal/sys"
	"os"
	"strings"
)

// Install: amdgpu_top, radeontop, btop, curl, vulkaninfo, rocminfo, rocm-smi, llama-bench, smartmontools,
// lm-sensors, fwupd. rocminfo / rocm-smi come with ROCm; llama-bench with the llama.cpp build (linked into PATH).
func Install(e *env.Env) {
	sys.Step("Monitoring and diagnostic tools")
	switch e.OS.(type) {
	case *platform.Debian:
		e.OS.PkgInstall("radeontop", "btop", "curl", "vulkan-tools", "smartmontools", "lm-sensors", "fwupd", "podman", "uidmap")
		installAmdgpuTopDeb(e)
	default:
		e.OS.PkgInstall("amdgpu_top", "radeontop", "btop", "curl", "vulkan-tools", "smartmontools", "lm_sensors", "fwupd", "podman")
		if e.O.ROCm {
			e.OS.PkgInstall("rocminfo", "rocm-smi-lib", "amdsmi")
		}
	}
	if e.O.ROCm {
		for _, t := range []string{"rocminfo", "rocm-smi", "amd-smi"} {
			if sys.FileExists("/opt/rocm/bin/"+t) && !sys.Have(t) {
				_ = sys.Run("ln", "-sfn", "/opt/rocm/bin/"+t, "/usr/local/bin/"+t)
			}
		}
	}
	setupUserContainers()
}

// setupUserContainers prepares the user who ran sudo for rootless podman: GPU groups (render, video: access to
// /dev/kfd and /dev/dri inside containers), subuid/subgid ranges (needed to map container users) and linger
// (their containers and `systemctl --user` services keep running after logout and start at boot).
func setupUserContainers() {
	u := sys.BuilderUser()
	if u == "" {
		sys.Info("no sudo user found: skipping rootless podman setup (run with sudo as your normal user)")
		return
	}
	groups := " " + sys.Out("id", "-nG", u) + " "
	for _, g := range []string{"render", "video"} {
		if sys.Quiet("getent", "group", g) && !strings.Contains(groups, " "+g+" ") {
			_ = sys.Run("usermod", "-aG", g, u)
			sys.Info("added %s to group %s (takes effect at the next login)", u, g)
		}
	}
	for _, f := range []string{"/etc/subuid", "/etc/subgid"} {
		if !strings.Contains("\n"+sys.ReadFile(f), "\n"+u+":") {
			flag := "--add-subuids"
			if f == "/etc/subgid" {
				flag = "--add-subgids"
			}
			_ = sys.Run("usermod", flag, "100000-165535", u)
		}
	}
	if !strings.Contains(sys.Out("loginctl", "show-user", u, "-p", "Linger"), "Linger=yes") {
		_ = sys.Run("loginctl", "enable-linger", u)
	}
	sys.OK("rootless podman ready for %s (groups render+video, subuid/subgid, linger)", u)
}

// Debian has no amdgpu_top package; install the upstream .deb (terminal version, no GUI deps), sha256-checked.
func installAmdgpuTopDeb(e *env.Env) {
	if (&platform.Debian{}).PkgInstalled("amdgpu-top") || (&platform.Debian{}).PkgInstalled("amdgpu-top-without-gui") {
		sys.OK("amdgpu_top already installed")
		return
	}
	b, err := sys.HTTPGet("https://api.github.com/repos/Umio-Yasuno/amdgpu_top/releases/latest", nil)
	if err != nil {
		sys.Warn("amdgpu_top: GitHub not reachable (%v); skipped", err)
		return
	}
	var r platform.GHRelease
	_ = json.Unmarshal(b, &r)
	var url, digest, name string
	for _, a := range r.Assets {
		if strings.HasPrefix(a.Name, "amdgpu-top_without_gui_") && strings.HasSuffix(a.Name, "_amd64.deb") {
			url, digest, name = a.URL, a.Digest, a.Name
		}
	}
	if url == "" {
		sys.Warn("amdgpu_top: no .deb in the latest release; skipped")
		return
	}
	f := "/var/tmp/" + name
	sum, err := sys.Download(url, f, nil)
	if err != nil {
		sys.Warn("amdgpu_top download failed: %v", err)
		return
	}
	if !e.O.DryRun && digest != "" && sum != strings.TrimPrefix(digest, "sha256:") {
		os.Remove(f)
		sys.Warn("amdgpu_top: sha256 mismatch; not installed")
		return
	}
	if err := sys.RunEnv(platform.AptEnv, "apt-get", "install", "-y", f); err != nil {
		sys.Warn("amdgpu_top install failed")
	}
	if !e.O.DryRun {
		os.Remove(f)
	}
}

// LinkLlamaTools puts the llama.cpp tools on PATH (they follow the /opt/llama.cpp symlink, so rollback applies).
func LinkLlamaTools(e *env.Env) {
	for _, t := range []string{"llama-bench", "llama-cli", "llama-server", "llama-quantize", "llama-gguf-split"} {
		if sys.FileExists(paths.LlamaLink+"/"+t) || e.O.DryRun {
			_ = sys.Run("ln", "-sfn", paths.LlamaLink+"/"+t, "/usr/local/bin/"+t)
		}
	}
}
