// Package models selects, downloads and configures the models.
package models

import (
	"encoding/json"
	"fmt"
	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/sys"
	"os"
	"strings"
)

// lemonadeState reports whether Lemonade knows the model (by its name) and has its files.
func lemonadeState(m config.Model, list []lemonade.Model) (known, downloaded bool) {
	for _, l := range list {
		if l.ID == lemonadeID(m) || l.ID == name(m) || l.ID == "user."+name(m) {
			return true, l.Downloaded
		}
	}
	return false, false
}

// effective options (dock overrides applied).
func modelOpts(e *env.Env, m config.Model) config.ModelOptions {
	o := m.Options
	if e.HW.HaveDGPU && m.DGPU != nil && !kvKnown(m) { // with kv_gib_per_100k the GPU set follows the context
		if m.DGPU.Ctx > 0 {
			o.Ctx = m.DGPU.Ctx
		}
		if m.DGPU.Backend != "" {
			o.Backend = m.DGPU.Backend
		}
		if m.DGPU.Device != "" {
			o.Device = m.DGPU.Device
		}
		if m.DGPU.Args != "" {
			o.Args = m.DGPU.Args
		}
	}
	if o.Backend == "" {
		o.Backend = "vulkan"
	}
	if o.Backend == "rocm" && !sys.IsDir("/opt/rocm") && !e.O.DryRun {
		o.Backend = "vulkan"
		if strings.HasPrefix(o.Device, "ROCm") {
			o.Device = ""
		}
	}
	if o.Device == "" {
		o.Device = "Vulkan0"
		if o.Backend == "rocm" {
			o.Device = "ROCm0"
		}
	}
	if !e.HW.HaveDGPU && strings.Contains(o.Device, ",") {
		o.Device = strings.Split(o.Device, ",")[0]
	}
	if m.ContextSize > 0 {
		o.Ctx = m.ContextSize
	}
	if o.Ctx == 0 {
		o.Ctx = 32768
	}
	if kvKnown(m) && e.HW.HaveDGPU {
		o, _ = pickSet(e, m, o)
	}
	if m.Helper {
		o = helperDevice(e, o)
	}
	return o
}

// Select picks the models with "install: true" that this machine can run, and checks the space on each disk
// (free space minus reserve_gb). Models already on their disk need no space.
func Select(e *env.Env) {
	config.LoadCatalog(e.O)
	e.Selected = nil
	budget := map[string]int{}
	for _, d := range []string{"system", "data"} {
		if r, err := root(e, d); err == nil {
			budget[d] = sys.FreeGiB(r) - e.O.ReserveGB
		}
	}
	// models that will be deleted give their space back first (Install deletes before it places anything)
	for _, m := range toRemove(e) {
		if _, ok := budget[recordedDisk(m.ID)]; ok {
			budget[recordedDisk(m.ID)] += m.SizeGB
		}
	}
	fmt.Printf("  Space for new models (free minus %d GB reserve): system disk %d GiB", e.O.ReserveGB, budget["system"])
	if b, ok := budget["data"]; ok {
		fmt.Printf(", second disk %d GiB", b)
	}
	fmt.Printf(". GPU memory limit: %d GiB.\n", e.HW.GTT)
	fmt.Printf("  %-22s %-6s %7s  %s\n", "MODEL", "DISK", "SIZE-GB", "DECISION")
	for i, m := range e.O.Catalog {
		if !m.Install {
			continue
		}
		d := diskOf(m)
		why := ""
		_, okDisk := budget[d]
		switch {
		case !okDisk:
			why = "skipped: disk: data, but no second disk is set up"
		case !fitsMachine(e, m):
			need, limit, _ := selectable(e, m)
			why = fmt.Sprintf("skipped: needs %d GiB GPU memory (limit %d GiB)", need, limit)
		case m.NeedsDGPU && !e.HW.HaveDGPU:
			why = "skipped: needs the external GPU"
		case backendMissing(e, m) != "":
			why = "skipped: " + backendMissing(e, m)
		case recordedDisk(m.ID) == d:
			why = "selected (already on this disk)"
		case m.SizeGB > budget[d]:
			why = fmt.Sprintf("skipped: %d GB does not fit (%d GB left on the %s disk)", m.SizeGB, budget[d], d)
		default:
			why = "selected"
			budget[d] -= m.SizeGB
			if o := recordedDisk(m.ID); o != "" {
				why = "selected (moves from the " + o + " disk)"
				if _, ok := budget[o]; ok {
					budget[o] += m.SizeGB // free again once this model has moved (models are placed in this order)
				}
			}
		}
		if strings.HasPrefix(why, "selected") {
			e.Selected = append(e.Selected, i)
		}
		fmt.Printf("  %-22s %-6s %7d  %s\n", m.ID, d, m.SizeGB, why)
	}
	for _, m := range toRemove(e) {
		fmt.Printf("  %-22s %-6s %7d  %s\n", m.ID, recordedDisk(m.ID), m.SizeGB, "remove (install: false)")
	}
	if l := selectedModels(e); len(l) > 0 {
		fmt.Printf("  Helper: %s.\n", helperLine(e, l))
	}
}

