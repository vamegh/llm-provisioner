// Package setup configures the system: packages, kernel and GPU memory, ROCm, Lemonade,
// llama.cpp, the optional parts, storage, the external GPU and hardening. Models are not part of it (that is the
// models menu). The TUI (tui.go) edits the settings; Apply and Update do the work.
package setup

import (
	"fmt"
	"os"
	"strings"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/kernel"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/services/comfyui"
	"llm-provisioner/internal/services/dsh"
	"llm-provisioner/internal/services/harden"
	"llm-provisioner/internal/services/imagemcp"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/services/llamacpp"
	"llm-provisioner/internal/services/npu"
	"llm-provisioner/internal/services/tools"
	"llm-provisioner/internal/services/vllm"
	"llm-provisioner/internal/storage"
	"llm-provisioner/internal/sys"
)

// Preflight stops on a machine the tool was not written for, or without internet.
func Preflight(e *env.Env) {
	e.OS.Preflight()
	if !e.HW.IsStrixHalo {
		sys.Die("this does not look like a Ryzen AI Max (Strix Halo) machine (CPU: %s)", e.HW.CPUModel)
	}
	if e.HW.MemGiBInt < 28 {
		sys.Warn("only %.1f GiB RAM: most models in the list will not fit", e.HW.MemGiB)
	}
	if e.HW.UMAKnown && e.HW.UMAGiB > 4 {
		sys.Warn("the BIOS reserves %.1f GiB as GPU frame buffer. That RAM is taken from Linux. Set UMA/iGPU memory to the minimum (512 MB-2 GB) in the BIOS.", e.HW.UMAGiB)
	}
	if e.O.ROCm && e.HW.HaveDGPU && len(e.HW.DGPUGFX()) == 0 {
		sys.Warn("an external GPU was found but its gfx target is unknown; ROCm will be set up for the iGPU only (Vulkan still works for both)")
	}
	if _, err := sys.HTTPGet("https://github.com", nil); err != nil && !e.O.DryRun {
		sys.Die("no internet access (could not reach github.com: %v)", err)
	}
}

// Summary prints what setup will set up (also the plan command).
func Summary(e *env.Env) {
	fmt.Printf("  Module options:     %s\n", strings.Join(kernel.ModprobeLines(e), " | "))
	fmt.Printf("  Kernel parameters:  %s\n", sys.OrStr(strings.Join(kernel.CmdlineParams(e), " "), "(none)"))
	fmt.Printf("  Boot loader:        %s\n", e.HW.Bootloader)
	fmt.Printf("  GPU memory (GTT):   %d GiB\n", e.HW.GTT)
	r := "no"
	if e.O.ROCm {
		r = "yes (series " + e.O.ROCmSeries + ")"
	}
	fmt.Printf("  ROCm:               %s\n", r)
	fmt.Printf("  llama.cpp:          %s (HIP targets: %s)\n", e.O.LlamaCpp, llamacpp.Targets(e))
	fmt.Printf("  Lemonade:           %s, port %d\n", e.O.Listen, e.O.Port)
	storage.ResolveDataDisk(e)
	fmt.Printf("  Second disk:        %s\n", sys.OrStr(e.DataDisk, "not used (everything on the system disk)")+map[bool]string{true: " -> " + e.O.DataMount, false: ""}[e.DataDisk != ""])
	fmt.Printf("  External GPU:       %v (first GPU: %s)\n", e.HW.HaveDGPU, e.O.GPUFirst)
	fmt.Printf("  Firewall / ssh:     %v / %v\n", e.O.Firewall, e.O.SSHHarden)
	fmt.Printf("  Optional:           vLLM %v, ComfyUI %v, dsh %v (port %d), NPU %v, earlyoom %v, zram %v\n", e.O.VLLM, e.O.ComfyUI, e.O.DSH, e.O.DSHPort, e.O.NPU, e.O.EarlyOOM, e.O.Zram)
	fmt.Printf("  Engines:            %s\n", sys.OrStr(strings.Join(e.O.Engines, ", "), "none"))
}

// Apply sets up the system from the settings: what the settings changed and the parts that are missing. Parts that
// are installed keep their version (setup --update takes new versions). The settings are saved in the config file.
func Apply(e *env.Env) {
	if !e.O.DryRun {
		sys.NeedRoot("setup")
	}
	e.HW.DetectAll()
	Preflight(e)
	config.ShowChanges(e.O)
	if !e.O.DryRun {
		sys.EnsureDirQuiet(paths.StateDir, 0755)
	}
	e.OS.PrepareRepos()
	e.OS.InstallBase()
	tools.Install(e)
	e.OS.InstallKernelStack()
	if e.OS.InstallROCm() {
		e.LlamaForceRebuild = true
	}
	sys.Step("GPU memory and kernel parameters")
	kernel.ModprobeApply(e)
	kernel.CmdlineApply(e)
	storage.Setup(e)
	if e.OS.InstallLemonade() {
		e.LemonadeChanged = true
	}
	llamacpp.Install(e)
	tools.LinkLlamaTools(e)
	lemonade.Configure(e)
	npu.Install(e)
	vllm.Install(e)
	lemonade.SetupEngines(e)
	if e.O.ComfyUI {
		comfyui.Install(e)
		imagemcp.Install(e) // llm-image-mcp.service: rewritten and restarted (new binary, port, key)
	} else {
		imagemcp.Remove(e) // nothing when the unit is not there
	}
	if e.O.DSH {
		dsh.Install(e)
	}
	config.Save(e.O)
	config.RecordApplied(e.O)
	if harden.Requested(e) {
		harden.Run(e)
	}
	sys.StateSet("installed_version", sys.Version)
	if e.OS.RebootNeeded() {
		e.RebootNeeded = true
	}
}

