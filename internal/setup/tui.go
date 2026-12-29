package setup

// The setup TUI (`llm-provision setup` on a terminal): the sections on the
// left with their state, the fields of the chosen section in the middle, help for the focused field on the right,
// the buttons [Apply] [Update] [Quit] at the bottom. It edits a copy of the settings; Apply saves them, reviews and
// asks "proceed y/n"; the work itself runs after the TUI has closed (Apply / Update in setup.go).

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/hw"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/services/harden"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/services/llamacpp"
	"llm-provisioner/internal/storage"
	"llm-provisioner/internal/sys"
)

// ---- colours (as in the model menu) ----

func fg(c string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(c)) }

var (
	stBorder = fg("240")
	stTitle  = fg("81").Bold(true)
	stHead   = fg("255").Bold(true)
	stText   = fg("252")
	stDim    = fg("244")
	stVal    = fg("81")
	stOK     = fg("113")
	stWarn   = fg("221")
	stBad    = fg("203")
	stKey    = fg("221").Bold(true)
	stFocus  = lipgloss.NewStyle().Background(lipgloss.Color("221")).Foreground(lipgloss.Color("233")).Bold(true)
	stButton = lipgloss.NewStyle().Background(lipgloss.Color("113")).Foreground(lipgloss.Color("233")).Bold(true)
	curBG    = lipgloss.Color("237")
)

type kind int

const (
	kCheck kind = iota
	kRadio
	kNum
	kText
	kInfo
)

type opt struct{ val, label string }

// field is one line of a section. key is its config key ("" for information lines).
type field struct {
	key    string
	label  string
	kind   kind
	opts   func(u *ui) []opt
	get    func(u *ui) string
	set    func(u *ui, v string) string // returns a message when the value is refused
	on     func(u *ui) *bool
	flip   func(u *ui) // a check box whose value is not one bool (an entry of a list): Enter calls this instead
	show   func(u *ui) bool
	help   func(u *ui) string
	step   int  // numbers: the change for ← / →
	reboot bool // a change needs a reboot
}

type section struct {
	name   string
	help   string
	fields []field
	review bool
}

const (
	focSecs = iota
	focFields
	focApply
	focUpdate
	focQuit
)

const (
	mdNone  = iota
	mdInput // a text field is being typed
	mdEdit  // an option or number field is being changed with the arrows
	mdConfirmApply
	mdConfirmUpdate
	mdQuit
)

type ui struct {
	e       *env.Env
	s       config.Settings // the choices
	orig    config.Settings // the config file as it was
	applied *config.Settings
	secs    []section
	sec     int
	fld     int
	focus   int
	md      int
	input   textinput.Model
	editing *field
	editVal string // the value while editing (option value or number)
	fresh   bool   // a number field: the first digit typed replaces the value
	msg     string
	action  string // apply | update | abort | "" (quit)
	w, h    int
}

// ---- values derived from the choices ----

func (u *ui) env() *env.Env {
	o := *u.e.O
	o.Settings = u.s
	e := *u.e
	e.O = &o
	h := *u.e.HW
	h.GTT = u.gtt()
	h.HaveDGPU = len(u.e.HW.DGPUs) > 0 && u.s.EGPU != "no" || u.s.EGPU == "yes"
	e.HW = &h
	return &e
}

func (u *ui) gtt() int {
	if u.s.GTTGiB == "auto" || u.s.GTTGiB == "" {
		return hw.AutoGTT(u.e.HW.MemGiBInt)
	}
	return sys.Atoi(u.s.GTTGiB)
}

func (u *ui) otherDisks() []hw.Disk {
	var l []hw.Disk
	for _, d := range u.e.HW.Disks {
		if d.Role != "system" {
			l = append(l, d)
		}
	}
	return l
}

// chosenDisk is the second disk chosen ("" = none or not decided).
func (u *ui) chosenDisk() string {
	if strings.HasPrefix(u.s.DataDisk, "/") {
		return u.s.DataDisk
	}
	return ""
}

func (u *ui) chosenFS() string {
	if d := u.chosenDisk(); d != "" {
		fs, _, _ := storage.Describe(d)
		return fs
	}
	return ""
}

func (u *ui) dgpuFound() bool { return len(u.e.HW.DGPUs) > 0 }

func (u *ui) dgpuName() string {
	if !u.dgpuFound() {
		return ""
	}
	g := u.e.HW.DGPUs[0]
	n := g.Name
	if i := strings.Index(n, "["); i >= 0 {
		n = strings.Trim(n[i:], "[]")
		if j := strings.Index(n, "]"); j >= 0 {
			n = n[:j]
		}
	}
	if n == "" {
		n = "AMD GPU " + g.Device
	}
	return n
}

// needsChoice: a decision is missing before Apply (only the second disk asks for one).
func (u *ui) needsChoice() string {
	if len(u.otherDisks()) == 0 {
		return ""
	}
	if u.s.DataDisk == "ask" {
		return "Storage: decide whether to use the second disk"
	}
	if u.chosenDisk() != "" && u.chosenFS() != "" && u.s.DataFormat == "ask" {
		return "Storage: the second disk has a filesystem: keep it or format it"
	}
	return ""
}

func changedKeys(a, b config.Settings) map[string]bool {
	a.ModelCatalog, b.ModelCatalog = nil, nil
	m := map[string]bool{}
	for _, c := range config.Changes(a, b) {
		if k, _, ok := strings.Cut(c, ":"); ok {
			m[k] = true
		}
	}
	return m
}

// edited: the choices differ from the config file.
func (u *ui) edited() map[string]bool { return changedKeys(u.orig, u.s) }

// sinceApplied: differs from the last setup that ran (everything on the first run).
func (u *ui) sinceApplied() map[string]bool {
	if u.applied == nil {
		return nil
	}
	return changedKeys(*u.applied, u.s)
}

func (u *ui) rebootPending() bool {
	if u.applied == nil {
		return true
	}
	ch := u.sinceApplied()
	for _, s := range u.secs {
		for _, f := range s.fields {
			if f.reboot && ch[f.key] {
				return true
			}
		}
	}
	return false
}

// ---- the sections and fields ----

func check(key, label string, on func(u *ui) *bool, help func(u *ui) string) field {
	return field{key: key, label: label, kind: kCheck, on: on, help: help}
}

// engineHelp explains the engines (setup, Optional).
const engineHelp = "Lemonade's optional engines. The container engines (Gufo to llama.cpp Halo Box) each run in their own rootless podman container per loaded model, on the Strix Halo iGPU only (one GPU; the external GPU is not used). Loom and Strata are experimental native / Python backends that Lemonade runs directly. Ticked ones are installed on Apply (lemonade backends install pulls the image or release Lemonade pins) and installed again on Update (Lemonade's newest pin); an engine you untick is removed after asking. Their models and the engines per GGUF model are chosen in the models menu. Off by default."

// imageHelp explains the image and video parts (setup, Optional).
const imageHelp = "Image and video generation, three ways, all chosen per model in the models menu (Image and Video): ComfyUI (workflows; the tool downloads each model's files and installs a tested workflow; its models reach OpenCode and dsh through the tool's image MCP server), and Lemonade's own image engines TheNoise and stable-diffusion.cpp (Lemonade downloads and runs their models; Lemonade's API and MCP server serve them). llm-provision bench measures the seconds per image (or clip) on each and keeps the images. When ComfyUI and the helpers share the external GPU and do not both fit, llm-helper unloads the helpers while ComfyUI works and loads them again when it is idle."

// engineCheck is the check box of one engine: it adds the engine to engines: or takes it off.
func engineCheck(S *config.Settings, name, help string) field {
	x, _ := config.EngineByName(name)
	f := check("engines", "  "+x.Label, func(*ui) *bool { v := sys.ContainsStr(S.Engines, name); return &v }, func(*ui) string { return help + "\n\nLemonade backend: " + x.Backend + "." })
	f.flip = func(*ui) { S.Engines = toggleEngine(S.Engines, name) }
	return f
}

// toggleEngine adds or removes an engine, keeping EngineList's order.
func toggleEngine(l []string, name string) []string {
	on := !sys.ContainsStr(l, name)
	var out []string
	for _, n := range config.EngineNames() {
		if (n == name && on) || (n != name && sys.ContainsStr(l, n)) {
			out = append(out, n)
		}
	}
	return out
}

func info(label string, get func(u *ui) string, help func(u *ui) string) field {
	return field{label: label, kind: kInfo, get: get, help: help}
}

