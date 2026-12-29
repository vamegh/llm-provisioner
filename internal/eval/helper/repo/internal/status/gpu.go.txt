// Package status is `llm-provision status`: a live, top-like view of the server. It shows the AMD GPUs (from sysfs),
// the models Lemonade has loaded and what they are doing (Lemonade's /api/v1/health and llama-server's own /slots
// and /metrics), short hints, and the tail of the lemond log. Everything it does is a read: it never loads, unloads
// or calls a model.
package status

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// num is one reading; ok = false when the sensor or value is missing. The view prints "n/a" then, never a 0.
type num struct {
	v  float64
	ok bool
}

func some(v float64) num { return num{v, true} }

// GPU is one AMD GPU from /sys/class/drm/cardN/device.
type GPU struct {
	Card       string // card1
	PCI        string // 0000:69:00.0
	Device     string // PCI device id, 4 hex digits ("1586")
	Name       string // Radeon 8060S, RX 9070 XT
	Integrated bool   // shares system memory: its limit is GTT, its small VRAM carve-out is always nearly full

	Busy, VRAMUsed, VRAMTotal, GTTUsed, GTTTotal, PowerW, TempC, SclkMHz, MclkMHz num
}

// knownGPUs names the GPUs this tool is built for by PCI device id (the kernel has no product_name for them).
var knownGPUs = map[string]struct {
	name       string
	integrated bool
}{
	"1586": {"Radeon 8060S", true}, // Strix Halo (gfx1151)
	"150e": {"Radeon 890M", true},  // Strix Point
	"7550": {"RX 9070 XT", false},  // Navi 48 (gfx1201); the RX 9070 has the same id
}

var cardRe = regexp.MustCompile(`^card(\d+)$`)

// readGPUs lists the AMD GPUs under sysRoot (normally /sys) in card order. Connector entries (card0-DP-1) are skipped.
func readGPUs(sysRoot string) []GPU {
	dirs, _ := filepath.Glob(filepath.Join(sysRoot, "class/drm/card*"))
	sort.Slice(dirs, func(i, j int) bool { return cardNum(dirs[i]) < cardNum(dirs[j]) })
	var out []GPU
	for _, d := range dirs {
		if !cardRe.MatchString(filepath.Base(d)) {
			continue
		}
		dev := filepath.Join(d, "device")
		if readTrim(filepath.Join(dev, "vendor")) != "0x1002" {
			continue
		}
		out = append(out, readGPU(filepath.Base(d), dev))
	}
	return out
}

// memUsed is the memory that limits the GPU: GTT on an iGPU (its VRAM carve-out is always nearly full), VRAM on a card.
func (g GPU) memUsed() (used, total num, label string) {
	if g.Integrated {
		return g.GTTUsed, g.GTTTotal, "GTT"
	}
	return g.VRAMUsed, g.VRAMTotal, "VRAM"
}

func cardNum(p string) int {
	m := cardRe.FindStringSubmatch(filepath.Base(p))
	if m == nil {
		return 1 << 30
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func readGPU(card, dev string) GPU {
	g := GPU{Card: card, Device: strings.TrimPrefix(readTrim(filepath.Join(dev, "device")), "0x")}
	g.PCI = ueventValue(readTrim(filepath.Join(dev, "uevent")), "PCI_SLOT_NAME")
	g.Busy = readNum(filepath.Join(dev, "gpu_busy_percent"))
	g.VRAMUsed = readNum(filepath.Join(dev, "mem_info_vram_used"))
	g.VRAMTotal = readNum(filepath.Join(dev, "mem_info_vram_total"))
	g.GTTUsed = readNum(filepath.Join(dev, "mem_info_gtt_used"))
	g.GTTTotal = readNum(filepath.Join(dev, "mem_info_gtt_total"))
	if b, err := os.ReadFile(filepath.Join(dev, "pp_dpm_sclk")); err == nil {
		g.SclkMHz = parseSclk(string(b))
	}
	if b, err := os.ReadFile(filepath.Join(dev, "pp_dpm_mclk")); err == nil { // same format: the memory clock
		g.MclkMHz = parseSclk(string(b))
	}
	if hw, _ := filepath.Glob(filepath.Join(dev, "hwmon/hwmon*")); len(hw) > 0 {
		// power1_average is the older name; newer kernels have only power1_input on some GPUs
		if p := readNum(filepath.Join(hw[0], "power1_average")); p.ok {
			g.PowerW = some(p.v / 1e6)
		} else if p := readNum(filepath.Join(hw[0], "power1_input")); p.ok {
			g.PowerW = some(p.v / 1e6)
		}
		if t := readNum(filepath.Join(hw[0], "temp1_input")); t.ok {
			g.TempC = some(t.v / 1000)
		}
	}
	g.Name, g.Integrated = gpuName(g.Device, readTrim(filepath.Join(dev, "product_name")), g.VRAMTotal)
	return g
}

// gpuName names a GPU from its PCI device id, else from the product_name file. An unknown GPU with at most 4 GiB of
// VRAM counts as integrated (an APU's carve-out).
func gpuName(id, product string, vramTotal num) (string, bool) {
	if k, ok := knownGPUs[strings.ToLower(id)]; ok {
		return k.name, k.integrated
	}
	name := product
	if name == "" {
		name = "AMD GPU 0x" + id
	}
	return name, vramTotal.ok && vramTotal.v <= 4<<30
}

var sclkRe = regexp.MustCompile(`(\d+)\s*[Mm][Hh][Zz]`)

// parseSclk returns the current shader clock from pp_dpm_sclk: the line marked with "*".
func parseSclk(s string) num {
	for _, l := range strings.Split(s, "\n") {
		if !strings.Contains(l, "*") {
			continue
		}
		if m := sclkRe.FindStringSubmatch(l); m != nil {
			v, _ := strconv.ParseFloat(m[1], 64)
			return some(v)
		}
	}
	return num{}
}

func ueventValue(s, key string) string {
	for _, l := range strings.Split(s, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), key+"="); ok {
			return v
		}
	}
	return ""
}

func readTrim(p string) string {
	b, _ := os.ReadFile(p)
	return strings.TrimSpace(string(b))
}

// readNum reads a file holding one number; a missing or unreadable file is "no reading".
func readNum(p string) num {
	b, err := os.ReadFile(p)
	if err != nil {
		return num{}
	}
	return parseNum(string(b))
}

func parseNum(s string) num {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return num{}
	}
	return some(v)
}
