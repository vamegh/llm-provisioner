package models

// The helper model next to the main model, the Lemonade routers that send image requests of a chat model without
// vision to a vision model, and models Lemonade downloads itself (pull: speech, vLLM and NPU models).

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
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
	}
	return ""
}

// lemonadeID is the model's id in Lemonade: user.<name> for the models this tool registers, the registry name for
// pulled ones.
func lemonadeID(m config.Model) string {
	if pulled(m) && m.PullRepo != "" {
		return "user." + m.Pull
	}
	if pulled(m) {
		return m.Pull
	}
	return "user." + name(m)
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

// helperOf is the selected helper model (the first one marked helper).
// defaultOf is the default chat model of a list.
func defaultOf(list []config.Model) (config.Model, bool) {
	for _, m := range list {
		if m.Default {
			return m, true
		}
	}
	return config.Model{}, false
}

// startLoads: after a lemond start there is a helper to pin or a default model to load.
func startLoads() bool {
	return sys.StateGet("helper_pin") != "" || sys.StateGet("default_model") != ""
}

func helperOf(list []config.Model) (config.Model, bool) {
	for _, m := range list {
		if m.Helper {
			return m, true
		}
	}
	return config.Model{}, false
}

// mainModels are the selected chat models that are not the helper.
func mainModels(list []config.Model) []config.Model {
	var l []config.Model
	for _, m := range list {
		if servedChat(m) && !m.Helper {
			l = append(l, m)
		}
	}
	return l
}

// pairing decides how many chat models Lemonade keeps loaded (max_loaded_models): 2 when the helper can stay next to
// the biggest main model (on the external GPU, or both fit in the iGPU's memory), else 1 (the helper then swaps with
// the main model). It returns the number and a sentence for the output.
func pairing(e *env.Env, list []config.Model) (int, string) {
	h, ok := helperOf(list)
	if !ok {
		return 1, "no helper model selected: one chat model at a time"
	}
	if e.HW.HaveDGPU {
		if b, ok := limitBoth(e); ok {
			for _, m := range mainModels(list) {
				o := modelOpts(e, m)
				if strings.Contains(o.Device, ",") { // split over both GPUs: the helper uses part of the external GPU
					need := memAt(m, o.Ctx) + memAt(h, modelOpts(e, h).Ctx)
					if need > float64(b-headroomGiB) {
						return 1, fmt.Sprintf("helper %s and %s (both GPUs) do not fit together (%.0f GiB, limit %d): the helper is not pinned and swaps with the main model, every helper call reloads it (untick the helper or that model)", h.ID, m.ID, need, b-headroomGiB)
					}
				}
			}
		}
		return 2, fmt.Sprintf("helper %s on the external GPU, next to the main model", h.ID)
	}
	big, bigID := 0.0, ""
	for _, m := range mainModels(list) {
		if n := memAt(m, modelOpts(e, m).Ctx); n > big {
			big, bigID = n, m.ID
		}
	}
	need := big + memAt(h, modelOpts(e, h).Ctx)
	limit := float64(limitOne(e) - headroomGiB)
	if bigID == "" || need <= limit {
		return 2, fmt.Sprintf("helper %s next to the main model (%.0f of %.0f GiB)", h.ID, need, limit)
	}
	return 1, fmt.Sprintf("helper %s and %s do not fit together (%.0f GiB, limit %.0f): the helper is not pinned and swaps with the main model, every helper call reloads it (untick the helper or that model)", h.ID, bigID, need, limit)
}

// visionModel is the model image requests go to: the helper when it has vision, else the smallest selected chat model
// with vision.
func visionModel(list []config.Model) (config.Model, bool) {
	if h, ok := helperOf(list); ok && h.Has("vision") {
		return h, true
	}
	var best config.Model
	found := false
	for _, m := range list {
		if typeOf(m) == "chat" && !pulled(m) && m.Has("vision") && (!found || m.RAMGiB < best.RAMGiB) {
			best, found = m, true
		}
	}
	return best, found
}

// routerName is the Lemonade name of the router for a main model.
func routerName(m config.Model) string { return "user." + name(m) + "-Vision" }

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

// routers lists the routers this run wants: one per selected main model without vision, when a vision model exists.
func routers(list []config.Model) []map[string]any {
	v, ok := visionModel(list)
	if !ok {
		return nil
	}
	var out []map[string]any
	for _, m := range mainModels(list) {
		if !m.Has("vision") && m.ID != v.ID {
			out = append(out, routerPolicy(m, v))
		}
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
	want := routers(list)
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
		if out, err := lemonade.Post(e, "/api/v1/pull", p); err != nil {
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

// helperDevice puts the helper on the external GPU when there is one (Vulkan; the iGPU is device 0 by default).
func helperDevice(e *env.Env, o config.ModelOptions) config.ModelOptions {
	if !e.HW.HaveDGPU {
		return o
	}
	o.Backend = "vulkan"
	o.Device = "Vulkan1"
	if e.O.GPUFirst == "egpu" {
		o.Device = "Vulkan0"
	}
	return o
}

// setMaxLoaded writes max_loaded_models (Lemonade must be stopped) and remembers it for setup.
func setMaxLoaded(e *env.Env, n int) {
	lemonade.ConfigSet(e, "max_loaded_models="+strconv.Itoa(n))
	sys.StateSet("max_loaded_models", strconv.Itoa(n))
}

// helperLine is the helper's one-line summary for the plan output.
func helperLine(e *env.Env, list []config.Model) string {
	_, s := pairing(e, list)
	if v, ok := visionModel(list); ok {
		var ids []string
		for _, p := range routers(list) {
			ids = append(ids, strings.TrimPrefix(p["model_name"].(string), "user."))
		}
		if len(ids) > 0 {
			s += "; image requests of " + strings.Join(ids, ", ") + " go to " + v.ID
		}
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
		out = append(out, AgentModel{ID: lemonadeID(m), Vision: m.Has("vision"), Ctx: ctx, Helper: m.Helper, Default: m.Default})
		if routerOf[routerName(m)] {
			out = append(out, AgentModel{ID: routerName(m), Vision: true, Ctx: ctx})
		}
	}
	return out
}

// Helper is the helper model set to install (the first one), for verify and llm-provision eval.
func Helper(e *env.Env) (config.Model, bool) {
	config.LoadCatalog(e.O)
	var l []config.Model
	for _, m := range e.O.Catalog {
		if m.Install {
			l = append(l, m)
		}
	}
	return helperOf(l)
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

// HelperUnit loads the helper model pinned, and the default model (not pinned), after every start of lemond:
// Lemonade forgets a pin when it restarts and loads no model by itself.
// With the helper pinned and max_loaded_models 2, the helper keeps one slot and the main models share the other, so
// two main models never load together.
const HelperUnit = "llm-helper.service"

// setHelperPin records the model to pin (state helper_pin, "" = none) and writes the unit. Only a helper that fits
// next to every selected main model (pairing 2) is pinned; otherwise nothing is.
func setHelperPin(e *env.Env, list []config.Model, n int) {
	id, def := "", ""
	if h, ok := helperOf(list); ok && n == 2 {
		id = lemonadeID(h)
	}
	if d, ok := defaultOf(list); ok && !d.Helper {
		def = lemonadeID(d)
	}
	if e.O.DryRun {
		if id != "" {
			sys.Dry("pin the helper %s in Lemonade after every lemond start (%s)", id, HelperUnit)
		}
		if def != "" {
			sys.Dry("load the default model %s after every lemond start (%s)", def, HelperUnit)
		}
		return
	}
	sys.StateSet("helper_pin", id)
	sys.StateSet("default_model", def)
	sys.WriteFile("/etc/systemd/system/"+HelperUnit, fmt.Sprintf(`[Unit]
Description=Load the helper model pinned and the default model in Lemonade (llm-provision; state keys helper_pin, default_model)
After=lemond.service
BindsTo=lemond.service
PartOf=lemond.service

[Service]
Type=oneshot
RemainAfterExit=yes
TimeoutStartSec=600
ExecStart=%s helper-pin

[Install]
WantedBy=lemond.service
`, paths.BinPath), 0644, "")
	_ = sys.Run("systemctl", "daemon-reload")
	_ = sys.Run("systemctl", "enable", HelperUnit)
}

// PinHelper loads the recorded helper pinned (the start command of llm-helper.service; eval calls it again after
// llama-perplexity, which unloads every model). No recorded helper: nothing to do.
func PinHelper(e *env.Env) error {
	id, def := sys.StateGet("helper_pin"), sys.StateGet("default_model")
	if id == "" && def == "" {
		return nil
	}
	if !lemonade.WaitReady(e) {
		return fmt.Errorf("Lemonade does not answer")
	}
	if id != "" {
		out, err := lemonade.PostWait(e, "/api/v1/load", map[string]any{"model_name": id, "pinned": true}, 10*time.Minute)
		if err != nil {
			return fmt.Errorf("load %s pinned: %v: %s", id, err, sys.FirstLines(string(out), 3))
		}
		fmt.Println("helper " + id + " loaded and pinned")
	}
	if def != "" { // not pinned: a request for another chat model can replace it
		out, err := lemonade.PostWait(e, "/api/v1/load", map[string]any{"model_name": def}, 20*time.Minute)
		if err != nil {
			return fmt.Errorf("load the default model %s: %v: %s", def, err, sys.FirstLines(string(out), 3))
		}
		fmt.Println("default model " + def + " loaded")
	}
	return nil
}

// DefaultModel is the Lemonade id of the default chat model this server loads after every start ("" = none).
func DefaultModel() string { return sys.StateGet("default_model") }