func gb(n int) string { return fmt.Sprintf("%d GB", n) }

func (u *ui) build() {
	S := &u.s
	numSet := func(dst *int, lo, hi int, what string) func(u *ui, v string) string {
		return func(u *ui, v string) string {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < lo || n > hi {
				return fmt.Sprintf("%s must be a number from %d to %d", what, lo, hi)
			}
			*dst = n
			return ""
		}
	}
	textSet := func(dst *string) func(u *ui, v string) string {
		return func(u *ui, v string) string { *dst = strings.TrimSpace(v); return "" }
	}
	radio := func(key, label string, dst *string, opts []opt, help func(u *ui) string) field {
		return field{key: key, label: label, kind: kRadio, opts: func(*ui) []opt { return opts },
			get: func(*ui) string { return *dst }, set: func(u *ui, v string) string { *dst = v; return "" }, help: help}
	}
	gpuOpts := []opt{{"auto", "auto"}, {"igpu", "iGPU"}, {"egpu", "external GPU"}}

	u.secs = []section{
		{name: "Packages", help: "The operating system part: package sources, base packages, tools, and on Debian the newer kernel, Mesa and firmware from trixie-backports.", fields: []field{
			func() field {
				f := check("kernel_upgrade", "Newest kernel, Mesa, firmware", func(*ui) *bool { return &S.KernelUpgrade }, func(u *ui) string {
					return "Strix Halo needs a recent kernel (6.17 or newer) and a recent Mesa for its GPU. On Debian 13 they come from trixie-backports: the newest kernel, Mesa (the Vulkan driver) and the AMD GPU firmware.\n\nRunning kernel: " + stVal.Render(u.e.HW.Kernel) + "\n\nMeasured on a Ryzen AI Max+ 395: Mesa 26.1 reads prompts 6-23 % faster on Vulkan than Mesa 25.0.\n\nUnticked: the distribution's kernel and Mesa stay.\n\nA new kernel needs a reboot."
				})
				f.reboot = true
				return f
			}(),
			info("Tools", func(*ui) string {
				return "amdgpu_top, radeontop, btop, vulkaninfo, rocminfo, rocm-smi, llama-bench, smartmontools, lm-sensors, fwupd, podman"
			}, func(*ui) string {
				return "Always installed.\n\namdgpu_top / radeontop: GPU load and memory. btop: CPU, memory, processes. vulkaninfo / rocminfo / rocm-smi: what Vulkan and ROCm see. llama-bench: llama.cpp speed tests. smartmontools: disk health. lm-sensors: temperatures. fwupd: firmware updates. podman: containers (your user is set up for rootless containers)."
			}),
		}},
		{name: "GPU memory, kernel", help: "How much RAM the GPU may use, and the IOMMU setting on the kernel command line. Both need a reboot.", fields: []field{
			{key: "gtt_gib", label: "GPU memory (GB)", kind: kNum, step: 4, reboot: true,
				get: func(u *ui) string {
					if S.GTTGiB == "auto" {
						return fmt.Sprintf("%d (auto)", u.gtt())
					}
					return S.GTTGiB
				},
				set: func(u *ui, v string) string {
					v = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "(auto)"))
					if v == "auto" || v == "0" || v == "" {
						S.GTTGiB = "auto"
						return ""
					}
					n, err := strconv.Atoi(v)
					if err != nil || n < 8 || n > u.e.HW.MemGiBInt-2 {
						return fmt.Sprintf("GPU memory must be a number from 8 to %d GB (or 0 / auto)", u.e.HW.MemGiBInt-2)
					}
					S.GTTGiB = strconv.Itoa(n)
					return ""
				},
				help: func(u *ui) string {
					g := u.gtt()
					return fmt.Sprintf("How much of the %.1f GiB RAM the GPU may use. The iGPU has no memory of its own: it uses system RAM. The rest stays with Linux.\n\nYou give GB (GiB); the tool writes the kernel's page limit, GB × 262144 pages of 4 KiB:\n  %d GB → ttm.pages_limit=%s\nin /etc/modprobe.d (not the boot loader).\n\nDefault (auto): all but 4 GB → %s here.\nLeft to the system now: %s.\n\n%s\n\nspace / Enter: edit it, then ←/→ change by 4 GB or type a number (0 = auto), space / Enter done. Needs a reboot.",
						u.e.HW.MemGiB, g, stVal.Render(strconv.Itoa(g*262144)), stVal.Render(gb(hw.AutoGTT(u.e.HW.MemGiBInt))), stVal.Render(fmt.Sprintf("%.1f GB", u.e.HW.MemGiB-float64(g))),
						stWarn.Render("Lower it (for example 112) if programs are killed for lack of memory (OOM)."))
				}},
			func() field {
				f := radio("iommu", "IOMMU", &S.IOMMU, []opt{{"off", "off"}, {"pt", "pt"}, {"default", "kernel default"}}, func(u *ui) string {
					t := "The IOMMU sits between devices and RAM and checks every memory access of a device.\n\n" +
						stOK.Render("off") + "  amd_iommu=off. Fastest: on a Ryzen AI Max+ 395 prompt reading was 0-19 % faster than with pt, writing about the same. The NPU does not work.\n\n" +
						stWarn.Render("pt") + "  iommu=pt (pass-through): devices skip the translation, the IOMMU stays on. The NPU works. GPU inference measured 0-10 % slower than off.\n\n" +
						stDim.Render("kernel default") + "  full IOMMU translation. Not measured here; expect it to be the slowest.\n\nThe tool writes it to the boot loader (GRUB, systemd-boot, Limine). Needs a reboot."
					if S.NPU {
						t += "\n\n" + stWarn.Render("NPU is ticked (Optional): it needs pt, so pt is used.")
					}
					return t
				})
				f.reboot = true
				return f
			}(),
			func() field {
				f := check("skip_cmdline", "Do not edit the boot loader", func(*ui) *bool { return &S.SkipCmdline }, func(*ui) string {
					return "Ticked: the tool never changes the boot loader. It prints the IOMMU parameter for you to add yourself. The GPU memory setting does not need the boot loader (it is in /etc/modprobe.d).\n\nBoot loader found: " + stVal.Render(u.e.HW.Bootloader)
				})
				f.reboot = true
				return f
			}(),
		}},
		{name: "ROCm", help: "AMD's compute stack. llama.cpp's ROCm backend, ComfyUI and vLLM use it; the Vulkan backend works without it.", fields: []field{
			check("rocm", "Install ROCm", func(*ui) *bool { return &S.ROCm }, func(*ui) string {
				return "ROCm is AMD's GPU compute stack (like CUDA). The tool installs AMD's packages for the iGPU (gfx1151) and, when an external GPU is used, for that GPU too.\n\nWithout ROCm: Vulkan only. On a Ryzen AI Max+ 395 Vulkan was as fast or faster for most models; ROCm helps a few models and is needed for ComfyUI and vLLM."
			}),
			{key: "rocm_series", label: "ROCm series", kind: kText, get: func(*ui) string { return S.ROCmSeries }, set: textSet(&S.ROCmSeries), show: func(*ui) bool { return S.ROCm },
				help: func(*ui) string {
					return "latest: the newest ROCm series AMD publishes for Debian, when ROCm is first installed (Apply then keeps the installed series). Or a series such as 10.2 to stay on it.\n\nUpdate installs the newest release of the chosen series."
				}},
			info("Installed", func(*ui) string {
				if v := rocmInstalled(); v != "" {
					return v
				}
				return "not installed"
			}, func(*ui) string {
				return "The ROCm version on this machine now. Update installs the newest release of the series."
			}),
		}},
		{name: "Lemonade, llama.cpp", help: "Lemonade is the model server (the API on the LAN); llama.cpp runs the models inside it.", fields: []field{
			info("Lemonade", func(*ui) string {
				v := lemonade.InstalledVersion()
				if v == "" {
					return "not installed · setup installs the newest"
				}
				return v + " · Update installs the newest"
			}, func(*ui) string {
				return "Lemonade (lemond) serves the models over an OpenAI-compatible API on port " + strconv.Itoa(S.Port) + ".\n\nThe models menu needs Lemonade " + lemonade.MinRegisterVersion + " or newer (it registers model files by path)."
			}),
			radio("listen", "Listen on", &S.Listen, []opt{{"lan", "LAN"}, {"localhost", "this machine only"}}, func(*ui) string {
				return "LAN: other machines on your network reach the API (laptops with OpenCode). Protected by an API key, kept in /etc/default/lemond (root only).\n\nthis machine only: 127.0.0.1, nothing else can connect."
			}),
			{key: "port", label: "Port", kind: kNum, step: 1, get: func(*ui) string { return strconv.Itoa(S.Port) }, set: numSet(&S.Port, 1024, 65535, "the port"),
				help: func(*ui) string {
					return "The API port. 13305 is Lemonade's default; llm-client uses it in the address: http://<server>:13305."
				}},
			info("API key", func(*ui) string {
				if k := lemonade.APIKey(); k != "" {
					return k
				}
				return "none yet (Apply generates it)"
			}, func(*ui) string {
				return "The key other machines need to use the API: llm-client asks for it. It is generated once and kept in " + paths.LemonadeEnv + " (root only). It is also shown in the models menu and printed by: sudo llm-provision key"
			}),
			radio("llamacpp", "llama.cpp", &S.LlamaCpp, []opt{{"source", "build here"}, {"aur", "AUR"}, {"system", "distro"}, {"none", "Lemonade's own"}}, func(*ui) string {
				return "build here (default): the newest upstream release is built on this machine for this machine's GPUs, with ROCm and Vulkan (20-40 minutes); Apply keeps that build, Update builds a newer release. Old builds stay in /opt (point /opt/llama.cpp at one to go back).\n\nAUR / distro: CachyOS packages.\n\nLemonade's own: the llama.cpp Lemonade downloads itself (older; a model without options ran on the old Debian llama.cpp and crashed, PLAN.md decision 12)."
			}),
			{key: "llamacpp_ref", label: "Version", kind: kText, get: func(*ui) string { return S.LlamaCppRef }, set: textSet(&S.LlamaCppRef), show: func(*ui) bool { return S.LlamaCpp == "source" },
				help: func(*ui) string {
					return "latest: the newest release tag (bNNNNN). Or a tag such as b12805 to stay on it.\n\nUpdate rebuilds when a newer tag exists. New model architectures need a new llama.cpp: the models menu says so."
				}},
			info("Installed", func(u *ui) string {
				t := llamacpp.InstalledTag()
				if t == "" {
					t = "not installed"
				}
				return t + " · targets " + llamacpp.Targets(u.env())
			}, func(*ui) string {
				return "The llama.cpp build in use and the GPU types it is built for (HIP targets): gfx1151 is the iGPU; an external GPU adds its own (gfx1201 = RX 9070 XT)."
			}),
			{key: "hip_targets", label: "GPU targets", kind: kText, get: func(*ui) string { return S.HIPTargets }, set: textSet(&S.HIPTargets), show: func(*ui) bool { return S.LlamaCpp == "source" && S.ROCm },
				help: func(*ui) string {
					return "auto: the iGPU plus the external GPU when one is used. Or a list such as gfx1151;gfx1201 (to build for a GPU that is not connected now)."
				}},
			{key: "rollback_history", label: "Rollback history", kind: kNum, step: 1, get: func(*ui) string { return strconv.Itoa(S.RollbackHistory) }, set: numSet(&S.RollbackHistory, 1, 20, "rollback history"),
				help: func(*ui) string {
					return "How far sudo llm-provision rollback can go back: this many llama.cpp builds (about 1 GB each, in /opt), Lemonade versions (with their settings) and copies of each configuration file are kept, the one in use included. The oldest are deleted when the limit is reached."
				}},
			{key: "build_jobs", label: "Build jobs", kind: kText, get: func(*ui) string { return S.BuildJobs }, set: textSet(&S.BuildJobs), show: func(*ui) bool { return S.LlamaCpp == "source" },
				help: func(*ui) string {
					return "auto: one compile job per CPU thread (" + strconv.Itoa(u.e.HW.CPUThreads) + " here). A smaller number leaves the machine usable during the build."
				}},
		}},
		{name: "Optional", help: "Extras, all off unless ticked.", fields: []field{
			check("vllm", "vLLM", func(*ui) *bool { return &S.VLLM }, func(*ui) string {
				return "vLLM: a second model engine, for Hugging Face models in their own format (FP16, FP8, AWQ; not GGUF). It installs Lemonade's vLLM backend (vllm:rocm, about 10 GB to download, 25 GB on disk); its models (marked \"on vLLM\") are chosen in the models menu and run behind the same Lemonade API. Experimental in Lemonade; tested by Lemonade on the Strix Halo iGPU."
			}),
			info("Engines", func(*ui) string { return "Lemonade's engines (iGPU only, see each)" }, func(*ui) string { return engineHelp }),
			engineCheck(S, "gufo", "Gufo: model-specific Strix Halo kernels for a few models: Qwen3.8 27B and Flash-Next, Qwen4 35B-A3B, DeepSeek V4 Flash (and NemoChonk Nano, Inkling 2 Mini). Runs these GGUF models of the catalog as user.gufo@<id> (BENCH in the models menu); Lemonade's own Gufo builds are not added (the same GGUFs run here)."),
			engineCheck(S, "halogen", "Halogen (Peonist, proprietary EULA, free to use): an engine with kernels built for each model, on its own .hgn files. Its two models in the models menu need it: Qwen3.8-Flash-Next (121 GB) and Qwen4-35B-A3B (41 GB). Needs Linux 6.18.4 or newer with CONFIG_HSA_AMD_SVM (Lemonade checks it)."),
			engineCheck(S, "ds4", "DS4 (DwarfStar, antirez): a DeepSeek V4 engine that streams weights from the SSD when they do not fit. It runs only its own GGUFs: the DeepSeek V4 Flash and GLM-5.3-Flash builds in the models menu that fit the iGPU (91-95 GiB) need it."),
			engineCheck(S, "rocmfpx", "ROCm FPX: a llama.cpp fork with the ROCmFP4 / FP6 / FP8 weight formats and MTP drafting. Its ROCmFP4 models in the models menu need it (Qwen3.8-27B, Gemma-4-26B-A4B, Qwen3.6-35B-A3B); it can also run any GGUF of the catalog as user.rocmfpx@<id>."),
			engineCheck(S, "loom", "Loom (AMD, experimental): AMD's HRX runtime serving compiled Loom packages (a .loom program per model plus its unmodified GGUF, from loom-fun on Hugging Face, downloaded by Lemonade). Its models in the models menu need it: Qwen4-35B-A3B UD-Q4_K_XL (39 GB) and UD-Q8_K_XL (65 GB), LFM2.5-24B-A2B (15 GB), Qwen3.5-4B (4 GB). It runs no GGUF of the catalog (a Loom model is a whole package). iGPU only on this machine: Lemonade's Loom picks the Strix Halo iGPU first whenever it is present, so the external GPU is never used, and Loom's arguments cannot name a device. Its context is the one the package sets."),
			engineCheck(S, "strata", "Strata (Niko1221, experimental): a Qwen engine that streams the MoE experts from the SSD, with Strata's bundled Python server and preparation tools. It runs only Lemonade's Strata models of Qwen3.6-35B-A3B and Qwen3.8-Flash-Next; the models menu has Qwen3.8-Flash-Next UD-Q4_K_XL (111 GB) and Qwen3.6-35B-A3B (23 GB). Lemonade downloads them again in its own cache: it refuses a split GGUF registered for Strata, so the catalog's Flash-Next files cannot be used. The first load prepares the model in Lemonade's cache (Flash-Next: a pack of the GGUF and a 5 GB MTP draft download). With the external GPU connected, Lemonade installs Strata's RX 9070 build and sizes its models for the external GPU's 16 GB, so they are expected to be listed as not available (KNOWN_ISSUES.md)."),
			engineCheck(S, "nathanw", "llama.cpp nathanw: a llama.cpp fork tuned for Strix Halo's Vulkan driver (flash attention, quantized KV cache, MoE prefill). Runs any GGUF of the catalog as user.nathanw@<id>."),
			engineCheck(S, "halobox", "llama.cpp Halo Box: a llama.cpp fork for Strix Halo built against its own ROCm runtime. Runs any GGUF of the catalog as user.halobox@<id>."),
			info("Images and video", func(*ui) string { return "ComfyUI and Lemonade's image engines" }, func(*ui) string { return imageHelp }),
			check("comfyui", "  ComfyUI", func(*ui) *bool { return &S.ComfyUI }, func(*ui) string {
				return "ComfyUI: image and video generation with workflows. Installed with the official PyTorch ROCm wheels and the ComfyUI-GGUF node, as a service on 127.0.0.1:8188, and the image MCP server that gives its models to OpenCode and dsh (port " + strconv.Itoa(S.ImageMCPPort) + "). Its models (Image and Video, ComfyUI) are chosen in the models menu: the tool downloads their files into ComfyUI's model folders and installs a tested workflow for each. The models menu's i key moves ComfyUI to the other GPU. Needs ROCm."
			}),
			func() field {
				f := radio("comfyui_gpu", "  ComfyUI GPU", &S.ComfyUIGPU, gpuOpts, func(*ui) string {
					return "auto: the external GPU when one is used (faster for models that fit in its 16 GB), else the iGPU."
				})
				f.show = func(*ui) bool { return S.ComfyUI }
				return f
			}(),
			engineCheck(S, "thenoise", "TheNoise (Lemonade's own diffusion engine, made for Strix Halo and other ROCm GPUs): image, image editing and video models from Lemonade's registry (Z-Image-Turbo, FLUX.2 Klein, Qwen-Image 2.1, Krea, Wan 2.2, LTX ...). Its models (Image and Video, Lemonade TheNoise) are chosen in the models menu; Lemonade downloads and runs them, and its API and MCP server give them to the clients."),
			engineCheck(S, "sd-cpp", "stable-diffusion.cpp (Lemonade's sd-cpp backend, ROCm): image models from Lemonade's registry in GGUF and safetensors (Z-Image-Turbo, FLUX.2 Klein, Qwen-Image, SDXL ...). Its models (Image, Lemonade stable-diffusion.cpp) are chosen in the models menu; Lemonade downloads and runs them."),
			check("dsh", "dsh (DeepSeek Harness)", func(*ui) *bool { return &S.DSH }, func(*ui) string {
				return "DeepSeek Harness: a coding agent with a web UI, for the browsers on your LAN (http://<server>:" + strconv.Itoa(S.DSHPort) + ").\n\nInstalled in /opt: Node.js 24 (official nodejs.org tarball, sha256 checked) and dsh from its newest GitHub release. Runs as a service under your user (the sudo user); its data and workspaces stay in ~/dsh.\n\nIt uses the Lemonade models (vision models and the vision routers take images) and Lemonade's MCP tools (voice, speech to text, images). Update installs the newest Node.js 24 and dsh release.\n\nSign in once with the link the service prints (journalctl -u llm-dsh | grep 'dsh web')."
			}),
			{key: "dsh_port", label: "  dsh port", kind: kNum, step: 1, get: func(*ui) string { return strconv.Itoa(S.DSHPort) }, set: numSet(&S.DSHPort, 1024, 65535, "the port"), show: func(*ui) bool { return S.DSH },
				help: func(*ui) string { return "The port of the dsh web UI on the LAN address. Default 3080." }},
			func() field {
				f := check("npu", "NPU", func(*ui) *bool { return &S.NPU }, func(*ui) string {
					return "The NPU (XDNA 2) is a small, low-power AI accelerator next to the GPU. This installs Lemonade's NPU backend (FastFlowLM, which brings its own runtime); its models (marked \"on the NPU\") are chosen in the models menu. Its driver needs the IOMMU, so this sets IOMMU to pt (GPU inference measured 0-10 % slower than off). Needs a reboot; run setup again after it to finish."
				})
				f.reboot = true
				return f
			}(),
			check("earlyoom", "earlyoom", func(*ui) *bool { return &S.EarlyOOM }, func(*ui) string {
				return "earlyoom kills the largest process when memory runs out, before the kernel's own OOM killer freezes the machine. Useful with big models near the memory limit."
			}),
			check("zram", "zram swap", func(*ui) *bool { return &S.Zram }, func(*ui) string {
				return "A small compressed swap in RAM (Debian). It gives a little headroom when memory is tight."
			}),
		}},
		{name: "Storage", help: "The disks. Models go on the system disk or on a second disk (chosen per model in the models menu).", fields: u.storageFields()},
		{name: "External GPU", help: "A GPU in an OcuLink / Thunderbolt dock (for example an RX 9070 XT).", fields: u.dgpuFields()},
		{name: "Hardening", help: "Network protection, both off unless ticked.", fields: []field{
			check("firewall", "Firewall", func(*ui) *bool { return &S.Firewall }, func(*ui) string {
				return "nftables rules: drop all incoming connections except ssh and the Lemonade API, and those only from your LAN. After applying, you must confirm within 30 seconds that you are still connected, otherwise the rules are removed again (so you cannot lock yourself out)."
			}),
			{key: "lan_cidr", label: "  LAN", kind: kText, get: func(*ui) string { return S.LANCIDR }, set: textSet(&S.LANCIDR), show: func(*ui) bool { return S.Firewall },
				help: func(u *ui) string {
					l, src := harden.LAN(u.env())
					return "auto: the network of the default route (" + stVal.Render(l) + ", " + src + "). Or networks separated by commas, for example 192.168.1.0/24,10.0.0.0/24, to also allow another network."
				}},
			info("  Open ports", func(*ui) string {
				t := "ssh, " + strconv.Itoa(S.Port) + " (Lemonade API)"
				if S.DSH {
					t += ", " + strconv.Itoa(S.DSHPort) + " (dsh)"
				}
				return t
			}, func(*ui) string {
				return "With the firewall on, only these ports can be reached, and only from the LAN."
			}),
			check("ssh_harden", "SSH hardening", func(*ui) *bool { return &S.SSHHarden }, func(*ui) string {
				return "Key-only login (no passwords), no root login, a new random port, and only the listed users may log in.\n\nDone in two steps so you cannot lock yourself out: the new port opens beside the old one; run setup again from a session on the new port and the old one closes."
			}),
			{key: "ssh_users", label: "  Extra users", kind: kText, get: func(*ui) string { return S.SSHUsers }, set: textSet(&S.SSHUsers), show: func(*ui) bool { return S.SSHHarden },
				help: func(*ui) string {
					return "Users besides you (the sudo user) who may log in over ssh, separated by commas. root is never allowed."
				}},
			info("  SSH port now", func(*ui) string { return strings.Join(harden.SSHPorts(), ", ") }, func(*ui) string {
				return "The port(s) sshd listens on now. With SSH hardening a random new port is chosen and shown after Apply."
			}),
		}},
		{name: "Review and apply", review: true, help: "Everything Apply will do, in order. Apply asks \"proceed y/n\" first."},
	}
}

