package models

// The helper model next to the main model, the Lemonade routers that send image requests of a chat model without
// vision to a vision model, and models Lemonade downloads itself (pull: speech, vLLM and NPU models).

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/sys"
)

// pulled reports whether Lemonade downloads the model itself (no files of ours).
func pulled(m config.Model) bool { return m.Pull != "" }

// backendModel: a chat model served by an optional Lemonade backend (vLLM or the NPU), pulled by Lemonade.
func backendModel(m config.Model) bool { return m.Recipe != "" }

// llamaChat: a chat model this tool downloads and runs with llama.cpp (GGUF).
func llamaChat(m config.Model) bool { return typeOf(m) == "chat" && !pulled(m) }

// servedChat: a chat model Lemonade can answer with (llama.cpp, vLLM or NPU).
func servedChat(m config.Model) bool { return typeOf(m) == "chat" && (!pulled(m) || backendModel(m)) }

// backendMissing is why a vLLM or NPU model cannot be used on this setup ("" = it can).
func backendMissing(e *env.Env, m config.Model) string {
	switch {
	case m.Recipe == "vllm" && !e.O.VLLM:
		return m.ID + " runs on vLLM, which is off: turn it on in sudo llm-provision setup, Optional"
	case m.Recipe == "flm" && !e.O.NPU:
		return m.ID + " runs on the NPU, which is off: turn it on in sudo llm-provision setup, Optional"
	case m.Comfy():
		return mediaEngineMissing(e, m)
	}
	if x, ok := config.EngineOfRecipe(m.Recipe); ok && pulled(m) && !sys.ContainsStr(e.O.Engines, x.Name) {
		return m.ID + " runs on the " + x.Label + " engine, which is not ticked: tick it in sudo llm-provision setup, Optional"
	}
	return ""
}

// lemonadeID is the model's id in Lemonade: user.<id> for the models this tool registers (the name it is
// registered under now, see registeredName), the registry name for models pulled from Lemonade's registry.
func lemonadeID(m config.Model) string {
	if pulled(m) && m.PullRepo != "" {
		return "user." + pulledName(m)
	}
	if pulled(m) {
		return m.Pull
	}
	return "user." + registeredName(m)
}

// pulledName is the user.* name of a model Lemonade pulls from a Hugging Face repo (pull_repo): the id; one pulled
// by an older llm-provision keeps the name it has (renaming it would download it again).
func pulledName(m config.Model) string {
	if n := sys.StateGet("lemonade_name:" + m.ID); n != "" {
		return n
	}
	if recordedDisk(m.ID) != "" {
		return m.Pull
	}
	return m.ID
}

// LemonadeID is lemonadeID for other packages (dsh writes the model list).
func LemonadeID(m config.Model) string { return lemonadeID(m) }

// pullModel lets Lemonade download a registry model; the state file records it on the system disk without files.
func pullModel(e *env.Env, m config.Model) error {
	args := []string{"pull", m.Pull}
	if m.PullRepo != "" { // a Hugging Face repo: registered as user.<name> with the backend that runs it
		args = []string{"pull", lemonadeID(m), "--checkpoint", "main", m.PullRepo, "--recipe", m.Recipe}
	}
	if e.O.DryRun {
		sys.Dry("lemonade %s", strings.Join(args, " "))
		return nil
	}
	if err := lemonade.CLI(args...); err != nil {
		return fmt.Errorf("lemonade %s: %v", strings.Join(args, " "), err)
	}
	record(m.ID, "system", nil)
	if m.PullRepo != "" {
		sys.StateSet("lemonade_name:"+m.ID, strings.TrimPrefix(lemonadeID(m), "user."))
	}
	return nil
}

// removePulled deletes a registry model from Lemonade.
func removePulled(e *env.Env, m config.Model) {
	if e.O.DryRun {
		sys.Dry("lemonade delete %s", lemonadeID(m))
	} else if err := lemonade.CLI("delete", lemonadeID(m)); err != nil {
		sys.Warn("[%s] Lemonade did not delete %s (%v)", m.ID, lemonadeID(m), err)
	}
	if !e.O.DryRun {
		forget(m.ID)
	}
	sys.OK("[%s] removed", m.ID)
}

// selectedModels are the models chosen in this run (models.Select).
func selectedModels(e *env.Env) []config.Model {
	var l []config.Model
	for _, i := range e.Selected {
		l = append(l, e.O.Catalog[i])
	}
	return l
}

// defaultOf is the default chat model of a list.
func defaultOf(list []config.Model) (config.Model, bool) {
	for _, m := range list {
		if m.Default {
			return m, true
		}
	}
	return config.Model{}, false
}