// Update brings the system up to date: OS packages, ROCm, Lemonade, llama.cpp (rebuilt when there is a newer
// tag), the tools and, when enabled, vLLM and ComfyUI. Models are updated in the models menu.
func Update(e *env.Env) {
	e.O.Updating = true
	defer func() { e.O.Updating = false }()
	if !e.O.DryRun {
		sys.NeedRoot("setup --update")
	}
	e.HW.DetectAll()
	e.OS.Preflight()
	e.OS.PrepareRepos()
	e.OS.SystemUpdate()
	if e.OS.InstallROCm() {
		e.LlamaForceRebuild = true
	}
	if e.OS.InstallLemonade() {
		e.LemonadeChanged = true
	}
	llamacpp.Install(e)
	tools.LinkLlamaTools(e)
	if lemonade.Active() {
		if m := lemonade.LoadedModel(e); m != "" {
			sys.Warn("restarting lemond unloads the loaded model (%s); it reloads on the next request", m)
		}
	}
	lemonade.Configure(e)
	tools.Install(e)
	vllm.Install(e) // the backend version Lemonade pins
	npu.Install(e)
	lemonade.SetupEngines(e) // the engine images Lemonade pins
	if e.O.ComfyUI {
		comfyui.Install(e) // git pull + pip upgrade
		imagemcp.Install(e)
	} else {
		imagemcp.Remove(e)
	}
	if e.O.DSH {
		dsh.Install(e) // newest Node.js 24 and dsh release
	}
	if e.OS.RebootNeeded() {
		e.RebootNeeded = true
	}
	sys.StateSet("last_update", fmt.Sprint(sys.NowStamp()))
}

// Finish ends Apply or Update. On a terminal it asks to reboot or shut down (10 s later, so this program can
// finish); without one it only says whether a reboot is needed. Then it says what to run next.
func Finish(e *env.Env, what string, interactive bool) {
	sys.Step("%s complete", what)
	if sys.Warnings > 0 {
		fmt.Printf("  %d warning(s) above; read them.\n", sys.Warnings)
	}
	next := func() {
		fmt.Println("\n  Once the system is back up, run:  sudo llm-provision verify   to verify the installation.")
		fmt.Println("  If the verification is successful, run:  sudo llm-provision models   to install the models you would like to run.")
	}
	if !interactive || e.O.DryRun {
		if e.RebootNeeded {
			fmt.Printf("  %sA reboot is needed%s (new kernel and/or GPU memory settings).\n", sys.CY, sys.C0)
		}
		next()
		return
	}
	if e.HW.HaveDGPU {
		fmt.Println("  With the GPU dock: choose shut down, then switch the dock on first and the PC second (no warm reboot).")
	}
	flushInput() // keys pressed during the long build must not answer this question
	var ans string
	for {
		ans = strings.ToLower(strings.TrimSpace(sys.ReadLine("  " + what + " complete. Would you like me to reboot (r), shut down (s) or neither (n)? ")))
		if ans == "r" || ans == "s" || ans == "n" || strings.HasPrefix(ans, "reb") || strings.HasPrefix(ans, "shut") || ans == "no" {
			break
		}
		fmt.Printf("  Please type r, s or n (got %q).\n", ans)
	}
	switch {
	case strings.HasPrefix(ans, "r"):
		next()
		fmt.Println("\n  Rebooting in 10 seconds.")
		later("reboot")
	case strings.HasPrefix(ans, "s"):
		next()
		fmt.Println("\n  Shutting down in 10 seconds.")
		later("poweroff")
	default:
		if e.RebootNeeded {
			fmt.Printf("  %sA reboot is needed%s before the new settings work.\n", sys.CY, sys.C0)
		}
		next()
	}
}

// later runs systemctl reboot / poweroff 10 seconds from now (systemd timer), so this program ends cleanly.
func later(action string) {
	if err := sys.Run("systemd-run", "--on-active=10s", "--timer-property=AccuracySec=1s", "systemctl", action); err != nil {
		sys.Warn("could not schedule the %s (%v); run: sudo systemctl %s", action, err, action)
	}
	os.Stdout.Sync()
}