func (u *ui) storageFields() []field {
	S := &u.s
	f := []field{
		info("System disk", func(u *ui) string {
			for _, d := range u.e.HW.Disks {
				if d.Role == "system" {
					return fmt.Sprintf("%s · %d GB · %s · %d GB free", d.Model, d.SizeGB, storage.RootFS(), sys.FreeGiB("/"))
				}
			}
			return fmt.Sprintf("%s · %d GB free", storage.RootFS(), sys.FreeGiB("/"))
		}, func(*ui) string {
			return "The disk Linux runs from. Models on it go to " + paths.ModelsDir + "."
		}),
	}
	if len(u.otherDisks()) == 0 {
		return append(f, info("Second disk", func(*ui) string { return "none found" }, func(*ui) string {
			return "No second disk was found. To add one: power off, fit the disk, start the machine and run setup again: it shows here."
		}), u.reserveField())
	}
	opts := func(u *ui) []opt {
		l := []opt{{"ask", "not decided"}, {"none", "no"}}
		for _, d := range u.otherDisks() {
			lab := "yes"
			if len(u.otherDisks()) > 1 {
				lab = "yes: " + d.Model
			}
			l = append(l, opt{d.ByID, lab})
		}
		return l
	}
	f = append(f,
		info("Second disk", func(u *ui) string {
			d := u.otherDisks()[0]
			fs, label, used := storage.Describe(d.ByID)
			t := fmt.Sprintf("%s · %d GB · ", d.Model, d.SizeGB)
			if fs == "" {
				return t + "blank"
			}
			t += fs
			if label != "" {
				t += fmt.Sprintf(", label %q", label)
			}
			if used != "" {
				t += ", " + used
			}
			return t
		}, func(*ui) string {
			return "A disk besides the system disk. Used as extra storage: it is mounted at one folder with models/ and containers/ in it. Nothing is moved onto it: in the models menu every model has its own disk (d)."
		}),
		field{key: "data_disk", label: "Use it", kind: kRadio, opts: opts, get: func(*ui) string { return S.DataDisk },
			set: func(u *ui, v string) string { S.DataDisk = v; return "" },
			help: func(*ui) string {
				return "yes: the disk becomes extra storage at " + S.DataMount + ".\nno: it is not touched.\n\nThis needs a decision before Apply (the section shows " + stWarn.Render("!") + " until then)."
			}},
		field{key: "data_format", label: "Filesystem", kind: kRadio, show: func(u *ui) bool { return u.chosenDisk() != "" && u.chosenFS() != "" },
			opts: func(u *ui) []opt {
				fs := u.chosenFS()
				return []opt{{"ask", "not decided"}, {"keep", "keep " + fs}, {"format", "format it"}}
			},
			get: func(*ui) string { return S.DataFormat }, set: func(u *ui, v string) string { S.DataFormat = v; return "" },
			help: func(u *ui) string {
				return "The disk already has a " + u.chosenFS() + " filesystem.\n\nkeep: it is mounted as it is; the files on it stay.\nformat: " + stBad.Render("everything on it is erased") + "; you choose ext4 or btrfs below. y on the review is the confirmation."
			}},
		field{key: "data_fs", label: "New filesystem", kind: kRadio,
			show: func(u *ui) bool { return u.chosenDisk() != "" && (u.chosenFS() == "" || S.DataFormat == "format") },
			opts: func(*ui) []opt {
				return []opt{{"auto", "like the system disk (" + storage.RootFS() + ")"}, {"btrfs", "btrfs"}, {"ext4", "ext4"}}
			},
			get: func(*ui) string { return S.DataFS }, set: func(u *ui, v string) string { S.DataFS = v; return "" },
			help: func(*ui) string {
				return "ext4: the classic Linux filesystem, simple and fast.\nbtrfs: snapshots and checksums; it can compress.\n\nModel files are written once and then only read, so both read them at about the same speed. Default: the same as the system disk (" + storage.RootFS() + ")."
			}},
		field{key: "data_mount", label: "Mounted at", kind: kText, show: func(u *ui) bool { return u.chosenDisk() != "" },
			get: func(*ui) string { return S.DataMount },
			set: func(u *ui, v string) string {
				if !strings.HasPrefix(strings.TrimSpace(v), "/") {
					return "the mount point must be an absolute path"
				}
				S.DataMount = strings.TrimSpace(v)
				return ""
			},
			help: func(*ui) string {
				return "The folder the disk is mounted at, with models/ and containers/ in it. It must not exist yet: the tool stops rather than mount over files. Default /opt/llm."
			}},
		u.reserveField(),
	)
	return f
}