// ---- Hugging Face downloads (no hf CLI) -----------------------------------------------------------------
func hfHeaders() map[string]string {
	if t := os.Getenv("HF_TOKEN"); t != "" {
		return map[string]string{"Authorization": "Bearer " + t}
	}
	return nil
}

type hfFile struct {
	Type string `json:"type"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}

var hfCache = map[string][]hfFile{}

// hfOids holds, per repo and file path, the Hugging Face file id (the LFS sha256, else the git object id). It
// changes when the file's content changes.
var hfOids = map[string]map[string]string{}

func fileOid(repo, p string) string { return hfOids[repo][p] }

// hfList lists every file of a Hugging Face model repo (cached for this run).
func hfList(repo string) ([]hfFile, error) {
	if l, ok := hfCache[repo]; ok {
		return l, nil
	}
	b, err := sys.HTTPGet("https://huggingface.co/api/models/"+repo+"/tree/main?recursive=true", hfHeaders())
	if err != nil {
		return nil, err
	}
	var raw []struct {
		Type, Path, Oid string
		Size            int64
		LFS             *struct{ Oid string } `json:"lfs"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	var f []hfFile
	ids := map[string]string{}
	for _, x := range raw {
		f = append(f, hfFile{x.Type, x.Path, x.Size})
		ids[x.Path] = x.Oid
		if x.LFS != nil && x.LFS.Oid != "" {
			ids[x.Path] = x.LFS.Oid
		}
	}
	hfCache[repo], hfOids[repo] = f, ids
	return f, nil
}

// hfSize is the size of a file in a repo listed before (0 = unknown).
func hfSize(repo, p string) int64 {
	for _, f := range hfCache[repo] {
		if f.Path == p {
			return f.Size
		}
	}
	return 0
}

func modelPullOne(e *env.Env, m config.Model) bool {
	sys.Info("[%s] %s", m.ID, m.Description)
	place := placeModel
	if pulled(m) {
		place = pullModel
	}
	if err := place(e, m); err != nil {
		sys.Errl("[%s] failed: %v (re-run 'models' to resume)", m.ID, err)
		return false
	}
	if pulled(m) {
		sys.OK("[%s] ready (downloaded by Lemonade)", m.ID)
		return true
	}
	sys.OK("[%s] ready on the %s disk", m.ID, diskOf(m))
	return true
}

