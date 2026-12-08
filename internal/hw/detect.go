// Package hw detects the machine: OS, CPU, memory, GPUs, disks and boot loader.
package hw

import (
	"fmt"
	"llm-provisioner/internal/config"
	"llm-provisioner/internal/sys"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type GPU struct {
	BDF, Vendor, Device, GFX, Name string
	VRAMGiB                        float64 // dedicated memory (amdgpu mem_info_vram_total); 0 = unknown
}

type Disk struct {
	Dev, Model, Role, ByID string // Role: system | blank | used | data (has an ext4 partition labelled "data")
	SizeGB                 int
}

// Machine holds the detected system facts (read-only detection).
type Machine struct {
	o *config.Options

	OSID, OSLike, OSVersion, OSCodename, Arch, Kernel string
	CPUModel                                          string
	CPUThreads                                        int
	MemKiB                                            int64
	MemGiB                                            float64
	MemGiBInt                                         int
	GTT                                               int
	GPUs                                              []GPU
	IGPU                                              *GPU
	DGPUs                                             []GPU
	IsStrixHalo, HaveDGPU                             bool
	UMAGiB                                            float64
	UMAKnown                                          bool
	CWSR                                              string
	DKMS                                              bool
	Disks                                             []Disk
	RootSrc                                           string
	RootFreeGiB                                       int
	Bootloader, EFI                                   string
}

func (h *Machine) DetectOS() {
	r := sys.OSRelease()
	h.OSID, h.OSLike, h.OSVersion, h.OSCodename = r["ID"], r["ID_LIKE"], r["VERSION_ID"], r["VERSION_CODENAME"]
	if h.OSID == "" {
		h.OSID = runtime.GOOS
	}
	h.Arch = sys.Out("uname", "-m")
	h.Kernel = sys.Out("uname", "-r")
}

func (h *Machine) detectCPUMem() {
	for _, l := range strings.Split(sys.ReadFile("/proc/cpuinfo"), "\n") {
		if strings.HasPrefix(l, "model name") {
			h.CPUModel = strings.TrimSpace(strings.SplitN(l, ":", 2)[1])
			break
		}
	}
	h.CPUThreads = runtime.NumCPU()
	for _, l := range strings.Split(sys.ReadFile("/proc/meminfo"), "\n") {
		if strings.HasPrefix(l, "MemTotal:") {
			h.MemKiB, _ = strconv.ParseInt(strings.Fields(l)[1], 10, 64)
		}
	}
	h.MemGiB = float64(h.MemKiB) / 1048576
	h.MemGiBInt = int(h.MemKiB / 1048576)
}

// auto GTT: leave ~4 GiB (>=96 GiB boxes) or ~8 GiB for the OS, rounded down to a multiple of 4.
func (h *Machine) computeGTT() {
	if h.o.GTTGiB != "auto" {
		h.GTT = sys.Atoi(h.o.GTTGiB)
		return
	}
	h.GTT = AutoGTT(h.MemGiBInt)
}

// AutoGTT is the default GPU memory limit: the RAM minus 4 GiB for the system (8 GiB below 96 GiB of RAM), rounded
// down to a multiple of 4.
func AutoGTT(memGiB int) int {
	reserve := 8
	if memGiB >= 96 {
		reserve = 4
	}
	g := (memGiB - reserve) / 4 * 4
	if g < 8 {
		g = 8
	}
	return g
}

// Known AMD device ids -> gfx target (fallback when KFD is not up). 7550 = RX 9070 XT (confirmed).
func gfxFromPCI(dev string) string {
	switch dev {
	case "1586":
		return "gfx1151"
	case "7550", "7551":
		return "gfx1201"
	case "7590", "7591", "7592":
		return "gfx1200"
	case "744c", "7448", "745e":
		return "gfx1100"
	case "747e":
		return "gfx1101"
	case "7480":
		return "gfx1102"
	}
	return ""
}

func kfdProps() []map[string]string {
	var r []map[string]string
	nodes, _ := filepath.Glob("/sys/class/kfd/kfd/topology/nodes/*/properties")
	for _, n := range nodes {
		m := map[string]string{}
		for _, l := range strings.Split(sys.ReadFile(n), "\n") {
			f := strings.Fields(l)
			if len(f) == 2 {
				m[f[0]] = f[1]
			}
		}
		r = append(r, m)
	}
	return r
}

func GFXName(v int) string { return fmt.Sprintf("gfx%d%d%x", v/10000, (v/100)%100, v%100) }

func kfdGFXForBDF(bdf string) string {
	// 0000:69:00.0 -> location_id = bus*256 + dev*8 + fn
	if len(bdf) < 12 {
		return ""
	}
	bus, _ := strconv.ParseInt(bdf[5:7], 16, 32)
	dev, _ := strconv.ParseInt(bdf[8:10], 16, 32)
	fn, _ := strconv.ParseInt(bdf[11:12], 16, 32)
	loc := strconv.FormatInt(bus*256+dev*8+fn, 10)
	for _, p := range kfdProps() {
		if p["location_id"] == loc {
			if v := sys.Atoi(p["gfx_target_version"]); v > 0 {
				return GFXName(v)
			}
		}
	}
	return ""
}

func ListGPUs() []GPU {
	var gpus []GPU
	devs, _ := filepath.Glob("/sys/bus/pci/devices/*")
	for _, d := range devs {
		if !strings.HasPrefix(sys.ReadTrim(d+"/class"), "0x03") {
			continue
		}
		g := GPU{BDF: filepath.Base(d), Vendor: strings.TrimPrefix(sys.ReadTrim(d+"/vendor"), "0x"), Device: strings.TrimPrefix(sys.ReadTrim(d+"/device"), "0x")}
		if g.Vendor == "1002" {
			if v, err := strconv.ParseFloat(sys.ReadTrim(d+"/mem_info_vram_total"), 64); err == nil {
				g.VRAMGiB = v / (1 << 30)
			}
			g.GFX = kfdGFXForBDF(g.BDF)
			if g.GFX == "" {
				g.GFX = gfxFromPCI(g.Device)
			}
		}
		if sys.Have("lspci") {
			s := sys.Out("lspci", "-s", strings.TrimPrefix(g.BDF, "0000:"))
			if i := strings.Index(s, ": "); i >= 0 {
				g.Name = s[i+2:]
			}
		}
		gpus = append(gpus, g)
	}
	return gpus
}

func (h *Machine) detectGPUs() {
	h.GPUs = ListGPUs()
	h.IGPU, h.DGPUs = nil, nil
	for i := range h.GPUs {
		g := &h.GPUs[i]
		if h.IGPU == nil && g.Vendor == "1002" {
			for _, id := range strings.Fields(h.o.IGPUIDs) {
				if g.Device == id {
					h.IGPU = g
				}
			}
		}
	}
	for _, g := range h.GPUs {
		if h.IGPU != nil && g.BDF == h.IGPU.BDF {
			continue
		}
		h.DGPUs = append(h.DGPUs, g)
	}
	h.IsStrixHalo = h.IGPU != nil || strings.Contains(strings.ToLower(h.CPUModel), "ryzen ai max")
	switch h.o.EGPU {
	case "yes":
		h.HaveDGPU = true
	case "no":
		h.HaveDGPU = false
	default:
		h.HaveDGPU = len(h.DGPUs) > 0
	}
	h.UMAKnown = false
	if h.IGPU != nil {
		if s := sys.ReadTrim("/sys/bus/pci/devices/" + h.IGPU.BDF + "/mem_info_vram_total"); s != "" {
			v, _ := strconv.ParseFloat(s, 64)
			h.UMAGiB, h.UMAKnown = v/(1<<30), true
		}
	}
}

// gfx targets of the external AMD GPUs (unique, known only).
func (h *Machine) DGPUGFX() []string {
	var r []string
	seen := map[string]bool{}
	for _, g := range h.DGPUs {
		if g.Vendor == "1002" && g.GFX != "" && !seen[g.GFX] {
			seen[g.GFX] = true
			r = append(r, g.GFX)
		}
	}
	return r
}

func (h *Machine) detectKernelCaps() {
	h.CWSR = "unknown"
	for _, p := range kfdProps() {
		if _, a := p["cwsr_size"]; a {
			if _, b := p["ctl_stack_size"]; b {
				h.CWSR = "yes"
				return
			}
		}
		h.CWSR = "no"
	}
}

func (h *Machine) detectDKMS() {
	h.DKMS = (sys.Have("dpkg") && sys.Quiet("dpkg", "-s", "amdgpu-dkms")) || (sys.Have("pacman") && sys.Quiet("pacman", "-Qi", "amdgpu-dkms"))
}

func byIDFor(dev string) string {
	real, _ := filepath.EvalSymlinks(dev)
	links, _ := filepath.Glob("/dev/disk/by-id/nvme-*")
	for _, l := range links {
		if strings.Contains(l, "-part") || strings.Contains(l, "nvme-eui.") || strings.Contains(l, "nvme-nvme.") {
			continue
		}
		if r, _ := filepath.EvalSymlinks(l); r == real {
			return l
		}
	}
	return real
}

// DiskOf returns the disk names (e.g. nvme0n1) under a block device source.
func DiskOf(src string) []string {
	var r []string
	for _, l := range sys.Lines(sys.Out("lsblk", "-nsro", "NAME,TYPE", src)) {
		f := strings.Fields(l)
		if len(f) == 2 && f[1] == "disk" {
			r = append(r, f[0])
		}
	}
	return r
}

func (h *Machine) detectStorage() {
	h.Disks = nil
	h.RootSrc = sys.Out("findmnt", "-no", "SOURCE", "/")
	if i := strings.Index(h.RootSrc, "["); i >= 0 {
		h.RootSrc = h.RootSrc[:i]
	}
	rootDisks := map[string]bool{}
	if h.RootSrc != "" {
		for _, d := range DiskOf(h.RootSrc) {
			rootDisks[d] = true
		}
	}
	blocks, _ := filepath.Glob("/sys/block/nvme*n*")
	for _, b := range blocks {
		name := filepath.Base(b)
		dev := "/dev/" + name
		d := Disk{Dev: dev, SizeGB: int(int64(sys.Atoi(sys.ReadTrim(b+"/size"))) * 512 / 1e9), Model: strings.Join(strings.Fields(sys.ReadFile(b+"/device/model")), " ")}
		if rootDisks[name] {
			d.Role = "system"
		} else {
			kids := len(sys.Lines(sys.Out("lsblk", "-nro", "NAME", dev))) - 1
			sigs := ""
			if os.Geteuid() == 0 && sys.Have("wipefs") {
				sigs = sys.Out("wipefs", "-n", dev)
			}
			if kids <= 0 && sigs == "" {
				d.Role = "blank"
			} else if p, _ := DataPartition(dev); p != "" {
				d.Role = "data"
			} else {
				d.Role = "used"
			}
		}
		d.ByID = byIDFor(dev)
		h.Disks = append(h.Disks, d)
	}
	h.RootFreeGiB = sys.FreeGiB("/")
}

func (h *Machine) detectBootloader() {
	h.Bootloader = "unknown"
	switch {
	case sys.FileExists("/etc/sdboot-manage.conf"):
		h.Bootloader = "sdboot-manage"
	case sys.FileExists("/etc/default/limine") || sys.Have("limine-update"):
		h.Bootloader = "limine"
	case sys.FileExists("/etc/default/grub") && (sys.Have("update-grub") || sys.Have("grub-mkconfig")):
		h.Bootloader = "grub"
	case sys.FileExists("/boot/refind_linux.conf"):
		h.Bootloader = "refind"
	case sys.FileExists("/etc/kernel/cmdline"):
		h.Bootloader = "kernel-cmdline"
	case sys.Have("bootctl") && exec.Command("bootctl", "is-installed").Run() == nil:
		h.Bootloader = "sdboot-plain"
	}
	h.EFI = "no"
	if sys.IsDir("/sys/firmware/efi") {
		h.EFI = "yes"
	}
}

func (h *Machine) DetectAll() {
	h.DetectOS()
	h.detectCPUMem()
	h.computeGTT()
	h.detectGPUs()
	h.detectKernelCaps()
	h.detectDKMS()
	h.detectStorage()
	h.detectBootloader()
}

func (h *Machine) Print() {
	sys.Step("Detected hardware and system")
	fmt.Printf("  OS:           %s %s (%s), kernel %s\n", h.OSID, h.OSVersion, h.OSCodename, h.Kernel)
	fmt.Printf("  CPU:          %s (%d threads)\n", h.CPUModel, h.CPUThreads)
	fmt.Printf("  Memory:       %.1f GiB visible to Linux -> GPU memory limit (GTT) %d GiB\n", h.MemGiB, h.GTT)
	if h.UMAKnown {
		fmt.Printf("  iGPU VRAM:    %.1f GiB BIOS frame buffer\n", h.UMAGiB)
	}
	if h.IsStrixHalo {
		bdf := "not found by PCI id"
		if h.IGPU != nil {
			bdf = h.IGPU.BDF
		}
		fmt.Printf("  Strix Halo:   yes (iGPU %s)\n", bdf)
	} else {
		fmt.Printf("  Strix Halo:   NOT detected\n")
	}
	if len(h.DGPUs) > 0 {
		for _, g := range h.DGPUs {
			fmt.Printf("  Extra GPU:    %s:%s %s %s\n", g.Vendor, g.Device, g.Name, g.GFX)
		}
		if h.HaveDGPU {
			fmt.Printf("  Extra GPU use: configured as an external GPU\n")
		} else {
			fmt.Printf("  Extra GPU use: ignored (egpu: no)\n")
		}
	} else if h.HaveDGPU {
		fmt.Printf("  Extra GPU:    none (egpu: yes)\n")
	} else {
		fmt.Printf("  Extra GPU:    none\n")
	}
	for _, d := range h.Disks {
		fmt.Printf("  NVMe:         %s  %d GB  %s  [%s]\n", d.Dev, d.SizeGB, d.Model, d.Role)
	}
	fmt.Printf("  Root free:    %d GiB\n", h.RootFreeGiB)
	fmt.Printf("  Boot loader:  %s (EFI: %s)\n", h.Bootloader, h.EFI)
	fmt.Printf("  KFD CWSR:     %s   amdgpu-dkms: %v\n", h.CWSR, h.DKMS)
}

// New returns an empty Machine; DetectAll fills it.
func New(o *config.Options) *Machine { return &Machine{o: o} }