func (u *ui) reserveField() field {
	S := &u.s
	return field{key: "reserve_gb", label: "Reserve per disk (GB)", kind: kNum, step: 5, get: func(*ui) string { return strconv.Itoa(S.ReserveGB) },
		set: func(u *ui, v string) string {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 0 || n > 10000 {
				return "the reserve is a number of GB (0 to 10000)"
			}
			S.ReserveGB = n
			return ""
		},
		help: func(*ui) string {
			return "Space kept free on each disk, so the system and other files never run out. The models menu refuses a model that would use it (it can be changed there too, r)."
		}}
}

func (u *ui) dgpuFields() []field {
	S := &u.s
	f := []field{info("Found", func(u *ui) string {
		if !u.dgpuFound() {
			return "no external GPU connected"
		}
		g := u.e.HW.DGPUs[0]
		t := u.dgpuName()
		if g.GFX != "" {
			t += " (" + g.GFX + ")"
		}
		if g.VRAMGiB > 0 {
			t += fmt.Sprintf(" · %.0f GiB", g.VRAMGiB)
		}
		return t
	}, func(u *ui) string {
		if !u.dgpuFound() {
			return "No external GPU is connected now. To add one: power off, switch the dock on first, then the PC; run setup again and it shows here with what it needs (power management off, ROCm for it, a llama.cpp build for it, the GPU order)."
		}
		return "The GPU found besides the iGPU. A cold boot is needed with the dock: power off, dock on first, then the PC (a warm reboot can hang with the dock)."
	})}
	f = append(f,
		field{key: "egpu", label: "Use it", kind: kRadio, reboot: true,
			opts: func(*ui) []opt {
				return []opt{{"auto", "when connected"}, {"yes", "always"}, {"no", "never"}}
			},
			get: func(*ui) string { return S.EGPU }, set: func(u *ui, v string) string { S.EGPU = v; return "" },
			help: func(*ui) string {
				return "when connected (default): set up the external GPU when it is found.\nalways: set it up even when it is not connected now.\nnever: ignore it (it is still visible to Vulkan)."
			}},
		field{key: "gpu_first", label: "First GPU", kind: kRadio, show: func(u *ui) bool { return u.dgpuFound() || S.EGPU == "yes" },
			opts: func(u *ui) []opt {
				return []opt{{"igpu", "Radeon 8060S (iGPU)"}, {"egpu", sys.OrStr(u.dgpuName(), "external GPU")}}
			},
			get: func(*ui) string { return S.GPUFirst }, set: func(u *ui, v string) string { S.GPUFirst = v; return "" },
			help: func(*ui) string {
				return "The GPU that is device 0 (Vulkan0, ROCm0). The model settings name GPUs by number, so the order decides where a model runs.\n\niGPU first (default): big models stay on the 120 GB GPU whether the dock is connected or not; the tool puts a model on both GPUs only when it does not fit on one.\n\nThe order is set at every boot by the llm-gpu-order service."
			}},
		info("It sets", func(u *ui) string {
			if !u.env().HW.HaveDGPU {
				return "-"
			}
			return "power management off · ROCm for " + strings.Join(u.e.HW.DGPUGFX(), ",") + " · llama.cpp built for it"
		}, func(*ui) string {
			return "For an external GPU setup also writes amdgpu runpm=0 (power management off: without it an RX 9070 XT did not work over OcuLink), installs the ROCm package for its GPU type and builds llama.cpp for it. Needs a reboot."
		}),
		field{key: "igpu_ids", label: "iGPU device ids", kind: kText, get: func(*ui) string { return S.IGPUIDs },
			set: func(u *ui, v string) string { S.IGPUIDs = strings.TrimSpace(v); return "" },
			help: func(*ui) string {
				return "The PCI device id(s) of the Strix Halo iGPU (hex, vendor 1002). Every other AMD GPU counts as the external GPU. 1586 = Radeon 8060S (Ryzen AI Max+ 395)."
			}},
	)
	return f
}