// routerName is the Lemonade name of the router for a main model.
func routerName(m config.Model) string {
	return "user." + strings.TrimPrefix(lemonadeID(m), "user.") + "-Vision"
}

// routerPolicy is the Lemonade collection.router policy for a main model without vision: text requests go to the
// model itself, requests with images to the vision model.
func routerPolicy(main, vision config.Model) map[string]any {
	a, b := lemonadeID(main), lemonadeID(vision)
	return map[string]any{
		"version":    "1",
		"model_name": routerName(main),
		"recipe":     "collection.router",
		"components": []string{a, b},
		"routing": map[string]any{
			"candidates":    []string{a, b},
			"default_model": a,
			"rules": []any{map[string]any{"id": "images-to-vision", "match": map[string]any{"has_images": true}, "route_to": b,
				"outputs": map[string]any{"reason": name(main) + " has no vision"}}},
		},
	}
}

// routers lists the vision routers this run wants: one per chat model without vision that has a vision helper.
func routers(e *env.Env, list []config.Model) []map[string]any {
	var out []map[string]any
	for _, p := range visionPairs(e, list) {
		out = append(out, routerPolicy(p[0], p[1]))
	}
	return out
}

// RouterNames are the routers registered by the last models run (state file).
func RouterNames() []string {
	var l []string
	_ = json.Unmarshal([]byte(sys.StateGet("routers")), &l)
	return l
}

// setupRouters registers the wanted routers with Lemonade (validated first) and deletes the ones no longer wanted.
func setupRouters(e *env.Env, list []config.Model) {
	want := routers(e, list)
	keep := map[string]bool{}
	var names []string
	for _, p := range want {
		n := p["model_name"].(string)
		keep[n] = true
		r := p["routing"].(map[string]any)
		if e.O.DryRun {
			b, _ := json.Marshal(p)
			sys.Dry("register router %s: %s", n, b)
			names = append(names, n)
			continue
		}
		out, err := lemonade.Post(e, "/api/v1/routing/validate", map[string]any{"policy": p, "prompt": "describe this picture", "has_images": true})
		if err != nil {
			sys.Warn("router %s: the policy does not validate (%v: %s); not registered", n, err, sys.FirstLines(string(out), 2))
			continue
		}
		var d struct {
			Decision struct {
				RouteTo string `json:"route_to"`
			} `json:"decision"`
		}
		_ = json.Unmarshal(out, &d)
		if d.Decision.RouteTo != r["candidates"].([]string)[1] {
			sys.Warn("router %s: an image request went to %q, not the vision model; not registered", n, d.Decision.RouteTo)
			continue
		}
		if out, err := lemonade.Post(e, routerRegister, p); err != nil {
			sys.Warn("router %s: Lemonade did not register it (%v: %s)", n, err, sys.FirstLines(string(out), 2))
			continue
		}
		sys.OK("router %s: images go to %s", n, r["candidates"].([]string)[1])
		names = append(names, n)
	}
	for _, old := range RouterNames() {
		if keep[old] {
			continue
		}
		if e.O.DryRun {
			sys.Dry("lemonade delete %s (router no longer needed)", old)
		} else if err := lemonade.CLI("delete", strings.TrimPrefix(old, "user.")); err != nil {
			sys.Warn("could not delete the old router %s (%v)", old, err)
		}
	}
	sort.Strings(names)
	b, _ := json.Marshal(names)
	sys.StateSet("routers", string(b))
}

// helperDevice puts a helper on the external GPU (the iGPU is device 0 by default). It keeps the helper's backend
// (the user's choice or the fastest measured): ROCm runs on the RX 9070 XT when llama.cpp was built for its
// architecture (measured: the 4B helper writes 185 t/s on ROCm, 124 on Vulkan). Vulkan otherwise.
func helperDevice(e *env.Env, o config.ModelOptions) config.ModelOptions {
	if !e.HW.HaveDGPU {
		return o
	}
	_, eg := gpuDevices(e)
	if o.Backend == "rocm" && !rocmForEGPU(e) {
		o.Backend = "vulkan"
	}
	o.Device = deviceFor(eg, o.Backend)
	return o
}

// rocmForEGPU: llama.cpp's ROCm build includes the external GPU's architecture (state llamacpp_targets, written
// by setup; for example "gfx1151;gfx1201").
func rocmForEGPU(e *env.Env) bool {
	if len(e.HW.DGPUs) == 0 || e.HW.DGPUs[0].GFX == "" {
		return false
	}
	return strings.Contains(sys.StateGet("llamacpp_targets"), e.HW.DGPUs[0].GFX)
}

// setMaxLoaded writes max_loaded_models (Lemonade must be stopped) and remembers it for setup.
func setMaxLoaded(e *env.Env, n int) {
	lemonade.ConfigSet(e, "max_loaded_models="+strconv.Itoa(n))
	sys.StateSet("max_loaded_models", strconv.Itoa(n))
}

