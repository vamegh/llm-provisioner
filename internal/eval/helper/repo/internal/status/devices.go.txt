package status

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Which GPU a llama.cpp device name (ROCm0, Vulkan1) is. lemond starts llama-server with the environment of
// paths.GPUOrderEnv (written by the llm-gpu-order boot service): HIP_VISIBLE_DEVICES reorders ROCm's GPUs, which
// follow the KFD topology node order, and MESA_VK_DEVICE_SELECT puts one GPU first for Vulkan. The memory a
// process really holds (fdinfo, procs.go) is what the view trusts; this map is what the model was told to use.

// kfdGPUs returns the PCI addresses of the GPU nodes of the KFD topology in node order (the CPU node has
// gfx_target_version 0).
func kfdGPUs(sysRoot string) []string {
	nodes, _ := filepath.Glob(filepath.Join(sysRoot, "class/kfd/kfd/topology/nodes/*"))
	sort.Slice(nodes, func(i, j int) bool { return atoi(filepath.Base(nodes[i])) < atoi(filepath.Base(nodes[j])) })
	var out []string
	for _, n := range nodes {
		b, _ := os.ReadFile(filepath.Join(n, "properties"))
		if pci, ok := kfdPCI(string(b)); ok {
			out = append(out, pci)
		}
	}
	return out
}

// kfdPCI turns a KFD node's properties into its PCI address; ok = false for a CPU node. location_id is
// bus<<8 | device<<3 | function.
func kfdPCI(props string) (string, bool) {
	p := map[string]int64{}
	for _, l := range strings.Split(props, "\n") {
		if f := strings.Fields(l); len(f) == 2 {
			v, err := strconv.ParseInt(f[1], 10, 64)
			if err == nil {
				p[f[0]] = v
			}
		}
	}
	if p["gfx_target_version"] == 0 {
		return "", false
	}
	loc := p["location_id"]
	return fmt.Sprintf("%04x:%02x:%02x.%d", p["domain"], loc>>8, (loc>>3)&0x1f, loc&7), true
}

// parseOrderEnv reads the GPU order file: the PCI device id Vulkan puts first and the HIP_VISIBLE_DEVICES list.
func parseOrderEnv(s string) (vkFirst string, hip []int) {
	for _, l := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"'`)
		switch k {
		case "MESA_VK_DEVICE_SELECT": // vendor:device
			if _, d, ok := strings.Cut(v, ":"); ok {
				vkFirst = strings.ToLower(strings.TrimPrefix(d, "0x"))
			}
		case "HIP_VISIBLE_DEVICES":
			for _, x := range strings.Split(v, ",") {
				if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
					hip = append(hip, n)
				}
			}
		}
	}
	return vkFirst, hip
}

// deviceMap maps llama.cpp device names to PCI addresses. Vulkan: the selected GPU first, the others in PCI order
// (exact with two GPUs, a best guess with more).
func deviceMap(gpus []GPU, kfd []string, vkFirst string, hip []int) map[string]string {
	m := map[string]string{}
	order := hip
	if len(order) == 0 {
		for i := range kfd {
			order = append(order, i)
		}
	}
	for i, k := range order {
		if k >= 0 && k < len(kfd) {
			m[fmt.Sprintf("ROCm%d", i)] = kfd[k]
		}
	}
	vk := append([]GPU(nil), gpus...)
	sort.SliceStable(vk, func(i, j int) bool {
		fi, fj := vk[i].Device == vkFirst, vk[j].Device == vkFirst
		if fi != fj {
			return fi
		}
		return vk[i].PCI < vk[j].PCI
	})
	for i, g := range vk {
		m[fmt.Sprintf("Vulkan%d", i)] = g.PCI
	}
	return m
}

func atoi(s string) int { n, _ := strconv.Atoi(strings.TrimSpace(s)); return n }