// ---- the review ----

func (u *ui) review() []string {
	e := u.env()
	S := u.s
	R := stWarn.Render(" ↻")
	var l []string
	add := func(t string) { l = append(l, fmt.Sprintf("  %2d  %s", len(l)+1, t)) }
	kept := stDim.Render(" (installed: kept; Update takes newer ones)")
	if v := sys.Out("dpkg-query", "-W", "-f=${Version}", "linux-image-amd64"); S.KernelUpgrade && strings.Contains(v, "bpo") {
		add("kernel, Mesa and firmware from trixie-backports" + kept)
	} else if S.KernelUpgrade {
		add("newer kernel, Mesa and firmware (trixie-backports)" + R)
	} else {
		add("keep the distribution's kernel and Mesa")
	}
	add("base packages and tools")
	io := map[string]string{"off": "amd_iommu=off", "pt": "iommu=pt", "default": "kernel default"}[S.IOMMU]
	if S.NPU {
		io = "iommu=pt (for the NPU)"
	}
	add(fmt.Sprintf("GPU memory %d GB (ttm.pages_limit=%d), IOMMU %s", u.gtt(), u.gtt()*262144, io) + R)
	switch d := u.chosenDisk(); {
	case d == "":
		add("storage: the system disk only")
	case u.chosenFS() == "" || S.DataFormat == "format":
		add(stBad.Render("format") + fmt.Sprintf(" the second disk (%s), mount at %s (models/, containers/)", map[string]string{"auto": storage.RootFS()}[S.DataFS]+map[bool]string{true: S.DataFS, false: ""}[S.DataFS != "auto"], S.DataMount))
	default:
		add(fmt.Sprintf("second disk: keep its %s filesystem, mount at %s (models/, containers/)", u.chosenFS(), S.DataMount))
	}
	if have := sys.StateGet("rocm_series"); S.ROCm && have != "" && (S.ROCmSeries == "latest" || S.ROCmSeries == have) {
		add("ROCm " + have + " for " + llamacpp.Targets(e) + kept)
	} else if S.ROCm {
		add("ROCm (" + S.ROCmSeries + ") for " + llamacpp.Targets(e))
	} else {
		add("no ROCm (Vulkan only)")
	}
	lem := "Lemonade (newest)"
	if v := sys.Out("dpkg-query", "-W", "-f=${Version}", "lemonade-server"); v != "" {
		lem = "Lemonade " + v + " kept"
	}
	add(fmt.Sprintf("%s, %s, port %d, API key", lem, map[string]string{"lan": "LAN", "localhost": "this machine only"}[S.Listen], S.Port))
	tag := llamacpp.InstalledTag()
	switch {
	case S.LlamaCpp != "source":
		add("llama.cpp: " + S.LlamaCpp)
	case tag != "" && (S.LlamaCppRef == "latest" || S.LlamaCppRef == tag) && sys.StateGet("llamacpp_targets") == llamacpp.Targets(e):
		add("llama.cpp " + tag + " for " + llamacpp.Targets(e) + " + Vulkan" + kept)
	case tag != "" && S.LlamaCppRef == "latest":
		add("llama.cpp " + tag + " built again for " + llamacpp.Targets(e) + " + Vulkan" + stDim.Render("  20-40 min"))
	default:
		add("llama.cpp " + S.LlamaCppRef + " built here for " + llamacpp.Targets(e) + " + Vulkan" + stDim.Render("  20-40 min"))
	}
	if e.HW.HaveDGPU {
		first := "iGPU"
		if S.GPUFirst == "egpu" {
			first = sys.OrStr(u.dgpuName(), "external GPU")
		}
		add("external GPU: power management off, " + first + " first" + R)
	}
	var opt []string
	for _, x := range []struct {
		on bool
		n  string
	}{{S.VLLM, "vLLM"}, {S.ComfyUI, "ComfyUI"}, {S.DSH, "dsh (port " + strconv.Itoa(S.DSHPort) + ")"}, {S.NPU, "NPU"}, {S.EarlyOOM, "earlyoom"}, {S.Zram, "zram"}} {
		if x.on {
			opt = append(opt, x.n)
		}
	}
	for _, n := range S.Engines {
		x, _ := config.EngineByName(n)
		opt = append(opt, "engine "+x.Backend)
	}
	if len(opt) > 0 {
		add("optional: " + strings.Join(opt, ", "))
	}
	var h []string
	if S.Firewall {
		h = append(h, "firewall")
	}
	if S.SSHHarden {
		h = append(h, "ssh hardening")
	}
	if len(h) > 0 {
		add("hardening: " + strings.Join(h, ", "))
	}
	l = append(l, "", stDim.Render("  Models are not part of setup: after the reboot run llm-provision models."))
	if u.rebootPending() {
		l = append(l, stWarn.Render("  A reboot is needed afterwards (↻)."))
	}
	if u.applied != nil {
		if ch := config.Changes(*u.applied, u.s); len(ch) > 0 {
			l = append(l, "", stHead.Render("  Changed since the last setup:"))
			for _, c := range ch {
				if !strings.HasPrefix(c, "model ") {
					l = append(l, "    "+c)
				}
			}
		}
	}
	return l
}