// helperLine is the helpers' one-line summary for the plan output.
func helperLine(e *env.Env, list []config.Model) string {
	n, why := loadedAtOnce(e, list)
	s := fmt.Sprintf("%d chat model(s) loaded at once (%s)", n, why)
	var ids []string
	for _, p := range visionPairs(e, list) {
		ids = append(ids, p[0].ID+" -> "+p[1].ID)
	}
	if len(ids) > 0 {
		s += "; image requests: " + strings.Join(ids, ", ")
	}
	return s
}

// AgentModel is one installed chat model as the agent tools (dsh) list it.
type AgentModel struct {
	ID      string // Lemonade id (user.<name>, or the router user.<name>-Vision)
	Vision  bool   // accepts images (natively, or through the router)
	Ctx     int    // context in tokens
	Helper  bool
	Default bool // the default chat model (listed first)
}

// AgentModels lists the installed chat models (state file) and the registered routers.
func AgentModels(e *env.Env) []AgentModel {
	config.LoadCatalog(e.O)
	var out []AgentModel
	routerOf := map[string]bool{}
	for _, r := range RouterNames() {
		routerOf[r] = true
	}
	for _, m := range e.O.Catalog {
		if recordedDisk(m.ID) == "" || !servedChat(m) {
			continue
		}
		ctx := modelOpts(e, m).Ctx
		out = append(out, AgentModel{ID: lemonadeID(m), Vision: m.Has("vision"), Ctx: ctx, Default: m.Default})
		if routerOf[routerName(m)] {
			out = append(out, AgentModel{ID: routerName(m), Vision: true, Ctx: ctx})
		}
	}
	if t := DefaultTarget(); t != "" { // the fixed default name (follows the default model)
		for _, m := range out {
			if m.ID == t {
				out = append(out, AgentModel{ID: DefaultRouter, Vision: m.Vision || routerOf[t+"-Vision"], Ctx: m.Ctx, Default: true})
				break
			}
		}
		for i := range out { // user.Default is the default the clients start with
			if out[i].ID != DefaultRouter {
				out[i].Default = false
			}
		}
	}
	if HelperTarget() != "" { // the fixed name of the main helper (follows the loaded model)
		out = append(out, AgentModel{ID: HelperRouter, Ctx: 32768, Helper: true})
	}
	if AgentTarget() != "" { // the fixed name of the agent helper (subagent work; follows the loaded model)
		out = append(out, AgentModel{ID: AgentRouter, Ctx: 32768, Helper: true})
	}
	return out
}

// Speech lists the voice and speech-to-text models set to install.
func Speech(e *env.Env) []config.Model {
	config.LoadCatalog(e.O)
	var l []config.Model
	for _, m := range e.O.Catalog {
		if m.Install && (m.Type == "tts" || m.Type == "stt") {
			l = append(l, m)
		}
	}
	return l
}

// InstalledChat lists the installed chat models (state file): llama.cpp, vLLM and NPU ones.
func InstalledChat(e *env.Env) []config.Model {
	config.LoadCatalog(e.O)
	var l []config.Model
	for _, m := range e.O.Catalog {
		if recordedDisk(m.ID) != "" && servedChat(m) {
			l = append(l, m)
		}
	}
	return l
}

// Opts are the Lemonade load options of a model on this machine (context, backend, device, args).
func Opts(e *env.Env, m config.Model) config.ModelOptions { return modelOpts(e, m) }

// MainFile is the model's main GGUF file on disk (the first shard of a split file), "" when unknown.
func MainFile(m config.Model) string {
	var l []string
	for _, f := range recordedFiles(m.ID) {
		b := strings.ToLower(f[strings.LastIndex(f, "/")+1:])
		if strings.HasSuffix(b, ".gguf") && !strings.Contains(b, "mmproj") {
			l = append(l, f)
		}
	}
	sort.Strings(l)
	for _, f := range l {
		if strings.Contains(f, "-00001-of-") {
			return f
		}
	}
	if len(l) > 0 {
		return l[0]
	}
	return ""
}

// HelperUnit is llm-helper.service: helper-watch (helpers.go).
const HelperUnit = "llm-helper.service"

// setDefaultModel records the default chat model (state default_model) for llm-client and dsh.
func setDefaultModel(e *env.Env, list []config.Model) {
	def := ""
	if d, ok := defaultOf(list); ok {
		def = lemonadeID(d)
	}
	if e.O.DryRun {
		if def != "" {
			sys.Dry("load the default model %s after every lemond start (%s)", def, HelperUnit)
		}
		return
	}
	sys.StateSet("default_model", def)
}
