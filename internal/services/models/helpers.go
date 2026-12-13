package models

// The helpers of each chat model (models menu, HELPER): the main helper (titles, summaries, subagent work), a vision
// helper for image requests when the model has no vision, and the voice and speech-to-text models. Clients always
// call one fixed name for the main helper, the Lemonade router user.Helper; llm-helper.service (helper-watch) points
// it at the main helper of the chat model Lemonade has loaded and pins that model's helpers. A helper is only
// offered when it runs next to the model without either of them being unloaded.

import (
	"encoding/json"
	"fmt"
	"os"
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

const (
	roleMain   = "main"
	roleVision = "vision"
	roleVoice  = "voice"
	roleSTT    = "stt"
)

var helperRoles = []string{roleMain, roleVision, roleVoice, roleSTT}

var roleLabel = map[string]string{roleMain: "Main helper", roleVision: "Vision", roleVoice: "Voice", roleSTT: "Speech to text"}

var roleJob = map[string]string{
	roleMain:   "chat titles, summaries and subagent work (OpenCode, DeepSeek Harness)",
	roleVision: "requests with images, when the model has no vision",
	roleVoice:  "text to speech (Lemonade's MCP voice tool)",
	roleSTT:    "speech to text (Lemonade's MCP transcription tool)",
}

// roleAbility is the ability that makes a role built in.
var roleAbility = map[string]string{roleVision: "vision", roleVoice: "tts", roleSTT: "stt"}

// routerRegister registers (or updates) a router without pulling its models: /api/v1/pull of a collection pulls
// every component, and FastFlowLM downloads an NPU model again in full (9 GB on 2026-12-13).
const routerRegister = "/api/v1/models/register"

// HelperRouter is the fixed Lemonade name the clients call for the main helper.
const HelperRouter = "user.Helper"

// Where a helper runs.
const (
	placeSelf = "the model itself"
	placeEGPU = "external GPU"
	placeNPU  = "NPU"
	placeIGPU = "iGPU, next to the model"
	placeCall = "loaded when called (its own slot)"
)

var placeOrder = map[string]int{placeSelf: 0, placeEGPU: 1, placeNPU: 2, placeIGPU: 3, placeCall: 4}

// helperPick is the helper of one role of a main model.
type helperPick struct {
	Role    string
	Model   config.Model // empty ID = none
	Self    bool         // the main model does the job itself (main role)
	Place   string
	BuiltIn bool // the main model has this ability itself (vision, voice, speech to text)
	Chosen  bool // set in the config (helpers:), else the default
	Fits    bool // runs next to the main model without swapping
	Why     string
}

func (p helperPick) none() bool { return !p.Self && p.Model.ID == "" }

// name is what the pick is, for the menu ("this model itself", a model id, "none").
func (p helperPick) name() string {
	switch {
	case p.BuiltIn:
		return "built in"
	case p.Self:
		return "this model itself"
	case p.Model.ID == "":
		return "none"
	}
	return p.Model.ID
}

// helperMem is the memory a helper candidate needs in GiB (speech models: their ram_gib, at least 1).
func helperMem(e *env.Env, h config.Model) float64 {
	if typeOf(h) != "chat" {
		return float64(max(h.RAMGiB, 1))
	}
	return memAt(h, baseOpts(e, h).Ctx)
}

// pool is the memory a main model and its helpers use: on the iGPU (unified memory, the NPU's too) and on the
// external GPU. split = the main model runs on both GPUs, so the external GPU is not free.
type pool struct {
	igpu, egpu float64
	split      bool
}

func mainPool(e *env.Env, mainM config.Model) pool {
	o := baseOpts(e, mainM)
	return pool{igpu: memAt(mainM, o.Ctx), split: strings.Contains(o.Device, ",")}
}

// iLimit is the memory the iGPU pool may use: the iGPU alone, or both GPUs when the main model is split.
func iLimit(e *env.Env, p pool) float64 {
	if b, ok := limitBoth(e); ok && p.split {
		return float64(b - headroomGiB)
	}
	return float64(limitOne(e) - headroomGiB)
}

func eLimit(e *env.Env) float64 {
	if !e.HW.HaveDGPU || len(e.HW.DGPUs) == 0 || e.HW.DGPUs[0].VRAMGiB <= 0 {
		return 0
	}
	return e.HW.DGPUs[0].VRAMGiB - 1 - headroomGiB
}

// place is where helper h runs next to the main model with the memory p already uses, and whether it fits.
func place(e *env.Env, h config.Model, p pool) (string, bool) {
	need := helperMem(e, h)
	switch {
	case typeOf(h) != "chat":
		return placeCall, p.igpu+need <= iLimit(e, p)
	case h.Recipe == "flm": // the NPU computes, the memory is the same unified memory
		return placeNPU, p.igpu+need <= iLimit(e, p)
	case llamaChat(h) && !p.split && eLimit(e) > 0 && p.egpu+need <= eLimit(e):
		return placeEGPU, true
	}
	return placeIGPU, p.igpu+need <= iLimit(e, p)
}

// add counts a placed helper in the pool.
func (p pool) add(e *env.Env, h config.Model, where string) pool {
	if where == placeEGPU {
		p.egpu += helperMem(e, h)
	} else if where != placeSelf {
		p.igpu += helperMem(e, h)
	}
	return p
}

func findRow(rows []config.Model, id string) (config.Model, bool) {
	for _, r := range rows {
		if r.ID == id {
			return r, true
		}
	}
	return config.Model{}, false
}

// installedOrChosen: set to install (the menu's working copy or the config).
func installedOrChosen(r config.Model) bool { return r.Install }

// recommendedHelper is the catalog's recommended helper (helper: true).
func recommendedHelper(rows []config.Model) (config.Model, bool) { return helperOf(rows) }

// resolveHelpers picks the helper of every role for a main chat model: the user's choice (helpers: in the config),
// else the default. Defaults: main = the model itself; vision = the main helper when it has vision, else the smallest
// model with vision set to install that runs next to it; voice and speech to text = the installed ones.
func resolveHelpers(e *env.Env, rows []config.Model, mainM config.Model) []helperPick {
	p := mainPool(e, mainM)
	var out []helperPick
	set := mainM.Helpers
	// main helper
	mp := helperPick{Role: roleMain, Self: true, Place: placeSelf, Fits: true, Why: "the default: the model does its own helper jobs"}
	if v := set.Role(roleMain); v != "" && v != "self" && v != "none" {
		if h, ok := findRow(rows, v); ok {
			where, fits := place(e, h, p)
			mp = helperPick{Role: roleMain, Model: h, Place: where, Chosen: true, Fits: fits, Why: "your choice"}
			if !fits {
				mp.Why = "your choice, but it does not fit next to the model: one of them is unloaded when the other runs"
			}
			p = p.add(e, h, where)
		}
	} else if v == "self" {
		mp.Chosen, mp.Why = true, "your choice: the model does its own helper jobs"
	}
	out = append(out, mp)
	// vision, voice, speech to text
	for _, role := range []string{roleVision, roleVoice, roleSTT} {
		pk := helperPick{Role: role}
		v := set.Role(role)
		switch {
		case mainM.Has(roleAbility[role]):
			pk.BuiltIn, pk.Fits, pk.Why = true, true, "the model has "+roleAbility[role]+" built in"
		case v == "none":
			pk.Chosen, pk.Fits, pk.Why = true, true, "your choice: no helper"
		case v != "":
			if h, ok := findRow(rows, v); ok {
				where, fits := place(e, h, p)
				if role == roleVision && h.ID == mp.Model.ID {
					where, fits = mp.Place, mp.Fits
				} else {
					p = p.add(e, h, where)
				}
				pk = helperPick{Role: role, Model: h, Place: where, Chosen: true, Fits: fits, Why: "your choice"}
				if !fits {
					pk.Why = "your choice, but it does not fit next to the model: one of them is unloaded when the other runs"
				}
			}
		default:
			pk = defaultPick(e, rows, mainM, role, mp, p)
			if !pk.none() && !(role == roleVision && pk.Model.ID == mp.Model.ID) {
				p = p.add(e, pk.Model, pk.Place)
			}
		}
		out = append(out, pk)
	}
	return out
}

// defaultPick is the default helper of the vision, voice or speech-to-text role.
func defaultPick(e *env.Env, rows []config.Model, mainM config.Model, role string, mp helperPick, p pool) helperPick {
	pk := helperPick{Role: role, Fits: true}
	if role == roleVision && !mp.Self && mp.Model.Has("vision") {
		pk.Model, pk.Place, pk.Fits, pk.Why = mp.Model, mp.Place, mp.Fits, "the default: the main helper has vision"
		return pk
	}
	var l []config.Model
	for _, r := range rows {
		if r.ID == mainM.ID || !installedOrChosen(r) {
			continue
		}
		switch role {
		case roleVision:
			if servedChat(r) && r.Has("vision") && backendMissing(e, r) == "" {
				l = append(l, r)
			}
		default:
			if typeOf(r) == config.HelperRoleType[role] {
				l = append(l, r)
			}
		}
	}
	sort.SliceStable(l, func(a, b int) bool { return helperMem(e, l[a]) < helperMem(e, l[b]) })
	for _, r := range l {
		if where, fits := place(e, r, p); fits {
			pk.Model, pk.Place, pk.Why = r, where, "the default: the smallest one set to install that runs next to it"
			if role != roleVision {
				pk.Why = "the default: the one set to install"
			}
			return pk
		}
	}
	pk.Why = "none set to install fits next to it"
	if len(l) == 0 {
		pk.Why = "none set to install"
	}
	return pk
}

// helperCandidates lists what a role of a main model can use, best place first: for the main role "this model
// itself" first, then the models that run next to it without swapping (external GPU, NPU, iGPU), each with its
// place. The other roles' helpers count as already loaded.
func helperCandidates(e *env.Env, rows []config.Model, mainM config.Model, role string) []helperPick {
	picks := resolveHelpers(e, rows, mainM)
	poolFor := func(id string) pool { // the main model and the other roles' helpers (one model counts once)
		p := mainPool(e, mainM)
		seen := map[string]bool{id: true}
		for _, pk := range picks {
			if pk.Role != role && !pk.none() && !pk.Self && !pk.BuiltIn && !seen[pk.Model.ID] {
				seen[pk.Model.ID] = true
				p = p.add(e, pk.Model, pk.Place)
			}
		}
		return p
	}
	var out []helperPick
	if role == roleMain {
		out = append(out, helperPick{Role: role, Self: true, Place: placeSelf, Fits: true})
	} else {
		out = append(out, helperPick{Role: role, Fits: true})
	}
	var l []helperPick
	for _, r := range rows {
		if r.ID == mainM.ID || backendMissing(e, r) != "" || !fitsMachine(e, r) {
			continue
		}
		switch {
		case role == roleMain && !servedChat(r):
			continue
		case role == roleVision && !(servedChat(r) && r.Has("vision")):
			continue
		case (role == roleVoice || role == roleSTT) && typeOf(r) != config.HelperRoleType[role]:
			continue
		}
		where, fits := place(e, r, poolFor(r.ID))
		if role == roleVision && r.ID == picks[0].Model.ID && !picks[0].Self {
			where, fits = picks[0].Place, picks[0].Fits
		}
		if fits {
			l = append(l, helperPick{Role: role, Model: r, Place: where, Fits: true})
		}
	}
	sort.SliceStable(l, func(a, b int) bool {
		if l[a].Model.Helper != l[b].Model.Helper { // the recommended helper first
			return l[a].Model.Helper
		}
		if placeOrder[l[a].Place] != placeOrder[l[b].Place] {
			return placeOrder[l[a].Place] < placeOrder[l[b].Place]
		}
		return helperMem(e, l[a].Model) < helperMem(e, l[b].Model)
	})
	return append(out, l...)
}

// mainChats are the chat models set to install that Lemonade serves (they can be the main model).
func mainChats(list []config.Model) []config.Model {
	var l []config.Model
	for _, m := range list {
		if servedChat(m) && m.Install {
			l = append(l, m)
		}
	}
	return l
}

// loadedAtOnce is the number of chat models Lemonade keeps loaded (max_loaded_models): the main model, its main
// helper and its vision helper when they are other models, for the chat model that needs the most.
func loadedAtOnce(e *env.Env, list []config.Model) (int, string) {
	n, why := 1, "every chat model does its own helper jobs: one chat model at a time"
	for _, m := range mainChats(list) {
		ids := map[string]bool{}
		for _, pk := range resolveHelpers(e, list, m) {
			if (pk.Role == roleMain || pk.Role == roleVision) && !pk.none() && !pk.Self && !pk.BuiltIn && pk.Fits {
				ids[pk.Model.ID] = true
			}
		}
		if c := 1 + len(ids); c > n {
			var l []string
			for id := range ids {
				l = append(l, id)
			}
			sort.Strings(l)
			n, why = c, m.ID+" with its helpers "+strings.Join(l, ", ")
		}
	}
	return n, why
}

// onEGPU: the model is the main or vision helper of a chosen chat model and runs on the external GPU there.
func onEGPU(e *env.Env, m config.Model) bool {
	if !e.HW.HaveDGPU || !llamaChat(m) {
		return false
	}
	for _, mm := range mainChats(e.O.Catalog) {
		if mm.ID == m.ID {
			continue
		}
		for _, pk := range resolveHelpers(e, e.O.Catalog, mm) {
			if pk.Model.ID == m.ID && pk.Place == placeEGPU {
				return true
			}
		}
	}
	return false
}

// visionPairs are the (main model, vision helper) pairs that need a vision router.
func visionPairs(e *env.Env, list []config.Model) [][2]config.Model {
	var out [][2]config.Model
	for _, m := range mainChats(list) {
		if m.Has("vision") {
			continue
		}
		for _, pk := range resolveHelpers(e, list, m) {
			if pk.Role == roleVision && !pk.none() && !pk.BuiltIn && pk.Model.ID != m.ID {
				out = append(out, [2]config.Model{m, pk.Model})
			}
		}
	}
	return out
}

// helperRouterPolicy is the policy of user.Helper: every request goes to target.
func helperRouterPolicy(target string) map[string]any {
	return map[string]any{
		"version": "1", "model_name": HelperRouter, "recipe": "collection.router",
		"components": []string{target},
		"routing": map[string]any{"candidates": []string{target}, "default_model": target,
			"rules": []any{map[string]any{"id": "helper", "match": map[string]any{"min_total_chars": 0}, "route_to": target}}},
	}
}

// pointHelper registers user.Helper again so it sends every request to target (a Lemonade id).
func pointHelper(e *env.Env, target string) error {
	if out, err := lemonade.Post(e, routerRegister, helperRouterPolicy(target)); err != nil {
		return fmt.Errorf("register %s -> %s: %v: %s", HelperRouter, target, err, sys.FirstLines(string(out), 2))
	}
	sys.StateSet("helper_target", target)
	return nil
}

// registerHelperRouter registers user.Helper at apply time, so clients find it before a model is loaded: it points
// at the default model's main helper, else the recommended helper, else the first chat model set to install;
// llm-helper re-points it at the loaded model's main helper.
func registerHelperRouter(e *env.Env, list []config.Model) {
	target := ""
	if d, ok := defaultChat(list); ok {
		target = lemonadeID(d)
		if pk := resolveHelpers(e, list, d)[0]; !pk.Self {
			target = lemonadeID(pk.Model)
		}
	} else if h, ok := recommendedHelper(list); ok && h.Install {
		target = lemonadeID(h)
	} else if l := mainChats(list); len(l) > 0 {
		target = lemonadeID(l[0])
	}
	if target == "" {
		return
	}
	if e.O.DryRun {
		sys.Dry("register %s -> %s (llm-helper follows the loaded model)", HelperRouter, target)
		return
	}
	if err := pointHelper(e, target); err != nil {
		sys.Warn("%v", err)
		return
	}
	sys.OK("%s registered (now -> %s; llm-helper points it at the main helper of the loaded model)", HelperRouter, target)
}

// DefaultRouter is the fixed Lemonade name the clients (OpenCode through llm-client, dsh) use as their default
// model: a router that sends every request to the default chat model (default: true), image requests to its vision
// helper when it has no vision. Changing the default re-points it at the next models --apply; the clients keep
// calling user.Default.
const DefaultRouter = "user.Default"

// defaultRouterPolicy is the policy of user.Default for the default model; vision = its vision helper ("" = none:
// the default has vision itself, or no vision helper).
func defaultRouterPolicy(target, vision string) map[string]any {
	if vision == "" {
		p := helperRouterPolicy(target)
		p["model_name"] = DefaultRouter
		p["routing"].(map[string]any)["rules"] = []any{map[string]any{"id": "default", "match": map[string]any{"min_total_chars": 0}, "route_to": target}}
		return p
	}
	return map[string]any{
		"version": "1", "model_name": DefaultRouter, "recipe": "collection.router",
		"components": []string{target, vision},
		"routing": map[string]any{"candidates": []string{target, vision}, "default_model": target,
			"rules": []any{map[string]any{"id": "images-to-vision", "match": map[string]any{"has_images": true}, "route_to": vision}}},
	}
}

// registerDefaultRouter registers user.Default for the default chat model of the list (models set to install), or
// deletes it when there is no default. The target is recorded in the state file (default_router).
func registerDefaultRouter(e *env.Env, list []config.Model) {
	d, ok := defaultChat(list)
	if !ok {
		if sys.StateGet("default_router") != "" {
			if e.O.DryRun {
				sys.Dry("lemonade delete %s (no default model)", DefaultRouter)
				return
			}
			if err := lemonade.CLI("delete", DefaultRouter); err != nil {
				sys.Warn("could not delete %s (%v)", DefaultRouter, err)
			}
			sys.StateSet("default_router", "")
		}
		return
	}
	target, vision := lemonadeID(d), ""
	for _, p := range visionPairs(e, list) {
		if p[0].ID == d.ID {
			vision = lemonadeID(p[1])
		}
	}
	pol := defaultRouterPolicy(target, vision)
	if e.O.DryRun {
		b, _ := json.Marshal(pol)
		sys.Dry("register %s: %s", DefaultRouter, b)
		return
	}
	if out, err := lemonade.Post(e, routerRegister, pol); err != nil {
		sys.Warn("%s: Lemonade did not register it (%v: %s)", DefaultRouter, err, sys.FirstLines(string(out), 2))
		return
	}
	sys.StateSet("default_router", target)
	msg := ""
	if vision != "" {
		msg = ", images to " + vision
	}
	sys.OK("%s -> %s%s (OpenCode and dsh use it as their default model)", DefaultRouter, target, msg)
}

// DefaultTarget is the model user.Default points at ("" = not registered).
func DefaultTarget() string { return sys.StateGet("default_router") }

// ApplyRunning: models --apply is running (paths.ApplyMark names a live process; a mark left by a crashed apply
// counts as not running).
func ApplyRunning() bool {
	pid := strings.TrimSpace(sys.ReadFile(paths.ApplyMark))
	return pid != "" && pid != strconv.Itoa(os.Getpid()) && sys.FileExists("/proc/"+pid)
}

// HelperTarget is the model user.Helper points at now ("" = not registered yet).
func HelperTarget() string { return sys.StateGet("helper_target") }

// loadedModel is one entry of Lemonade's loaded models.
type loadedModel struct {
	Name   string `json:"model_name"`
	Pinned bool   `json:"pinned"`
}

func loadedModels(e *env.Env) ([]loadedModel, error) {
	b, err := lemonade.Get(e, "/api/v1/health")
	if err != nil {
		return nil, err
	}
	var r struct {
		Loaded []loadedModel `json:"all_models_loaded"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	return r.Loaded, nil
}

func sameID(a, b string) bool {
	return strings.TrimPrefix(a, "user.") == strings.TrimPrefix(b, "user.")
}

// loadedMain is the main chat model Lemonade has loaded: an unpinned chat model of the catalog that is not the main
// or vision helper of another loaded one; with several, the last in Lemonade's list. Catalog entries that share one
// Lemonade model: the one with helpers set. ok = false when none is.
func loadedMain(e *env.Env, cat []config.Model, l []loadedModel) (config.Model, bool) {
	var found []config.Model
	for _, x := range l {
		if x.Pinned {
			continue
		}
		var best config.Model
		for _, m := range cat {
			if servedChat(m) && m.Install && sameID(lemonadeID(m), x.Name) && (best.ID == "" || (best.Helpers == nil && m.Helpers != nil)) {
				best = m
			}
		}
		if best.ID != "" {
			found = append(found, best)
		}
	}
	helperOfOther := func(id string) bool {
		for _, o := range found {
			if o.ID == id {
				continue
			}
			for _, pk := range resolveHelpers(e, cat, o) {
				if (pk.Role == roleMain || pk.Role == roleVision) && !pk.Self && pk.Model.ID == id {
					return true
				}
			}
		}
		return false
	}
	for i := len(found) - 1; i >= 0; i-- {
		if !helperOfOther(found[i].ID) {
			return found[i], true
		}
	}
	if len(found) > 0 {
		return found[len(found)-1], true
	}
	return config.Model{}, false
}

// applyHelpers makes Lemonade serve the helpers of main model mm: user.Helper points at its main helper, its main
// and vision helpers are loaded pinned (they fit next to it), helpers it no longer needs are unpinned, its voice and
// speech-to-text models are loaded.
func applyHelpers(e *env.Env, mm config.Model, l []loadedModel) error {
	picks := resolveHelpers(e, e.O.Catalog, mm)
	target := lemonadeID(mm)
	want := map[string]bool{}
	var load []string
	for _, pk := range picks {
		switch {
		case pk.BuiltIn || pk.none() || pk.Self:
		case pk.Role == roleMain || pk.Role == roleVision:
			if pk.Role == roleMain {
				target = lemonadeID(pk.Model)
			}
			if pk.Fits {
				want[lemonadeID(pk.Model)] = true
			}
		default:
			load = append(load, lemonadeID(pk.Model))
		}
	}
	if HelperTarget() != target {
		if err := pointHelper(e, target); err != nil {
			return err
		}
		fmt.Printf("%s -> %s (main model %s)\n", HelperRouter, target, mm.ID)
	}
	var old []string
	_ = json.Unmarshal([]byte(sys.StateGet("helper_pinned")), &old)
	if h := sys.StateGet("helper_pin"); h != "" { // pinned by an older llm-provision (one helper for every model)
		old = append(old, h)
		defer sys.StateSet("helper_pin", "")
	}
	for _, id := range old {
		if !want[id] {
			if _, err := lemonade.Post(e, "/internal/pin", map[string]any{"model_name": id, "pinned": false}); err == nil {
				fmt.Println("helper " + id + " unpinned")
			}
		}
	}
	var pinned []string
	for id := range want {
		is := false
		for _, x := range l {
			if sameID(x.Name, id) && x.Pinned {
				is = true
			}
		}
		if !is {
			if out, err := lemonade.PostWait(e, "/api/v1/load", map[string]any{"model_name": id, "pinned": true}, 10*time.Minute); err != nil {
				return fmt.Errorf("load %s pinned: %v: %s", id, err, sys.FirstLines(string(out), 3))
			}
			fmt.Println("helper " + id + " loaded and pinned")
		}
		pinned = append(pinned, id)
	}
	sort.Strings(pinned)
	b, _ := json.Marshal(pinned)
	sys.StateSet("helper_pinned", string(b))
	for _, id := range load {
		if _, err := lemonade.PostWait(e, "/api/v1/load", map[string]any{"model_name": id}, 10*time.Minute); err != nil {
			fmt.Printf("%s not loaded: %v\n", id, err)
		}
	}
	return nil
}

// defaultChat is the default chat model of the catalog (default: true).
func defaultChat(cat []config.Model) (config.Model, bool) {
	for _, m := range mainChats(cat) {
		if m.Default {
			return m, true
		}
	}
	return config.Model{}, false
}

// PinHelper loads the default model when no main model is loaded, then the helpers of the loaded main model (the
// helpers of the default model when none is). Run once by llm-provision eval, perplexity and bench after their
// tests, which unload every model.
func PinHelper(e *env.Env) error {
	config.LoadCatalog(e.O)
	if !lemonade.WaitReady(e) {
		return fmt.Errorf("Lemonade does not answer")
	}
	l, err := loadedModels(e)
	if err != nil {
		return err
	}
	mm, ok := loadedMain(e, e.O.Catalog, l)
	if !ok {
		d, has := defaultChat(e.O.Catalog)
		if !has {
			return nil
		}
		if out, err := lemonade.PostWait(e, "/api/v1/load", map[string]any{"model_name": lemonadeID(d)}, 20*time.Minute); err != nil {
			return fmt.Errorf("load the default model %s: %v: %s", d.ID, err, sys.FirstLines(string(out), 3))
		}
		fmt.Println("default model " + lemonadeID(d) + " loaded")
		mm = d
		if l, err = loadedModels(e); err != nil {
			return err
		}
	}
	return applyHelpers(e, mm, l)
}

// helperPoll is how often helper-watch looks at the loaded models.
const helperPoll = 2 * time.Second

// HelperWatch is the start command of llm-helper.service: it loads the default model once, then every 2 seconds
// serves the helpers of the main model Lemonade has loaded (the default model's helpers when none is). It pauses
// while eval, perplexity or bench run (they load and unload models themselves).
func HelperWatch(e *env.Env) {
	for ApplyRunning() { // models --apply is registering models and routers: no model load until it has ended
		time.Sleep(helperPoll)
	}
	if err := PinHelper(e); err != nil {
		fmt.Println("start: " + err.Error())
	}
	last, mtime := "", fileTime(e.O.ConfigFile)
	prev := map[string]bool{}
	for {
		time.Sleep(helperPoll)
		if EvalRunning() != "" || ApplyRunning() {
			continue
		}
		if t := fileTime(e.O.ConfigFile); !t.Equal(mtime) { // the menu saved: read the helpers again
			mtime = t
			f := config.Defaults()
			f.ConfigFile = e.O.ConfigFile
			config.Load(f, f.ConfigFile)
			e.O = f
			last = ""
		}
		config.LoadCatalog(e.O)
		l, err := loadedModels(e)
		if err != nil {
			continue
		}
		mm, ok := watchMain(e, l, prev, last)
		prev = map[string]bool{}
		for _, x := range l {
			prev[strings.TrimPrefix(x.Name, "user.")] = true
		}
		if !ok {
			if mm, ok = defaultChat(e.O.Catalog); !ok {
				continue
			}
		}
		if mm.ID == last {
			continue
		}
		if err := applyHelpers(e, mm, l); err != nil {
			fmt.Println(mm.ID + ": " + err.Error())
			continue
		}
		last = mm.ID
	}
}

// watchMain is the main model between two polls: a chat model that was not loaded at the last poll (a switch),
// else the current main model while it stays loaded, else loadedMain.
func watchMain(e *env.Env, l []loadedModel, prev map[string]bool, last string) (config.Model, bool) {
	var fresh []loadedModel
	stay := false
	for _, x := range l {
		if !prev[strings.TrimPrefix(x.Name, "user.")] {
			fresh = append(fresh, x)
		}
		if m, ok := findRow(e.O.Catalog, last); ok && sameID(lemonadeID(m), x.Name) {
			stay = true
		}
	}
	if len(prev) > 0 {
		if m, ok := loadedMain(e, e.O.Catalog, fresh); ok {
			return m, true
		}
		if stay {
			return findRow(e.O.Catalog, last)
		}
	}
	return loadedMain(e, e.O.Catalog, l)
}

func fileTime(f string) time.Time {
	st, err := os.Stat(f)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

// writeHelperUnit writes llm-helper.service: helper-watch, bound to lemond.
func writeHelperUnit(e *env.Env) {
	if e.O.DryRun {
		sys.Dry("write /etc/systemd/system/%s (helper-watch: %s follows the loaded model, every %s)", HelperUnit, HelperRouter, helperPoll)
		return
	}
	sys.WriteFile("/etc/systemd/system/"+HelperUnit, fmt.Sprintf(`[Unit]
Description=Helpers of the loaded chat model: points %s at its main helper, pins its helpers, loads the default model at start (llm-provision helper-watch)
After=lemond.service
BindsTo=lemond.service
PartOf=lemond.service

[Service]
Type=simple
ExecStart=%s helper-watch
Restart=on-failure
RestartSec=5

[Install]
WantedBy=lemond.service
`, HelperRouter, paths.BinPath), 0644, "")
	_ = sys.Run("systemctl", "daemon-reload")
	_ = sys.Run("systemctl", "enable", HelperUnit)
}
