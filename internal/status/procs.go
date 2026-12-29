package status

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The GPU memory of one process, from /proc/<pid>/fdinfo: amdgpu lists, per open DRM file, the GPU (drm-pdev) and
// the VRAM and GTT it holds. This is the real placement of a model (where its weights and KV cache are), which
// Lemonade does not report. Reading another user's fdinfo needs root (status runs with sudo).

// fdMem is one DRM client of a process.
type fdMem struct {
	pdev, client string
	bytes        float64
}

// parseFdinfo reads one fdinfo file; ok = false when it is not a DRM client. drm-memory-* is used when present
// (amdgpu's own keys), else drm-total-* (the generic keys of newer kernels).
func parseFdinfo(s string) (fdMem, bool) {
	var f fdMem
	mem, total := 0.0, 0.0
	haveMem := false
	drm := false
	for _, l := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "drm-driver":
			drm = true
		case "drm-pdev":
			f.pdev = v
		case "drm-client-id":
			f.client = v
		case "drm-memory-vram", "drm-memory-gtt":
			mem += parseSize(v)
			haveMem = true
		case "drm-total-vram", "drm-total-gtt":
			total += parseSize(v)
		}
	}
	if !drm || f.pdev == "" {
		return fdMem{}, false
	}
	f.bytes = total
	if haveMem {
		f.bytes = mem
	}
	return f, true
}

// parseSize reads "2048 KiB", "2 MiB" or a plain byte count.
func parseSize(v string) float64 {
	f := strings.Fields(v)
	if len(f) == 0 {
		return 0
	}
	n, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	if len(f) > 1 {
		switch f[1] {
		case "KiB":
			n *= 1 << 10
		case "MiB":
			n *= 1 << 20
		case "GiB":
			n *= 1 << 30
		}
	}
	return n
}

// procGPUMem returns the GPU memory of a process per GPU (PCI address -> bytes). Several file descriptors can
// share one DRM client; each client counts once. ok = false when fdinfo is unreadable.
func procGPUMem(procRoot string, pid int) (map[string]float64, bool) {
	dir := filepath.Join(procRoot, strconv.Itoa(pid), "fdinfo")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, false
	}
	out := map[string]float64{}
	seen := map[string]bool{}
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		f, ok := parseFdinfo(string(b))
		if !ok {
			continue
		}
		key := f.pdev + "/" + f.client
		if f.client != "" && seen[key] {
			continue
		}
		seen[key] = true
		out[f.pdev] += f.bytes
	}
	return out, true
}

// mainGPU is the GPU holding most of a process's memory among the given GPUs; a process opens every GPU and keeps a
// few MiB on each, so less than 256 MiB does not count as placed there.
func mainGPU(mem map[string]float64, gpus []GPU) (pci string, bytes float64) {
	for _, g := range gpus {
		if b := mem[g.PCI]; b > bytes {
			pci, bytes = g.PCI, b
		}
	}
	if bytes < 256<<20 {
		return "", 0
	}
	return pci, bytes
}

// procRSS is a process's resident memory (VmRSS) in bytes: the memory of a model that runs on the CPU.
func procRSS(procRoot string, pid int) num {
	b, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "status"))
	if err != nil {
		return num{}
	}
	return parseRSS(string(b))
}

func parseRSS(s string) num {
	for _, l := range strings.Split(s, "\n") {
		if v, ok := strings.CutPrefix(l, "VmRSS:"); ok {
			f := strings.Fields(v)
			if len(f) == 2 {
				return some(parseSize(f[0] + " " + strings.Replace(f[1], "kB", "KiB", 1)))
			}
		}
	}
	return num{}
}