// ---- keys ----

func (u *ui) Init() tea.Cmd { return nil }

func (u *ui) visible() []int {
	var l []int
	for i, f := range u.secs[u.sec].fields {
		if f.show == nil || f.show(u) {
			l = append(l, i)
		}
	}
	return l
}

func (u *ui) curField() (*field, bool) {
	if u.focus != focFields {
		return nil, false
	}
	v := u.visible()
	if u.fld < 0 || u.fld >= len(v) {
		return nil, false
	}
	return &u.secs[u.sec].fields[v[u.fld]], true
}

// edit opens a field (space / Enter). A check box flips at once. An option or number field enters edit mode: the
// arrows change the value, space / Enter keep it, Esc cancels. A text field opens for typing.
func (u *ui) edit(f *field) {
	switch f.kind {
	case kCheck:
		if f.flip != nil {
			f.flip(u)
			break
		}
		p := f.on(u)
		*p = !*p
	case kInfo:
		u.msg = "information only; the help panel explains it"
	case kText:
		u.editing = f
		u.input.SetValue(f.get(u))
		u.input.CursorEnd()
		u.input.Focus()
		u.md = mdInput
	case kRadio, kNum:
		u.editing, u.md, u.fresh = f, mdEdit, true
		u.editVal = strings.TrimSpace(strings.TrimSuffix(f.get(u), "(auto)"))
	}
}

// step changes the value being edited: the next / previous option, or the number by its step.
func (u *ui) step(d int) {
	f := u.editing
	u.fresh = false
	if f.kind == kRadio {
		o := f.opts(u)
		i := 0
		for j, x := range o {
			if x.val == u.editVal {
				i = j
			}
		}
		u.editVal = o[(i+d+len(o))%len(o)].val
		return
	}
	n := sys.Atoi(u.editVal)
	if n+d*f.step >= 0 {
		u.editVal = strconv.Itoa(n + d*f.step)
	}
}

func (u *ui) keyEdit(k tea.KeyMsg) {
	switch s := k.String(); {
	case s == "left" || s == "down" || s == "h" || s == "j":
		u.step(-1)
	case s == "right" || s == "up" || s == "l" || s == "k":
		u.step(1)
	case s == " " || s == "enter":
		u.md = mdNone
		u.msg = u.editing.set(u, u.editVal)
	case s == "esc":
		u.md = mdNone
	case s == "backspace" && u.editing.kind == kNum:
		if r := []rune(u.editVal); len(r) > 0 {
			u.editVal = string(r[:len(r)-1])
		}
		u.fresh = false
	case len(s) == 1 && s[0] >= '0' && s[0] <= '9' && u.editing.kind == kNum:
		if u.fresh {
			u.editVal = ""
		}
		u.editVal += s
		u.fresh = false
	}
}

func (u *ui) startApply() {
	if n := u.needsChoice(); n != "" {
		u.msg = n
		for i, s := range u.secs {
			if s.name == "Storage" {
				u.sec, u.focus, u.fld = i, focFields, 0
			}
		}
		return
	}
	for i, s := range u.secs {
		if s.review {
			u.sec = i
		}
	}
	u.md = mdConfirmApply
}

func (u *ui) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch k := msg.(type) {
	case tea.WindowSizeMsg:
		u.w, u.h = k.Width, k.Height
		return u, nil
	case tea.KeyMsg:
		s := k.String()
		if s == "ctrl+c" {
			u.action = ""
			return u, tea.Quit
		}
		switch u.md {
		case mdEdit:
			u.keyEdit(k)
			return u, nil
		case mdInput:
			switch k.Type {
			case tea.KeyEnter:
				u.md = mdNone
				u.msg = u.editing.set(u, u.input.Value())
				return u, nil
			case tea.KeyEsc:
				u.md = mdNone
				return u, nil
			}
			var c tea.Cmd
			u.input, c = u.input.Update(msg)
			return u, c
		case mdConfirmApply:
			switch s {
			case "y":
				u.action = "apply"
				return u, tea.Quit
			case "n":
				u.action = "abort"
				return u, tea.Quit
			case "esc":
				u.md = mdNone
			}
			return u, nil
		case mdConfirmUpdate:
			switch s {
			case "y":
				u.action = "update"
				return u, tea.Quit
			case "n", "esc":
				u.md = mdNone
			}
			return u, nil
		case mdQuit:
			switch s {
			case "a":
				u.md = mdNone
				u.startApply()
			case "d":
				u.action = ""
				return u, tea.Quit
			case "esc", "n":
				u.md = mdNone
			}
			return u, nil
		}
		u.msg = ""
		f, haveField := u.curField()
		switch s {
		case "q":
			if len(u.edited()) > 0 {
				u.md = mdQuit
				return u, nil
			}
			return u, tea.Quit
		case "a":
			u.startApply()
		case "u":
			u.pressUpdate()
		case "tab":
			u.focus = map[int]int{focSecs: focFields, focFields: focApply, focApply: focUpdate, focUpdate: focQuit, focQuit: focSecs}[u.focus]
			if u.focus == focFields {
				u.fld = 0
				if len(u.visible()) == 0 {
					u.focus = focApply
				}
			}
		case "shift+tab":
			u.focus = map[int]int{focSecs: focQuit, focFields: focSecs, focApply: focFields, focUpdate: focApply, focQuit: focUpdate}[u.focus]
		case "esc":
			u.focus = focSecs
		case "up", "k":
			switch u.focus {
			case focSecs:
				if u.sec > 0 {
					u.sec--
				}
			case focFields:
				if u.fld > 0 {
					u.fld--
				}
			default:
				u.focus = focSecs
			}
		case "down", "j":
			switch u.focus {
			case focSecs:
				if u.sec < len(u.secs)-1 {
					u.sec++
				}
			case focFields:
				if u.fld < len(u.visible())-1 {
					u.fld++
				} else {
					u.focus = focApply
				}
			}
		case "left", "h":
			switch {
			case u.focus == focFields:
				u.focus = focSecs
			case u.focus == focUpdate || u.focus == focQuit:
				u.focus--
			}
		case "right", "l":
			switch {
			case u.focus == focSecs:
				if u.secs[u.sec].review {
					u.startApply()
				} else if len(u.visible()) > 0 {
					u.focus, u.fld = focFields, 0
				}
			case u.focus == focApply || u.focus == focUpdate:
				u.focus++
			}
		case " ", "x":
			if haveField {
				u.edit(f)
			} else if u.focus == focSecs && !u.secs[u.sec].review && len(u.visible()) > 0 {
				u.focus, u.fld = focFields, 0
			}
		case "enter":
			switch u.focus {
			case focSecs:
				if u.secs[u.sec].review {
					u.startApply()
				} else if len(u.visible()) > 0 {
					u.focus, u.fld = focFields, 0
				}
			case focFields:
				if haveField {
					u.edit(f)
				}
			case focApply:
				u.startApply()
			case focUpdate:
				u.pressUpdate()
			case focQuit:
				if len(u.edited()) > 0 {
					u.md = mdQuit
					return u, nil
				}
				return u, tea.Quit
			}
		default:
			if len(s) == 1 && s[0] >= '1' && s[0] <= '9' && int(s[0]-'1') < len(u.secs) {
				u.sec, u.focus = int(s[0]-'1'), focSecs
			}
		}
		if u.fld >= len(u.visible()) {
			u.fld = max(len(u.visible())-1, 0)
		}
	}
	return u, nil
}

