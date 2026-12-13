// Command llm-provision sets up and maintains a local LLM server (Lemonade + llama.cpp) on an AMD Ryzen AI Max
// (Strix Halo) machine running Debian 13 or CachyOS: install (the program and its config file), setup (the system,
// a TUI), models (the models, a TUI), plan, verify, key, eval and perplexity.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/eval"
	"llm-provisioner/internal/hw"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/platform"
	"llm-provisioner/internal/services/dsh"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/services/models"
	"llm-provisioner/internal/services/verify"
	"llm-provisioner/internal/setup"
	"llm-provisioner/internal/sys"
)

func usage() {
	fmt.Printf(`llm-provision %s - local LLM server for AMD Ryzen AI Max (Strix Halo) on Debian 13 / CachyOS

  sudo ./llm-provision install   Install llm-provision: copies the program to %s and writes the config
                                 file %s. Nothing else. Run this first.
  sudo llm-provision setup       Set up the system (a menu): packages, GPU memory and kernel, ROCm, Lemonade and
                                 llama.cpp, optional parts, storage, external GPU, hardening. Run it again to
                                 change anything or to update. It ends by offering a reboot.
  sudo llm-provision verify      After the reboot: check that the setup works.
  sudo llm-provision models      Choose, install, move and remove models (a menu), and update them.
  sudo llm-provision plan        Show what setup would set up. Changes nothing.
  sudo llm-provision key         Print the Lemonade API key (llm-client asks for it).
  sudo llm-provision eval [--quick] [ID..]  Rank the installed chat models (or the given ones): a 50 KB ledger with
                                 20 planted errors, a 100 KB project plan with 34 planted issues, 10 Go tasks with
                                 hidden tests (two attempts). Writes each result into the config file (eval:); the
                                 ranks come from those results. --quick: the ledger and the first 3 Go tasks,
                                 16k thinking budget, at most 2 hours per model (score 50 ledger + 50 coding).
                                 The models menu starts it too (e, or Enter on EVAL).
  sudo llm-provision perplexity [--test=hellaswag|winogrande|both] [ID..]  llama.cpp's llama-perplexity.
                                 Information only, not in the rank (config: perplexity:). Menu: p, or Enter on PPL.
  sudo llm-provision bench [ID..]  llama-bench on ROCm and on Vulkan (4096-token prompt, 128 generated tokens);
                                 the fastest backend (least time for 4096 + 512 tokens) becomes the model's
                                 backend unless you chose one (config: bench:, backend:). Menu: b, or Enter on BENCH.

Without the menus (for scripts; the config file decides everything):
  sudo llm-provision setup --apply [--dry-run]     apply the config file
  sudo llm-provision setup --update [--dry-run]    update the system
  sudo llm-provision models --apply [--dry-run]    install / move / remove models as the config file says
  sudo llm-provision models --update [--dry-run]   download changed model files

  --config FILE   use another config file (every command)
  --dry-run       with --apply / --update: show what would be done, change nothing
  help, version

OpenCode on a laptop: the separate llm-client program (llm-client --url http://<server>:13305).
`, sys.Version, paths.BinPath, paths.ConfigFile)
}

// requireInstalled stops when install has not been run: the config file or the installed program is missing.
func requireInstalled(o *config.Options) {
	if !sys.FileExists(o.ConfigFile) || !sys.FileExists(paths.BinPath) {
		sys.Die("llm-provision is not installed yet (no %s or no %s). Please run install first to set up llm-provision:  sudo ./llm-provision install", o.ConfigFile, paths.BinPath)
	}
}