func modelsWriteOptions(e *env.Env) {
	lemonade.Stop()
	for _, i := range e.Selected {
		m := e.O.Catalog[i]
		if pulled(m) { // Lemonade's own recipe (kokoro, whispercpp, vllm, flm): no llama.cpp options
			if o := modelOpts(e, m); backendModel(m) && o.Ctx > 0 {
				lemonade.RecipeOptionsSet(e, m.Pull, map[string]any{"ctx_size": o.Ctx})
			}
			continue
		}
		o := modelOpts(e, m)
		args := strings.TrimSpace(o.Args + " -ngl all -fit off " + m.Sampling.Args())
		lemonade.RecipeOptionsSet(e, "user."+name(m), map[string]any{"ctx_size": o.Ctx, "llamacpp_args": args, "llamacpp_backend": o.Backend, "llamacpp_device": o.Device})
	}
	n, why := pairing(e, selectedModels(e))
	sys.Info("chat models loaded at once: %d (%s)", n, why)
	setMaxLoaded(e, n)
	setHelperPin(e, selectedModels(e), n)
	_ = sys.Run("systemctl", "restart", "lemond")
	if !lemonade.WaitReady(e) {
		sys.Warn("Lemonade slow to restart")
	}
	if !e.O.DryRun && sys.StateGet("helper_pin") != "" {
		if err := sys.Run("systemctl", "restart", HelperUnit); err != nil {
			sys.Warn("the helper could not be loaded pinned (journalctl -u %s)", HelperUnit)
		} else {
			sys.OK("helper %s loaded and pinned in Lemonade", sys.StateGet("helper_pin"))
		}
	}
}

// Install removes deselected models and places the selected ones. It returns false when nothing could be done
// (Lemonade not running) or a model failed.
func Install(e *env.Env) bool {
	sys.Step("Models")
	if e.Selected == nil {
		Select(e)
	}
	if !e.O.DryRun && !lemonade.Active() {
		sys.Warn("lemond is not running; start it first (systemctl start lemond)")
		return false
	}
	if now := EvalRunning(); now != "" && !e.O.DryRun { // applying restarts Lemonade under the running test
		sys.Warn("llm-provision eval is running (%s); run models again when it is done, or stop it: sudo systemctl stop %s", now, EvalUnit)
		return false
	}
	if len(e.Selected) > 0 && !e.O.DryRun {
		if err := lemonade.CheckRegisterSupport(); err != nil {
			sys.Warn("%v", err)
			return false
		}
	}
	if rm := toRemove(e); len(rm) > 0 {
		fmt.Println("  These models are set to install: false and will be deleted (files and Lemonade entry):")
		for _, m := range rm {
			fmt.Printf("    %-22s %4d GB on the %s disk\n", m.ID, m.SizeGB, recordedDisk(m.ID))
		}
		if sys.Confirm("  Delete them?") {
			for _, m := range rm {
				removeModel(e, m)
			}
		} else {
			sys.Info("kept; set install: true again or run models later to delete them")
		}
	}
	if len(e.Selected) == 0 {
		sys.Info("no models selected")
		return true
	}
	failed := 0
	for _, i := range e.Selected {
		if !modelPullOne(e, e.O.Catalog[i]) {
			failed++
		}
	}
	modelsWriteOptions(e)
	setupRouters(e, selectedModels(e))
	if failed > 0 {
		sys.Warn("%d model(s) failed; run '%s models' again to resume", failed, sys.ProgName())
	}
	return failed == 0
}

func List(e *env.Env) {
	config.LoadCatalog(e.O)
	fmt.Printf("%-22s %-7s %-6s %7s %7s  %s\n", "ID", "INSTALL", "DISK", "SIZE-GB", "RAM-GIB", "DESCRIPTION")
	for _, m := range e.O.Catalog {
		fmt.Printf("%-22s %-7v %-6s %7d %7d  %s\n", m.ID, m.Install, diskOf(m), m.SizeGB, m.RAMGiB, m.Description)
	}
}

func Status(e *env.Env) {
	config.LoadCatalog(e.O)
	list, err := lemonade.Models(e)
	if err != nil {
		sys.Warn("Lemonade does not answer (%v); is lemond running?", err)
	}
	fmt.Printf("%-22s %-7s %-6s %s\n", "ID", "INSTALL", "DISK", "STATE")
	for _, m := range e.O.Catalog {
		known, dl := lemonadeState(m, list)
		st := "-"
		switch {
		case dl:
			st = "ready in Lemonade"
		case known:
			st = "registered, files missing"
		case recordedDisk(m.ID) != "":
			st = "files on disk, not registered"
		}
		fmt.Printf("%-22s %-7v %-6s %s\n", m.ID, m.Install, sys.OrStr(recordedDisk(m.ID), "-"), st)
	}
}

func fitsMachine(e *env.Env, m config.Model) bool { _, _, ok := selectable(e, m); return ok }