func (u *ui) pressUpdate() {
	if len(u.edited()) > 0 {
		u.msg = "Update uses the saved settings: apply or discard your changes first"
		return
	}
	u.md = mdConfirmUpdate
}

// ---- drawing ----

func fitW(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if lipgloss.Width(s) > n {
		s = ansi.Truncate(s, n, "…")
	}
	return s + strings.Repeat(" ", n-lipgloss.Width(s))
}

func hl(n int) string { return strings.Repeat("─", max(n, 0)) }

func seg(title string, n int) string {
	if n < 4 {
		return hl(n)
	}
	t := fitW(title, min(lipgloss.Width(title), n-3))
	return "─ " + t + " " + hl(n-3-lipgloss.Width(t))
}

func wrap(text string, n int) []string {
	return strings.Split(lipgloss.NewStyle().Width(max(n, 10)).Render(text), "\n")
}

func (u *ui) secMark(i int) string {
	s := u.secs[i]
	if s.review {
		return " "
	}
	if s.name == "Storage" && u.needsChoice() != "" {
		return stWarn.Render("!")
	}
	since := u.sinceApplied()
	changed, reboot := false, false
	for _, f := range s.fields {
		if f.key == "" {
			continue
		}
		if u.applied == nil || since[f.key] {
			changed = true
			if f.reboot {
				reboot = true
			}
		}
	}
	switch {
	case reboot && u.applied != nil:
		return stWarn.Render("↻")
	case u.applied == nil:
		return stDim.Render("·")
	case changed:
		return stVal.Render("*")
	}
	return stOK.Render("✓")
}

func (u *ui) secLines(w, h int) []string {
	var l []string
	for i, s := range u.secs {
		name := s.name
		if s.review {
			l = append(l, "")
			name = "▸ " + name
		}
		t := fmt.Sprintf(" %s %s", u.secMark(i), name)
		switch {
		case i == u.sec && u.focus == focSecs:
			t = stKey.Render("▶") + lipgloss.NewStyle().Background(curBG).Render(fitW(t, w-1))
		case i == u.sec:
			t = stKey.Render("›") + stHead.Render(fitW(t, w-1))
		default:
			t = " " + t
		}
		l = append(l, t)
	}
	for len(l) < h {
		l = append(l, "")
	}
	return l[:h]
}

func (u *ui) widget(f *field, focused bool) string {
	hiOpt := func(t string, sel bool) string {
		if sel && focused {
			return stFocus.Render(t)
		}
		if sel {
			return stOK.Render(t)
		}
		return t
	}
	switch f.kind {
	case kCheck:
		t := "[ ]"
		if *f.on(u) {
			t = "[x]"
		}
		if focused {
			return stFocus.Render(t)
		}
		if *f.on(u) {
			return stOK.Render(t)
		}
		return stDim.Render(t)
	case kRadio:
		editing := u.md == mdEdit && u.editing == f
		cur := f.get(u)
		if editing {
			cur = u.editVal
		}
		var p []string
		for _, o := range f.opts(u) {
			mark := "( )"
			sel := o.val == cur
			if sel {
				mark = "(•)"
			}
			p = append(p, hiOpt(mark+" "+o.label, sel))
		}
		if editing {
			return stKey.Render("◀ ") + strings.Join(p, "  ") + stKey.Render(" ▶")
		}
		return strings.Join(p, "  ")
	case kNum, kText:
		t := "[ " + f.get(u) + " ]"
		if u.md == mdEdit && u.editing == f {
			return stKey.Render("◀ ") + stFocus.Render("[ "+u.editVal+"▏]") + stKey.Render(" ▶")
		}
		if focused {
			return stFocus.Render(t)
		}
		return stVal.Render(t)
	}
	return stDim.Render(f.get(u))
}

func (u *ui) midLines(w, h int) []string {
	s := u.secs[u.sec]
	var l []string
	if s.review {
		l = append(l, "", stHead.Render("  Apply will do this, in order:"), "")
		l = append(l, u.review()...)
		switch u.md {
		case mdConfirmApply:
			l = append(l, "", stKey.Render("  Proceed with the installation?  y / n")+stDim.Render("   (n aborts; Esc goes back)"))
		default:
			l = append(l, "", stDim.Render("  Enter / a: apply"))
		}
	} else {
		l = append(l, "")
		lw := 24
		for i, idx := range u.visible() {
			f := &s.fields[idx]
			foc := u.focus == focFields && i == u.fld
			lab := fitW(f.label, lw)
			if f.reboot && u.applied != nil && u.sinceApplied()[f.key] {
				lab = fitW(f.label+" ↻", lw)
			}
			row := " " + lab + u.widget(f, foc)
			if foc {
				row = stKey.Render("▶") + row
			} else {
				row = " " + row
			}
			l = append(l, row)
		}
	}
	if u.md == mdConfirmUpdate {
		l = append(l, "", stKey.Render("  Update the system now (OS packages, ROCm, Lemonade, llama.cpp)?  y / n"))
	}
	if u.md == mdQuit {
		l = append(l, "", "  The changes are not applied yet.   "+stKey.Render("a")+" apply   "+stKey.Render("d")+" discard and quit   "+stKey.Render("Esc")+" back")
	}
	for len(l) < h {
		l = append(l, "")
	}
	return l[:h]
}

func (u *ui) help() (string, string) {
	switch u.md {
	case mdConfirmApply:
		return "Help: APPLY", "y: the settings are saved in the config file, the menu closes and the installation runs (the output scrolls in the terminal): what the settings changed, and the parts that are missing. Installed parts keep their version (Update takes new versions). At the end it asks whether to reboot or shut down.\n\nn: abort; nothing is saved or changed.\n\nEsc: back to the sections."
	case mdConfirmUpdate:
		return "Help: UPDATE", "y: the menu closes and the update runs: OS packages and kernel, ROCm, Lemonade and llama.cpp (rebuilt when a newer release exists), the tools, and vLLM, the NPU backend, ComfyUI and dsh when they are ticked. Apply never takes new versions; only Update does. Models are updated in the models menu (Update)."
	}
	switch u.focus {
	case focApply:
		return "Help: APPLY", "Sets up what you changed and installs what is missing; installed parts keep their version (Update takes new versions). Shows the review (everything Apply will do) and asks proceed y/n. A section that needs a decision (!) must be decided first."
	case focUpdate:
		return "Help: UPDATE", "Updates the installed system to the newest versions: OS packages and kernel, ROCm, Lemonade, llama.cpp, the tools, and the ticked optional parts (vLLM, NPU, ComfyUI, dsh). It uses the saved settings and changes nothing else; Apply sets up your changes."
	case focQuit:
		return "Help: QUIT", "Leave setup. With changes that are not applied it asks: apply, discard, or go back."
	case focFields:
		if f, ok := u.curField(); ok && f.help != nil {
			return "Help: " + strings.ToUpper(strings.TrimSpace(f.label)), f.help(u)
		}
	}
	s := u.secs[u.sec]
	t := s.help
	if !s.review {
		t += "\n\n" + stKey.Render("→") + " / " + stKey.Render("Enter") + " into the section, " + stKey.Render("←") + " back here. On a field: " + stKey.Render("space") + " / " + stKey.Render("Enter") + " ticks a box or edits the field (then ←/→ change it, space / Enter done, Esc cancel)."
	}
	t += "\n\n" + stDim.Render("Marks: ✓ set up · * changed · ↻ needs a reboot · ! needs a decision · · not set up yet")
	return "Help: " + strings.ToUpper(s.name), t
}

