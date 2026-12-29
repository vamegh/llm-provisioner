package lemonade

// Loom's GPU. Lemonade 2026.52 starts loom-serve on device 0 for every Loom model, which with the RX 9070 XT
// connected is the RX 9070 XT: the Qwen4 Loom packages have no RDNA4 kernels there ("LOWERING/051") and the LFM2.5
// package's preset needs more than its 16 GB. loom-serve honours HAL_AMD_GPU_ASSIGNMENT, so
// setup writes it into Lemonade's environment file to put Loom on the iGPU while an external GPU is connected and
// Loom is ticked. It is the only way until Lemonade releases its own device choice (#4548, "Enable loom on all AMD
// GPUs"); then this goes.

import (
	"os"
	"path/filepath"
	"strings"

	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/sys"
)

const loomEnvKey = "HAL_AMD_GPU_ASSIGNMENT"

// iGPURender is the iGPU's DRM render node as HAL names it ("linux_device:226:129"), "" when not found: the
// render node whose PCI device id is one of igpu_ids.
func iGPURender(e *env.Env) string {
	nodes, _ := filepath.Glob("/sys/class/drm/renderD*")
	for _, n := range nodes {
		vendor := strings.TrimSpace(sys.ReadFile(n + "/device/vendor"))
		dev := strings.TrimPrefix(strings.TrimSpace(sys.ReadFile(n+"/device/device")), "0x")
		if vendor != "0x1002" {
			continue
		}
		for _, id := range strings.Fields(e.O.IGPUIDs) {
			if strings.EqualFold(dev, id) {
				return "linux_device:226:" + strings.TrimPrefix(filepath.Base(n), "renderD")
			}
		}
	}
	return ""
}

// setLoomGPU writes or removes HAL_AMD_GPU_ASSIGNMENT in Lemonade's environment file (lemond is stopped).
func setLoomGPU(e *env.Env, dgpu bool) {
	want := ""
	if dgpu && sys.ContainsStr(e.O.Engines, "loom") {
		want = iGPURender(e)
	}
	var keep []string
	had := ""
	for _, l := range strings.Split(strings.TrimRight(sys.ReadFile(paths.LemonadeEnv), "\n"), "\n") {
		if strings.HasPrefix(l, loomEnvKey+"=") {
			had = strings.TrimPrefix(l, loomEnvKey+"=")
			continue
		}
		if strings.HasPrefix(l, "# llm-provision: Loom") {
			continue
		}
		keep = append(keep, l)
	}
	if want == had {
		if want != "" {
			sys.OK("Loom runs on the iGPU (%s=%s; Lemonade 2026.52 has no device choice for Loom)", loomEnvKey, want)
		}
		return
	}
	if want != "" {
		keep = append(keep, "# llm-provision: Loom on the iGPU while the external GPU is connected (until Lemonade #4548)", loomEnvKey+"="+want)
	}
	if e.O.DryRun {
		sys.Dry("%s in %s: %q -> %q", loomEnvKey, paths.LemonadeEnv, had, want)
		return
	}
	if err := os.WriteFile(paths.LemonadeEnv, []byte(strings.Join(keep, "\n")+"\n"), 0640); err != nil {
		sys.Warn("cannot write %s: %v", paths.LemonadeEnv, err)
		return
	}
	sys.ChownName(paths.LemonadeEnv, "root:lemonade")
	if want == "" {
		sys.OK("%s removed from %s (Loom is not ticked or no external GPU)", loomEnvKey, paths.LemonadeEnv)
	} else {
		sys.OK("Loom runs on the iGPU: %s=%s in %s (Lemonade 2026.52 has no device choice for Loom; #4548)", loomEnvKey, want, paths.LemonadeEnv)
	}
}