// cmdInstall copies the program to /usr/local/sbin and writes the config file. Nothing else.
func cmdInstall(o *config.Options) {
	sys.NeedRoot("install")
	exe, err := os.Executable()
	if err != nil {
		sys.Die("cannot find this program: %v", err)
	}
	exe, _ = filepath.EvalSymlinks(exe)
	if exe != paths.BinPath {
		b, err := os.ReadFile(exe)
		if err != nil {
			sys.Die("cannot read %s: %v", exe, err)
		}
		sys.EnsureDirQuiet(filepath.Dir(paths.BinPath), 0755)
		tmp := paths.BinPath + ".new"
		if err := os.WriteFile(tmp, b, 0755); err != nil {
			sys.Die("cannot write %s: %v", paths.BinPath, err)
		}
		if err := os.Rename(tmp, paths.BinPath); err != nil {
			sys.Die("cannot write %s: %v", paths.BinPath, err)
		}
	}
	if sys.FileExists(o.ConfigFile) {
		sys.Info("%s already exists: kept as it is", o.ConfigFile)
	} else {
		config.CmdConfig(o)
	}
	fmt.Printf("\n  I have installed the program here:      %s\n", paths.BinPath)
	fmt.Printf("  The configuration file is here:        %s\n", o.ConfigFile)
	fmt.Printf("\n  Next: set up the system:  sudo llm-provision setup\n")
}

func cmdSetup(e *env.Env) {
	switch {
	case e.O.Apply:
		sys.SetMode(e.O.DryRun, true)
		setup.Apply(e)
		setup.Finish(e, "Installation", false)
	case e.O.Update:
		sys.SetMode(e.O.DryRun, true)
		setup.Update(e)
		setup.Finish(e, "Update", false)
	default:
		if e.O.DryRun {
			sys.Die("--dry-run goes with --apply or --update; the menu shows its own review before it changes anything")
		}
		if !sys.IsTerminal(os.Stdin) || !sys.IsTerminal(os.Stdout) {
			sys.Die("setup needs a terminal for its menu; without one use: setup --apply or setup --update")
		}
		sys.NeedRoot("setup")
		switch setup.Run(e) {
		case "apply":
			config.Save(e.O)
			sys.SetMode(false, true) // proceed was answered in the menu
			setup.Apply(e)
			setup.Finish(e, "Installation", true)
		case "update":
			sys.SetMode(false, true)
			setup.Update(e)
			setup.Finish(e, "Update", true)
		case "abort":
			fmt.Println("Aborted: nothing was saved or changed.")
		default:
			fmt.Println("No changes saved.")
		}
	}
}

func cmdPlan(e *env.Env) {
	e.HW.DetectAll()
	e.HW.Print()
	sys.Step("What setup would set up")
	setup.Summary(e)
	config.ShowChanges(e.O)
	fmt.Printf("\n  Run:  sudo llm-provision setup\n")
}

func cmdModels(e *env.Env) {
	e.HW.DetectAll()
	switch {
	case e.O.Update:
		sys.SetMode(e.O.DryRun, true)
		if !e.O.DryRun {
			sys.NeedRoot("models --update")
		}
		models.UpdateCheck(e)
		return
	case e.O.Apply:
		sys.SetMode(e.O.DryRun, true) // the config file is the instruction (deletions included)
		if !e.O.DryRun {
			sys.NeedRoot("models --apply")
		}
	default:
		if e.O.DryRun {
			sys.Die("--dry-run goes with --apply or --update; the menu shows its own review (a) before it changes anything")
		}
		if !sys.IsTerminal(os.Stdin) || !sys.IsTerminal(os.Stdout) {
			sys.Die("models needs a terminal for its menu; without one use: models --apply or models --update")
		}
		sys.NeedRoot("models")
		if !models.Menu(e) {
			return
		}
		config.Save(e.O)
		sys.SetMode(false, true) // the deletions were confirmed in the menu
	}
	config.ShowChanges(e.O)
	models.Select(e)
	if models.Install(e) {
		config.RecordApplied(e.O)
	}
	dsh.WriteProfile(e) // dsh lists the installed models
}