func (u *ui) footer() []string {
	btn := func(f int, t string) string {
		if u.focus == f {
			return stButton.Render(t)
		}
		return stText.Render(t)
	}
	f1 := btn(focApply, "[ Apply ]") + "  " + btn(focUpdate, "[ Update ]") + "  " + btn(focQuit, "[ Quit ]") + "    "
	var p []string
	if n := len(u.edited()); n > 0 {
		p = append(p, stVal.Render(fmt.Sprintf("%d setting(s) changed", n)))
	}
	if u.applied == nil {
		p = append(p, stOK.Render("first setup"))
	}
	if n := u.needsChoice(); n != "" {
		p = append(p, stWarn.Render(n))
	}
	if u.rebootPending() {
		p = append(p, stWarn.Render("needs a reboot"))
	}
	if len(p) == 0 {
		f1 += stDim.Render("No pending changes")
	} else {
		f1 += stDim.Render("Pending: ") + strings.Join(p, stDim.Render(" · "))
	}
	f2 := stWarn.Render(u.msg)
	if u.md == mdEdit {
		t := "←/→ change"
		if u.editing.kind == kNum {
			t += " · digits type a number"
		}
		f2 = stHead.Render("Editing "+strings.TrimSpace(u.editing.label)+": ") + stDim.Render(t+" · space / Enter done · Esc cancel")
	}
	if u.md == mdInput {
		f2 = stHead.Render(strings.TrimSpace(u.editing.label)+": ") + u.input.View() + stDim.Render("   Enter set · Esc cancel")
	}
	k := func(key, t string) string { return stKey.Render(key) + " " + stDim.Render(t) }
	f3 := strings.Join([]string{k("↑↓", "move"), k("→", "into a section"), k("←", "back to the sections"), k("space / Enter", "tick or edit"), k("Tab", "buttons"),
		k("1-9", "section"), k("a", "apply"), k("u", "update"), k("q", "quit")}, stDim.Render(" · "))
	return []string{f1, f2, f3}
}

func (u *ui) View() string {
	if u.action != "" {
		return ""
	}
	w, h := u.w, u.h
	if w == 0 {
		w, h = 140, 44
	}
	if w < 90 || h < 24 {
		return fmt.Sprintf("The terminal is %dx%d; setup needs at least 90x24. Make the window larger (q quits).", w, h)
	}
	B := stBorder.Render
	inner := w - 2
	lw := 24
	side := w >= 128
	rw := 0
	if side {
		rw = min(60, max(44, inner/3))
	}
	mw := inner - lw - 1
	if side {
		mw -= rw + 1
	}
	bodyH := h - 8
	ht, htext := u.help()
	hwInfo := fmt.Sprintf(" %s · %.1f GiB RAM · %s", u.e.HW.CPUModel, u.e.HW.MemGiB, "Radeon 8060S")
	if u.dgpuFound() {
		hwInfo += " · " + u.dgpuName()
	}
	hwInfo += fmt.Sprintf(" · %s %s · %d disk(s)", u.e.HW.OSID, u.e.HW.OSVersion, len(u.e.HW.Disks))
	out := []string{B("┌") + stTitle.Render(" llm-provision ") + B("─ ") + stHead.Render("Setup") + " " + B(hl(inner-23)+"┐"),
		B("│") + fitW(hwInfo, inner) + B("│")}
	midTitle := stTitle.Render(u.secs[u.sec].name)
	helpLines := func(width, height int) []string {
		l := wrap(htext, width-2)
		for i := range l {
			l[i] = " " + l[i]
		}
		if len(l) > height {
			l = append(l[:height-1], stDim.Render(" … (a larger window shows more)"))
		}
		for len(l) < height {
			l = append(l, "")
		}
		return l
	}
	if side {
		out = append(out, B("├"+seg(stTitle.Render("Sections"), lw)+"┬"+seg(midTitle, mw)+"┬"+seg(ht, rw)+"┤"))
		L, M, R := u.secLines(lw, bodyH), u.midLines(mw, bodyH), helpLines(rw, bodyH)
		for i := 0; i < bodyH; i++ {
			out = append(out, B("│")+fitW(L[i], lw)+B("│")+fitW(M[i], mw)+B("│")+fitW(R[i], rw)+B("│"))
		}
		out = append(out, B("├"+hl(lw)+"┴"+hl(mw)+"┴"+hl(rw)+"┤"))
	} else {
		hh := min(12, bodyH/2)
		top := bodyH - hh - 1
		out = append(out, B("├"+seg(stTitle.Render("Sections"), lw)+"┬"+seg(midTitle, mw)+"┤"))
		L, M := u.secLines(lw, top), u.midLines(mw, top)
		for i := 0; i < top; i++ {
			out = append(out, B("│")+fitW(L[i], lw)+B("│")+fitW(M[i], mw)+B("│"))
		}
		out = append(out, B("├"+hl(lw)+"┴"+seg(ht, mw)+"┤"))
		for _, l := range helpLines(inner, hh) {
			out = append(out, B("│")+fitW(l, inner)+B("│"))
		}
		out = append(out, B("├"+hl(inner)+"┤"))
	}
	for _, l := range u.footer() {
		out = append(out, B("│")+fitW(" "+l, inner)+B("│"))
	}
	out = append(out, B("└"+hl(inner)+"┘"))
	return strings.Join(out, "\n")
}

// ---- running it ----

func newUI(e *env.Env) *ui {
	u := &ui{e: e, s: e.O.Settings, orig: e.O.Settings}
	if b := sys.StateApplied(); b != nil {
		var a config.Settings
		if err := json.Unmarshal(b, &a); err == nil {
			u.applied = &a
		}
	}
	if u.s.DataDisk == "auto" { // show the disk "auto" means
		if o := u.otherDisks(); len(o) == 1 {
			u.s.DataDisk = o[0].ByID
		}
	}
	u.input = textinput.New()
	u.input.CharLimit = 60
	u.build()
	return u
}

// Run shows the setup TUI. It returns what was chosen: "apply" (the settings are then in e.O), "update", "abort"
// or "" (quit).
func Run(e *env.Env) string {
	e.HW.DetectAll()
	u := newUI(e)
	if _, err := tea.NewProgram(u, tea.WithAltScreen()).Run(); err != nil {
		sys.Die("setup: %v", err)
	}
	if u.action == "apply" {
		cat := e.O.ModelCatalog
		e.O.Settings = u.s
		e.O.ModelCatalog = cat
		config.Validate(e.O) // NPU on -> IOMMU pt
		e.HW = hw.New(e.O)   // detect again with the new settings (GPU memory, external GPU)
	}
	return u.action
}

// rocmInstalled is the installed ROCm version ("" = none): the version file of older ROCm releases, else the
// package of AMD's Debian repository or of the distribution.
func rocmInstalled() string {
	if v := sys.ReadTrim("/opt/rocm/.info/version"); v != "" {
		return v
	}
	for _, l := range sys.Lines(sys.Out("dpkg-query", "-W", "-f=${Status} ${Version}\n", "amdrocm-core-sdk*-gfx1151")) {
		if f := strings.Fields(l); strings.HasPrefix(l, "install ok installed") && len(f) == 4 {
			return f[3]
		}
	}
	if f := strings.Fields(sys.Out("pacman", "-Q", "rocm-hip-sdk")); len(f) == 2 {
		return f[1]
	}
	return ""
}
