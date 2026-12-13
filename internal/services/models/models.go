// Package models selects, downloads and configures the models.
package models

import (
	"encoding/json"
	"fmt"
	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/sys"
	"os"
	"strconv"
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

// effective options (dock overrides applied); a helper that runs on the external GPU next to a main model gets it.
func modelOpts(e *env.Env, m config.Model) config.ModelOptions {
	o := baseOpts(e, m)
	if onEGPU(e, m) {
		o = helperDevice(e, o)
	}
	return o
}

// baseOpts are modelOpts without the helper's external GPU (the helper choice itself is made from these).
func baseOpts(e *env.Env, m config.Model) config.ModelOptions {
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
	if b := BackendChoice(m); b != "" && !strings.Contains(o.Device, ",") {
		o.Backend, o.Device = b, deviceFor(o.Device, b)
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
	return o
}

// BackendChoice is the backend the user chose for a model, else the fastest one llm-provision bench measured
// ("" = neither: the catalog's options.backend applies).
func BackendChoice(m config.Model) string {
	if m.Backend != "" {
		return m.Backend
	}
	if m.Bench != nil {
		return m.Bench.Fastest
	}
	return ""
}

// deviceFor is the same GPU number under another backend: Vulkan1 -> ROCm1 (the boot-time GPU order makes the
// numbers match). Empty stays empty (the backend's first GPU).
func deviceFor(dev, backend string) string {
	if dev == "" {
		return ""
	}
	n := strings.TrimLeft(dev, "ROCmVulkan")
	if backend == "rocm" {
		return "ROCm" + n
	}
	return "Vulkan" + n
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
		fmt.Printf("  Helpers: %s.\n", helperLine(e, l))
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

func modelPullOne(e *env.Env, m config.Model, list []lemonade.Model) bool {
	sys.Info("[%s] %s", m.ID, m.Description)
	if !pulled(m) && recordedDisk(m.ID) == diskOf(m) { // installed where it should be: no download, no network
		done, err := keepModel(e, m, list)
		if err != nil {
			sys.Errl("[%s] failed: %v (re-run 'models' to resume)", m.ID, err)
			return false
		}
		if done {
			sys.OK("[%s] ready on the %s disk (newer files: Update, installed models)", m.ID, diskOf(m))
			return true
		}
	}
	place := placeModel
	if pulled(m) {
		if _, dl := lemonadeState(m, list); dl && recordedDisk(m.ID) != "" { // installed: pulling again would download it again (Lemonade fetches a newer commit, FastFlowLM the whole model)
			sys.OK("[%s] ready (downloaded by Lemonade; newer versions: Update, installed models)", m.ID)
			return true
		}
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
	known := map[string]bool{} // every model Lemonade knows (also not downloaded), read before it stops
	all, listErr := lemonade.AllModels(e)
	for _, l := range all {
		known[l.ID] = true
	}
	lemonade.Stop()
	for _, i := range e.Selected {
		m := e.O.Catalog[i]
		if old := renamedNow[m.ID]; old != "" && !nameInUse(m.ID, old) { // the options of the old name
			lemonade.RecipeOptionsDelete(e, "user."+old)
		}
		if pulled(m) { // Lemonade's own recipe (kokoro, whispercpp, vllm, flm): no llama.cpp options
			if o := modelOpts(e, m); servedChat(m) && o.Ctx > 0 { // chat models of vLLM / the NPU: their context
				lemonade.RecipeOptionsSet(e, lemonadeID(m), map[string]any{"ctx_size": o.Ctx})
			}
			continue
		}
		writeLlamaOptions(e, m)
	}
	if listErr == nil && len(all) > 0 { // options left by models that no longer exist in Lemonade (older renames)
		for _, k := range lemonade.RecipeOptionsPrune(e, known) {
			if e.O.DryRun {
				sys.Dry("recipe options %s removed (Lemonade has no such model)", k)
			} else {
				sys.Info("recipe options %s removed (Lemonade has no such model)", k)
			}
		}
	}
	n, why := loadedAtOnce(e, e.O.Catalog)
	sys.Info("chat models loaded at once: %d (%s)", n, why)
	setMaxLoaded(e, n)
	setDefaultModel(e, selectedModels(e))
	writeHelperUnit(e)
	_ = sys.Run("systemctl", "restart", "lemond")
	if !lemonade.WaitReady(e) {
		sys.Warn("Lemonade slow to restart")
	}
	registerHelperRouter(e, e.O.Catalog)
	registerDefaultRouter(e, installedList(e))
}

// installedList is the catalog's models set to install.
func installedList(e *env.Env) []config.Model {
	var l []config.Model
	for _, m := range e.O.Catalog {
		if m.Install {
			l = append(l, m)
		}
	}
	return l
}

// restartHelperWatch starts llm-helper.service again: it loads the default model and serves the helpers of the
// loaded model.
func restartHelperWatch(e *env.Env) {
	if e.O.DryRun {
		return
	}
	if err := sys.Run("systemctl", "restart", HelperUnit); err != nil {
		sys.Warn("%s did not start (journalctl -u %s)", HelperUnit, HelperUnit)
		return
	}
	sys.OK("%s started: it loads the default model and points %s at the main helper of the loaded model", HelperUnit, HelperRouter)
}

// writeLlamaOptions writes a llama.cpp model's Lemonade load options (context, arguments with the sampling in use,
// backend, device) into recipe_options.json (lemond stopped).
func writeLlamaOptions(e *env.Env, m config.Model) {
	o := modelOpts(e, m)
	args := strings.TrimSpace(o.Args + " -ngl all -fit off " + m.SamplingInUse().Args())
	lemonade.RecipeOptionsSet(e, lemonadeID(m), map[string]any{"ctx_size": o.Ctx, "llamacpp_args": args, "llamacpp_backend": o.Backend, "llamacpp_device": o.Device})
}

// RewriteOptions writes the Lemonade load options of the given installed llama.cpp models again (after
// llm-provision bench changed their fastest backend): lemond is stopped, the options written, lemond and the
// helper started again.
func RewriteOptions(e *env.Env, list []config.Model) {
	if len(list) == 0 {
		return
	}
	lemonade.Stop()
	for _, m := range list {
		writeLlamaOptions(e, m)
	}
	_ = sys.Run("systemctl", "restart", "lemond")
	if !lemonade.WaitReady(e) {
		sys.Warn("Lemonade slow to restart")
	}
	restartHelperWatch(e)
}

// BenchDevices are the GPUs llm-provision bench uses for a model, in llama-bench's -dev form ("" = that backend is
// not tried): the model's GPU number on each backend, or both GPUs on Vulkan when it does not fit the first GPU
// alone (ROCm does not drive the external GPU here).
func BenchDevices(e *env.Env, m config.Model) (rocm, vulkan, why string) {
	o := modelOpts(e, m)
	need := float64(m.RAMGiB)
	if kvKnown(m) {
		need = memAt(m, minCtx)
	}
	if need > float64(limitOne(e)-headroomGiB) {
		if _, ok := limitBoth(e); ok {
			return "", "Vulkan0/Vulkan1", "ROCm not tried: the model needs both GPUs, which only Vulkan drives here"
		}
	}
	n := strings.TrimLeft(strings.Split(o.Device, ",")[0], "ROCmVulkan")
	rocm, vulkan = "ROCm"+n, "Vulkan"+n
	if !sys.IsDir("/opt/rocm") {
		rocm, why = "", "ROCm not tried: ROCm is not installed"
	}
	return rocm, vulkan, why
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
	if !e.O.DryRun { // llm-helper waits: a model load would hold up every registration (up to a minute each)
		sys.WriteFile(paths.ApplyMark, strconv.Itoa(os.Getpid())+"\n", 0644, "")
		defer os.Remove(paths.ApplyMark)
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
	var list []lemonade.Model
	if !e.O.DryRun {
		var err error
		if list, err = lemonade.Models(e); err != nil {
			sys.Warn("Lemonade's model list: %v (models Lemonade pulls are pulled again)", err)
		}
	}
	for _, i := range e.Selected {
		if !modelPullOne(e, e.O.Catalog[i], list) {
			failed++
		}
	}
	modelsWriteOptions(e)
	setupRouters(e, selectedModels(e))
	restartHelperWatch(e) // after the routers: it loads the default model once apply has ended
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