func main() {
	sys.InitColors()
	o := config.Defaults()
	args := os.Args[1:]
	for i, a := range args {
		if a == "--config" && i+1 < len(args) {
			o.ConfigFile = args[i+1]
		} else if strings.HasPrefix(a, "--config=") {
			o.ConfigFile = strings.TrimPrefix(a, "--config=")
		}
	}
	dry := false
	for _, a := range args {
		dry = dry || a == "--dry-run"
	}
	config.MigrateIDs(o.ConfigFile, paths.EvalDir, dry) // once: model ids with the publisher
	config.MigrateNamesToIDs(o.ConfigFile, dry)         // the Lemonade name is the id (lemonade_name removed)
	config.Load(o, o.ConfigFile)
	if !dry {
		models.FillKV(o) // kv_gib_per_100k of installed models from their GGUF header
	}
	config.ParseFlags(o, args)
	config.Validate(o)
	sys.SetMode(o.DryRun, false)
	cmd := "help"
	if len(o.Positional) > 0 {
		cmd = o.Positional[0]
	}
	if o.Help {
		cmd = "help"
	}
	switch cmd {
	case "help":
		usage()
		return
	case "version":
		fmt.Println("llm-provision", sys.Version)
		return
	}
	if runtime.GOOS != "linux" {
		sys.Die("'%s' runs on the Linux server only; on this machine use llm-client", cmd)
	}
	if (o.Apply || o.Update) && cmd != "setup" && cmd != "models" {
		sys.Die("--apply and --update go with setup or models")
	}
	if o.DryRun && !o.Apply && !o.Update && cmd != "setup" && cmd != "models" && cmd != "eval" && cmd != "perplexity" && cmd != "bench" {
		sys.Die("--dry-run goes with setup / models --apply or --update")
	}
	if cmd == "install" {
		cmdInstall(o)
		return
	}
	e := &env.Env{O: o, HW: hw.New(o)}
	if cmd == "gpu-order" { // internal: run by the llm-gpu-order boot service
		e.OS = platform.Pick(o, e.HW)
		p := paths.GPUOrderEnv
		if len(o.Positional) > 1 {
			p = o.Positional[1]
		}
		lemonade.CmdGPUOrder(e, p)
		return
	}
	if cmd == "dsh-run" { // internal: the start command of llm-dsh.service (runs as the dsh user)
		dsh.Run(e)
		return
	}
	if cmd == "helper-pin" { // internal: load the default model when none is loaded, then the loaded model's helpers (once)
		e.HW.DetectAll() // GPU memory: which helpers fit
		if err := models.PinHelper(e); err != nil {
			sys.Die("%v", err)
		}
		return
	}
	if cmd == "helper-watch" { // internal: the start command of llm-helper.service (runs while lemond runs)
		e.HW.DetectAll() // GPU memory: which helpers fit
		models.HelperWatch(e)
		return
	}
	requireInstalled(o)
	e.OS = platform.Pick(o, e.HW)
	switch cmd {
	case "setup":
		cmdSetup(e)
	case "models":
		cmdModels(e)
	case "plan":
		cmdPlan(e)
	case "verify":
		if !verify.Run(e) {
			os.Exit(1)
		}
	case "eval":
		e.HW.DetectAll()
		sys.SetMode(o.DryRun, true)
		eval.Run(e, o.Positional[1:], o.Quick)
	case "perplexity":
		e.HW.DetectAll()
		sys.SetMode(o.DryRun, true)
		eval.RunPerplexity(e, o.Positional[1:], o.Tests)
	case "bench":
		e.HW.DetectAll()
		sys.SetMode(o.DryRun, true)
		eval.RunBench(e, o.Positional[1:])
	case "eval-rescore": // scores the saved eval answers again after an answer key changed
		eval.Rescore(e)
	case "key":
		sys.NeedRoot("key")
		k := lemonade.APIKey()
		if k == "" {
			sys.Die("no API key yet (%s has none): sudo llm-provision setup generates it", paths.LemonadeEnv)
		}
		fmt.Println(k)
	default:
		sys.Errl("unknown command: %s", cmd)
		usage()
		os.Exit(2)
	}
}
