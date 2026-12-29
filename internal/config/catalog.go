package config

import (
	_ "embed"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"llm-provisioner/internal/sys"
)

type ModelOptions struct {
	Ctx     int    `json:"ctx,omitempty" yaml:"ctx,omitempty"`
	Backend string `json:"backend,omitempty" yaml:"backend,omitempty"` // vulkan | rocm
	Device  string `json:"device,omitempty" yaml:"device,omitempty"`   // e.g. Vulkan0, ROCm0, Vulkan0,Vulkan1 (default: first GPU of the backend)
	Args    string `json:"args,omitempty" yaml:"args,omitempty"`       // extra llama-server args ("-ngl all -fit off" is always added)
	// Slots is how many requests the model serves at once (models menu, SLOTS; Lemonade's recipe option
	// parallel_requests, for llama.cpp and Gufo), each with the full ctx; 0 or 1 = one at a time. Every slot has its
	// own KV cache, so the memory for the context grows with it.
	Slots int `json:"slots,omitempty" yaml:"slots,omitempty"`
	// Parallel is obsolete (read from older config files only; migrateRows moves it to slots).
	Parallel int `json:"-" yaml:"parallel,omitempty"`
}

// MaxSlots is the most slots Lemonade accepts (parallel_requests 1 to 8).
const MaxSlots = 8

// SlotCount is the number of slots (at least 1).
func (o ModelOptions) SlotCount() int { return max(o.Slots, 1) }

// TotalCtx is the context the memory is for: ctx for each slot (Lemonade starts llama-server with slots x ctx_size;
// Gufo reserves a full context per session).
func (o ModelOptions) TotalCtx() int { return o.Ctx * o.SlotCount() }

// Sampling: the model maker's recommended llama-server sampling defaults (clients can still override per request).
// Only the fields that are set are written. 0 is a real value for top_k / min_p ("disabled"), so fields are pointers.
type Sampling struct {
	Temp          *float64 `json:"temp,omitempty" yaml:"temp,omitempty"`
	TopP          *float64 `json:"top_p,omitempty" yaml:"top_p,omitempty"`
	TopK          *int     `json:"top_k,omitempty" yaml:"top_k,omitempty"`
	MinP          *float64 `json:"min_p,omitempty" yaml:"min_p,omitempty"`
	RepeatPenalty *float64 `json:"repeat_penalty,omitempty" yaml:"repeat_penalty,omitempty"`
	PresencePen   *float64 `json:"presence_penalty,omitempty" yaml:"presence_penalty,omitempty"`
	Source        string   `json:"source,omitempty" yaml:"source,omitempty"` // where the values come from (model card, GGUF metadata)
}

func (s *Sampling) Args() string {
	if s == nil {
		return ""
	}
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	var a []string
	if s.Temp != nil {
		a = append(a, "--temp", f(*s.Temp))
	}
	if s.TopP != nil {
		a = append(a, "--top-p", f(*s.TopP))
	}
	if s.TopK != nil {
		a = append(a, "--top-k", strconv.Itoa(*s.TopK))
	}
	if s.MinP != nil {
		a = append(a, "--min-p", f(*s.MinP))
	}
	if s.RepeatPenalty != nil {
		a = append(a, "--repeat-penalty", f(*s.RepeatPenalty))
	}
	if s.PresencePen != nil {
		a = append(a, "--presence-penalty", f(*s.PresencePen))
	}
	return strings.Join(a, " ")
}

type HFFile struct {
	Repo    string   `json:"repo" yaml:"repo"`
	Dir     string   `json:"dir" yaml:"dir"`         // folder below the model disk's models folder
	Include []string `json:"include" yaml:"include"` // glob patterns of repo paths
}

type HFLink struct {
	Link   string `json:"link" yaml:"link"`     // path below the model disk's models folder
	Target string `json:"target" yaml:"target"` // symlink target: bare file name = same folder; "dir/file" = below the models folder
}

type HFSpec struct {
	Files  []HFFile `json:"files" yaml:"files"`
	Links  []HFLink `json:"links,omitempty" yaml:"links,omitempty"`
	Expose []string `json:"expose" yaml:"expose"` // globs below the models folder: the main model file and the vision file
	Readme string   `json:"readme,omitempty" yaml:"readme,omitempty"`
}

type Model struct {
	ID           string            `json:"id" yaml:"id"`
	Engine       string            `json:"engine,omitempty" yaml:"engine,omitempty"` // engine row: the Lemonade engine (EngineList name) that runs the files of base; id is <engine>@<base>
	Base         string            `json:"base,omitempty" yaml:"base,omitempty"`     // engine row: the id of the catalog model whose files it runs (no download of its own)
	Description  string            `json:"description,omitempty" yaml:"description,omitempty"`
	Type         string            `json:"type,omitempty" yaml:"type,omitempty"`                   // chat (default) | stt | tts | embedding | rerank | audio | image | video
	Family       string            `json:"family,omitempty" yaml:"family,omitempty"`               // base model family (Qwen, DeepSeek, ...); builds of a model belong to its family
	Install      bool              `json:"install" yaml:"install"`                                 // chosen in the menu: downloaded and configured
	Disk         string            `json:"disk,omitempty" yaml:"disk,omitempty"`                   // system | data (second disk); empty = system
	ContextSize  int               `json:"context_size,omitempty" yaml:"context_size,omitempty"`   // context in tokens; 0 = the recommended options.ctx
	Source       string            `json:"source,omitempty" yaml:"source,omitempty"`               // owner/repo:VARIANT on Hugging Face (VARIANT = folder, file name or part of it)
	LemonadeName string            `json:"lemonade_name,omitempty" yaml:"lemonade_name,omitempty"` // obsolete (read from older config files only; MigrateNamesToIDs): the Lemonade name is the id
	MMProj       string            `json:"mmproj,omitempty" yaml:"mmproj,omitempty"`               // vision file in the repo (with source)
	HF           *HFSpec           `json:"hf,omitempty" yaml:"hf,omitempty"`
	SizeGB       int               `json:"size_gb,omitempty" yaml:"size_gb,omitempty"` // download size
	RAMGiB       int               `json:"ram_gib,omitempty" yaml:"ram_gib,omitempty"` // memory the model needs (GPU memory limit check)
	NeedsDGPU    bool              `json:"needs_dgpu,omitempty" yaml:"needs_dgpu,omitempty"`
	NativeCtx    int               `json:"native_ctx,omitempty" yaml:"native_ctx,omitempty"`               // longest context the model supports
	TestedCtx    int               `json:"tested_ctx,omitempty" yaml:"tested_ctx,omitempty"`               // longest context that passed our real-prompt test
	SpeedTPS     float64           `json:"speed_tps,omitempty" yaml:"speed_tps,omitempty"`                 // measured generation speed, tokens/s (0 = not measured)
	SpeedEst     bool              `json:"speed_estimate,omitempty" yaml:"speed_estimate,omitempty"`       // true = speed_tps is an estimate, not a measurement
	KVGiBPer100k float64           `json:"kv_gib_per_100k,omitempty" yaml:"kv_gib_per_100k,omitempty"`     // KV cache memory per 100,000 tokens of context (0 = unknown)
	Rank         string            `json:"rank,omitempty" yaml:"rank,omitempty"`                           // calculated from eval (RankByEval), written for reading
	Notes        string            `json:"notes,omitempty" yaml:"notes,omitempty"`                         // shown in the menu's help pane
	Sampling     *Sampling         `json:"sampling,omitempty" yaml:"sampling,omitempty"`                   // maker's recommended sampling, written as llama-server args
	SamplingSet  *Sampling         `json:"sampling_override,omitempty" yaml:"sampling_override,omitempty"` // the user's changes (models menu, SAMPLING): a value set here replaces the maker's
	Backend      string            `json:"backend,omitempty" yaml:"backend,omitempty"`                     // the user's backend choice (rocm | vulkan); empty = the fastest one llm-provision bench measured, else options.backend
	Engines      []string          `json:"-" yaml:"engines,omitempty,flow"`                                // obsolete (read from older config files only; MigrateEngineRows makes an engine row per engine)
	Bench        *BenchResult      `json:"bench,omitempty" yaml:"bench,omitempty"`                         // result of llm-provision bench (ROCm vs Vulkan)
	Options      ModelOptions      `json:"options" yaml:"options,omitempty"`                               // recommended Lemonade load options (ctx = recommended context)
	DGPU         *ModelOptions     `json:"dgpu,omitempty" yaml:"dgpu,omitempty"`                           // overrides when the external GPU is present
	Abilities    []string          `json:"abilities,omitempty" yaml:"abilities,omitempty"`                 // what the model does natively (vision, tts, stt, image, tools); vision is also implied by mmproj
	Helper       bool              `json:"helper,omitempty" yaml:"helper,omitempty"`                       // the recommended helper (tested as one): listed first after "this model itself" in the HELPER menu
	Helpers      *HelperSet        `json:"helpers,omitempty" yaml:"helpers,omitempty"`                     // a chat model's helpers (models menu, HELPER); missing = the defaults
	Default      bool              `json:"default,omitempty" yaml:"default,omitempty"`                     // the default chat model: loaded after every Lemonade start, the one OpenCode and dsh start with
	Pull         string            `json:"pull,omitempty" yaml:"pull,omitempty"`                           // Lemonade registry name: Lemonade downloads and runs it itself (speech, vLLM and NPU models)
	Recipe       string            `json:"recipe,omitempty" yaml:"recipe,omitempty"`                       // for pull models: the Lemonade backend: vllm (setup: vLLM), flm (setup: NPU), whispercpp, kokoro, thenoise, sd-cpp; comfyui = an image / video model ComfyUI runs (files from hf:, workflow:)
	Workflow     string            `json:"workflow,omitempty" yaml:"workflow,omitempty"`                   // comfyui: the built-in API workflow (internal/services/comfyui/workflows/<name>.json)
	Generation   *Generation       `json:"generation,omitempty" yaml:"generation,omitempty"`               // image / video models: the default size, steps and guidance (the workflow's and the bench's defaults)
	PullRepo     string            `json:"pull_repo,omitempty" yaml:"pull_repo,omitempty"`                 // for pull models from Hugging Face: repo[:file]; Lemonade registers it as user.<pull> with the recipe
	EvalScore    string            `json:"-" yaml:"eval_score,omitempty"`                                  // old (before eval: blocks); read so older files load, removed on save
	Eval         *EvalResult       `json:"eval,omitempty" yaml:"eval,omitempty"`                           // result of llm-provision eval; the rank is calculated from it
	Perplexity   *PerplexityResult `json:"perplexity,omitempty" yaml:"perplexity,omitempty"`               // result of llm-provision perplexity (information, not in the rank)
	HelperEval   *HelperEvalResult `json:"helper_eval,omitempty" yaml:"helper_eval,omitempty"`             // result of llm-provision eval --helper (the helper jobs; not in the rank)
}

// HelperEvalResult is the result of llm-provision eval --helper for one model (the jobs a helper does next to the
// main model). Points per group (weights in internal/eval/helper.go): tools 20, explore 30, code 15 (code question
// 10 + bug 5), json 10, title 5 (title 2.5 + summary format 2.5), vision 20; Score = their sum, 0-100 (a model
// without vision: the other groups scaled from 80 to 100). Thinking gives no points; it is noted.
type HelperEvalResult struct {
	Date           string  `json:"date" yaml:"date"`
	Score          float64 `json:"score" yaml:"score"`
	Tools          float64 `json:"tools" yaml:"tools"`                                         // of 20: two tool loops on a small repo, 3 runs each
	Explore        float64 `json:"explore" yaml:"explore"`                                     // of 30: three explore loops on the embedded source snapshot, 3 runs each
	Code           float64 `json:"code" yaml:"code"`                                           // of 15: the code question (10) and the bug (5)
	JSON           float64 `json:"json" yaml:"json"`                                           // of 10: the JSON extraction
	Title          float64 `json:"title" yaml:"title"`                                         // of 5: the title (2.5) and the summary's 5-bullet format (2.5)
	Vision         float64 `json:"vision,omitempty" yaml:"vision,omitempty"`                   // of 20 (models with vision only)
	HasVision      bool    `json:"has_vision,omitempty" yaml:"has_vision,omitempty"`           // the vision jobs ran
	Seconds        float64 `json:"seconds" yaml:"seconds"`                                     // average time of a short answer (title, code, bug, json)
	TPS            float64 `json:"tps,omitempty" yaml:"tps,omitempty"`                         // average writing speed, tokens/s
	Thinking       bool    `json:"thinking,omitempty" yaml:"thinking,omitempty"`               // some answer had reasoning (a helper should not think)
	ReasoningChars int     `json:"reasoning_chars,omitempty" yaml:"reasoning_chars,omitempty"` // reasoning characters of all requests
	Failed         int     `json:"failed,omitempty" yaml:"failed,omitempty"`                   // requests that failed (server errors): the score is too low
	Device         string  `json:"device,omitempty" yaml:"device,omitempty"`                   // the GPU it ran on (as a helper)
	Minutes        int     `json:"minutes" yaml:"minutes"`
}

// Generation are the defaults of an image or video model: what its workflow uses when a request does not say.
type Generation struct {
	Width    int     `json:"width,omitempty" yaml:"width,omitempty"`
	Height   int     `json:"height,omitempty" yaml:"height,omitempty"`
	Steps    int     `json:"steps,omitempty" yaml:"steps,omitempty"`
	CFG      float64 `json:"cfg,omitempty" yaml:"cfg,omitempty"`
	Frames   int     `json:"frames,omitempty" yaml:"frames,omitempty"` // video: frames per clip
	FPS      int     `json:"fps,omitempty" yaml:"fps,omitempty"`       // video
	Negative string  `json:"negative,omitempty" yaml:"negative,omitempty"`
}

// Comfy: an image or video model ComfyUI runs (this tool downloads its files into ComfyUI's model folders).
func (m Model) Comfy() bool { return m.Recipe == "comfyui" }

// Media: an image or video model (ComfyUI or one of Lemonade's image engines).
func (m Model) Media() bool { return m.Type == "image" || m.Type == "video" }

// HelperSet are the helpers of one chat model. Empty = the default (see resolveHelpers in the models package):
// main = the model itself, agent = the main helper, vision = the main helper when it has vision, else the
// recommended helper when it has vision and fits, else the smallest vision model that runs next to it, voice /
// speech to text = the installed ones. "none" = no helper for that role,
// "self" (main and agent) = the model itself, else the id of a catalog model. agent empty (or none) = the main helper.
type HelperSet struct {
	Main   string `json:"main,omitempty" yaml:"main,omitempty"`     // titles, summaries (a chat model)
	Agent  string `json:"agent,omitempty" yaml:"agent,omitempty"`   // subagent and explore work (a chat model; default the main helper)
	Vision string `json:"vision,omitempty" yaml:"vision,omitempty"` // image requests when the model has no vision (a chat model with vision)
	Voice  string `json:"voice,omitempty" yaml:"voice,omitempty"`   // text to speech (a tts model)
	STT    string `json:"stt,omitempty" yaml:"stt,omitempty"`       // speech to text (an stt model)
}

// Role is one field of the set by name: main, agent, vision, voice or stt.
func (h *HelperSet) Role(role string) string {
	if h == nil {
		return ""
	}
	return map[string]string{"main": h.Main, "agent": h.Agent, "vision": h.Vision, "voice": h.Voice, "stt": h.STT}[role]
}

// SetRole changes one field; an empty set afterwards is nil (nothing written to the config file).
func SetRole(h *HelperSet, role, v string) *HelperSet {
	n := HelperSet{}
	if h != nil {
		n = *h
	}
	switch role {
	case "main":
		n.Main = v
	case "agent":
		n.Agent = v
	case "vision":
		n.Vision = v
	case "voice":
		n.Voice = v
	case "stt":
		n.STT = v
	}
	if n == (HelperSet{}) {
		return nil
	}
	return &n
}

// HelperRoleType is the model type each role takes.
var HelperRoleType = map[string]string{"main": "chat", "agent": "chat", "vision": "chat", "voice": "tts", "stt": "stt"}

// PullRecipes are the Lemonade backends a pull model can name (halogen, ds4, rocmfpx, loom, strata: Lemonade's
// engines, for registry models that only those engines run).
var PullRecipes = []string{"vllm", "flm", "whispercpp", "kokoro", "halogen", "ds4", "rocmfpx", "loom", "strata", "thenoise", "sd-cpp"}

// Engine is one of Lemonade's optional engines: the container ("guest") engines, which Lemonade runs on Linux on the
// Strix Halo iGPU (gfx1151) only, one podman container per loaded model, and the experimental native Loom and
// Python Strata backends (see EngineRuns and the setup help for the GPU they use).
type Engine struct {
	Name    string // the name in the config file (engines:) and in an engine row's Lemonade name (user.<name>@<id>, RowID)
	Backend string // Lemonade's recipe:backend (lemonade backends install ...)
	Recipe  string // the recipe a catalog model gets when it is registered for this engine
	Label   string // shown in the menus
	Image   bool   // an image / video engine (TheNoise, sd-cpp): runs Lemonade's image models, never a chat engine row
}

// EngineList are the engines setup can install, in the order the menus show them.
var EngineList = []Engine{
	{"gufo", "gufo:rocm", "gufo", "Gufo", false},
	{"halogen", "halogen:rocm", "halogen", "Halogen", false},
	{"ds4", "ds4:rocm", "ds4", "DS4 (DwarfStar)", false},
	{"rocmfpx", "rocmfpx:rocm", "rocmfpx", "ROCm FPX (llama.cpp fork)", false},
	{"loom", "loom:hrx", "loom", "Loom (AMD HRX)", false},
	{"strata", "strata:rocm", "strata", "Strata", false},
	{"nathanw", "llamacpp:nathanw", "llamacpp", "llama.cpp nathanw (Vulkan fork)", false},
	{"halobox", "llamacpp:halobox", "llamacpp", "llama.cpp Halo Box (ROCm fork)", false},
	{"thenoise", "thenoise:rocm", "thenoise", "TheNoise (images and video)", true},
	{"sd-cpp", "sd-cpp:rocm", "sd-cpp", "stable-diffusion.cpp (images)", true},
}

// EngineByName finds an engine of EngineList.
func EngineByName(n string) (Engine, bool) {
	for _, x := range EngineList {
		if x.Name == n {
			return x, true
		}
	}
	return Engine{}, false
}

// EngineNames are the names of EngineList.
func EngineNames() []string {
	var l []string
	for _, x := range EngineList {
		l = append(l, x.Name)
	}
	return l
}

// EngineOfRecipe is the engine of a pull model's recipe (halogen, ds4, rocmfpx, loom, strata); ok = false for other
// recipes.
func EngineOfRecipe(recipe string) (Engine, bool) {
	for _, x := range EngineList {
		if x.Recipe == recipe && x.Recipe != "llamacpp" {
			return x, true
		}
	}
	return Engine{}, false
}

// EngineTakesCtx says whether an engine recipe takes Lemonade's ctx_size option. Loom does not: its context is
// fixed by the package's preset (Lemonade's loom descriptor has uses_ctx_size false, so ctx_size is dropped).
func EngineTakesCtx(recipe string) bool { return recipe != "loom" }

// EngineSep joins an engine and a model's id in an engine row's id (and so its Lemonade name user.<engine>@<id>).
// Lemonade accepts any character after "user." (canonical_id.h; container names escape it), and OpenCode splits
// model references at the first "/" only.
const EngineSep = "@"

// RowID is the id of the engine row that runs base's files on an engine: <engine>@<base>.
func RowID(engine, base string) string { return engine + EngineSep + base }

// OldEngineEntry is the Lemonade name (without "user.") an older llm-provision registered a model's engine under:
// <id>@<engine> (deleted by the next models apply, see MigrateEngineRows).
func OldEngineEntry(id, engine string) string { return id + EngineSep + engine }

// gufoModels are the models Gufo has kernels for (its README, gufo-org/gufo, 2026-12): parts of the repo name.
var gufoModels = []string{"qwen3.8-27b", "qwen3.8-flash-next", "qwen4-35b-a3b", "deepseek-v4", "nemochonk-nano", "inkling-2-mini"}

// EngineRuns says whether an engine can run a catalog model's own files ("" = it can, else why not). Only GGUF
// chat models this tool downloads qualify. The llama.cpp forks (nathanw, halobox, rocmfpx) take any GGUF; Gufo
// only the models it has kernels for; DS4 only antirez's own GGUFs; Halogen only its .hgn files (never a GGUF);
// Loom and Strata only their Lemonade registry entries (see the cases).
// A model that passes can still fail to load: the bench and the load report it.
func EngineRuns(m Model, engine string) string {
	x, ok := EngineByName(engine)
	if !ok {
		return engine + " is not an engine"
	}
	if m.Pull != "" || (m.Type != "" && m.Type != "chat") {
		return "only GGUF chat models this tool downloads can be registered for another engine"
	}
	repos := strings.ToLower(strings.SplitN(m.Source, ":", 2)[0])
	if m.HF != nil {
		for _, f := range m.HF.Files {
			repos += " " + strings.ToLower(f.Repo)
		}
	}
	switch x.Name {
	case "halogen":
		return "Halogen runs only its own .hgn files (its models are separate catalog entries)"
	case "loom":
		// Lemonade v2026.52.0 loom_server.cpp, LoomOps::validate_registration_checkpoint: a Loom checkpoint is a
		// whole package repo (org/name, no file or path); its GGUF comes from the package's pinned Hugging Face
		// origin (loom_bundle.cpp read_origins), downloaded by Lemonade.
		return "Loom runs only its own packages (loom-fun/*-loom, downloaded by Lemonade; its models are separate catalog entries)"
	case "strata":
		// strata_server.cpp: StrataOps::validate_registration_checkpoint refuses a split GGUF (-00001-of-, every
		// Flash-Next build) and load needs one of the registry's checkpoints (checkpoint_selection) with all its
		// shards; the catalog has no single-file Qwen3.6 GGUF Strata knows.
		return "Strata runs only its Lemonade registry models (Qwen3.6-35B-A3B, Qwen3.8-Flash-Next): Lemonade refuses a split GGUF registered for it, so they are separate catalog entries"
	case "ds4":
		if !strings.Contains(" "+repos, " antirez/") {
			return "DS4 runs only antirez's own DeepSeek V4 / GLM-5.3 GGUFs (its models are separate catalog entries)"
		}
	case "gufo":
		for _, g := range gufoModels {
			if strings.Contains(repos, g) {
				return ""
			}
		}
		return "Gufo has kernels only for Qwen3.8 27B and Flash-Next, Qwen4 35B-A3B, DeepSeek V4 Flash, NemoChonk Nano and Inkling 2 Mini"
	}
	return ""
}

// ModelAbilities are the abilities a catalog entry can list.
var ModelAbilities = []string{"vision", "tts", "stt", "image", "tools"}

// Has reports whether the model has an ability natively: listed in abilities, a vision file (mmproj) for vision,
// the model type for tts / stt.
func (m Model) Has(ability string) bool {
	if sys.ContainsStr(m.Abilities, ability) {
		return true
	}
	switch ability {
	case "vision":
		if m.MMProj != "" {
			return true
		}
		if m.HF != nil {
			for _, g := range m.HF.Expose {
				if strings.Contains(strings.ToLower(g), "mmproj") {
					return true
				}
			}
		}
	case "tts", "stt":
		return m.Type == ability
	}
	return false
}

// ModelTypes are the kinds of model the catalog can hold (Lemonade keeps one loaded per type).
var ModelTypes = []string{"chat", "stt", "tts", "embedding", "rerank", "audio", "image", "video"}

// LoadCatalog checks the model_catalog of the settings and makes it the catalog in use. The config file is the
// only model list: models are added by the menu / update or by editing the file.
func LoadCatalog(o *Options) {
	migrateRows(&o.Settings) // older files: engines: and options.parallel (Load and MigrateEngineRows report it)
	seen := map[string]bool{}
	helper, def := "", ""
	o.Catalog = nil
	for i := range o.ModelCatalog {
		movePerplexity(&o.ModelCatalog[i])
		m := o.ModelCatalog[i]
		if m.ID == "" {
			sys.Die("%s: a model_catalog entry has no \"id\"", o.ConfigFile)
		}
		if seen[m.ID] {
			sys.Die("%s: model %q is listed twice in model_catalog", o.ConfigFile, m.ID)
		}
		if m.IsRow() {
			checkRow(o.ConfigFile, m)
		} else if m.Source == "" && m.HF == nil && m.Pull == "" {
			sys.Die("%s: model %q needs \"source\" or \"hf\" (Hugging Face download) or \"pull\" (Lemonade registry name)", o.ConfigFile, m.ID)
		}
		for _, a := range m.Abilities {
			if !sys.ContainsStr(ModelAbilities, a) {
				sys.Die("%s: model %q has ability %q (allowed: %s)", o.ConfigFile, m.ID, a, strings.Join(ModelAbilities, ", "))
			}
		}
		if m.Type == "" {
			m.Type = "chat"
		}
		if !sys.ContainsStr(ModelTypes, m.Type) {
			sys.Die("%s: model %q has type %q (allowed: %s)", o.ConfigFile, m.ID, m.Type, strings.Join(ModelTypes, ", "))
		}
		if m.Family == "" {
			m.Family = "Other"
		}
		if m.Comfy() {
			if m.HF == nil || m.Workflow == "" || !m.Media() {
				sys.Die("%s: model %q has recipe comfyui: it needs type image or video, \"hf\" (its files and ComfyUI folders) and \"workflow\"", o.ConfigFile, m.ID)
			}
		} else if m.Recipe != "" && (m.Pull == "" || !sys.ContainsStr(PullRecipes, m.Recipe)) {
			sys.Die("%s: model %q has recipe %q: recipe is one of %s, for a pull model", o.ConfigFile, m.ID, m.Recipe, strings.Join(PullRecipes, ", "))
		}
		if m.PullRepo != "" && m.Recipe == "" {
			sys.Die("%s: model %q has pull_repo but no recipe (the Lemonade backend that runs it)", o.ConfigFile, m.ID)
		}
		if m.Helper && m.Type != "chat" {
			sys.Die("%s: model %q is marked helper but its type is %s (a helper is a chat model)", o.ConfigFile, m.ID, m.Type)
		}
		if m.Helper && helper != "" {
			sys.Die("%s: models %q and %q are both marked helper, the recommended helper (only one can be)", o.ConfigFile, helper, m.ID)
		}
		if m.Helper {
			helper = m.ID
		}
		if m.Default && m.Type != "chat" {
			sys.Die("%s: model %q is marked default but its type is %s (the default is a chat model)", o.ConfigFile, m.ID, m.Type)
		}
		if m.Default && def != "" {
			sys.Die("%s: models %q and %q are both marked default (only one can be)", o.ConfigFile, def, m.ID)
		}
		if m.Default {
			def = m.ID
		}
		seen[m.ID] = true
		o.Catalog = append(o.Catalog, m)
	}
	resolveRows(o)
	types := map[string]string{}
	for _, m := range o.Catalog {
		types[m.ID] = m.Type
		if types[m.ID] == "" {
			types[m.ID] = "chat"
		}
	}
	for _, m := range o.Catalog {
		if m.Helpers == nil {
			continue
		}
		if m.Type != "" && m.Type != "chat" {
			sys.Die("%s: model %q has helpers but its type is %s (only chat models have helpers)", o.ConfigFile, m.ID, m.Type)
		}
		for _, role := range []string{"main", "agent", "vision", "voice", "stt"} {
			v := m.Helpers.Role(role)
			self := role == "main" || role == "agent"
			switch {
			case v == "" || v == "none" || (v == "self" && self): // agent none = the default (the main helper)
			case types[v] == "":
				sys.Die("%s: model %q: helpers.%s is %q, which is not in model_catalog (use a model id, none%s)", o.ConfigFile, m.ID, role, v, map[bool]string{true: " or self", false: ""}[self])
			case types[v] != HelperRoleType[role]:
				sys.Die("%s: model %q: helpers.%s is %q, a %s model (it takes a %s model)", o.ConfigFile, m.ID, role, v, types[v], HelperRoleType[role])
			case v == m.ID:
				sys.Die("%s: model %q: helpers.%s names the model itself (use self for main or agent)", o.ConfigFile, m.ID, role)
			}
		}
	}
	RankByEval(o.ModelCatalog)
	RankByEval(o.Catalog)
}

// resolveRows gives the engine rows of the catalog in use their base's files and figures (ResolveRow); a row of a
// base that is not set to install is not either. A row's base must be a GGUF chat model of the catalog that is not
// a row itself.
func resolveRows(o *Options) {
	at := map[string]int{}
	for i, m := range o.Catalog {
		at[m.ID] = i
	}
	for i, m := range o.Catalog {
		if !m.IsRow() {
			continue
		}
		j, ok := at[m.Base]
		if !ok {
			sys.Die("%s: model %q runs the files of %q, which is not in model_catalog", o.ConfigFile, m.ID, m.Base)
		}
		b := o.Catalog[j]
		if b.IsRow() || b.Pull != "" || b.Type != "chat" {
			sys.Die("%s: model %q: its base %q is not a GGUF chat model this tool downloads", o.ConfigFile, m.ID, m.Base)
		}
		r := ResolveRow(m, b)
		if !b.Install { // removing the base removes its rows
			r.Install, r.Default = false, false
		}
		o.Catalog[i] = r
	}
}

// EvalResult is the result of llm-provision eval for one model, kept in the config file. Score: 25 ledger + 25 plan + 50 coding.
type EvalResult struct {
	Date          string   `json:"date" yaml:"date"`
	Score         float64  `json:"score" yaml:"score"`
	LedgerFound   int      `json:"ledger_found" yaml:"ledger_found"`
	LedgerWrong   int      `json:"ledger_wrong" yaml:"ledger_wrong"`
	LedgerSkipped string   `json:"ledger_skipped,omitempty" yaml:"ledger_skipped,omitempty"`
	PlanFound     int      `json:"plan_found" yaml:"plan_found"`
	PlanWrong     int      `json:"plan_wrong" yaml:"plan_wrong"`
	PlanSkipped   string   `json:"plan_skipped,omitempty" yaml:"plan_skipped,omitempty"`
	PlanBonus     []string `json:"plan_bonus,omitempty" yaml:"plan_bonus,omitempty,flow"` // bonus issues found (not planted; shown, not in the score)
	CodingFirst   int      `json:"coding_first" yaml:"coding_first"`
	CodingFinal   int      `json:"coding_final" yaml:"coding_final"`
	CodingTotal   int      `json:"coding_total" yaml:"coding_total"`
	HellaSwag     float64  `json:"hellaswag,omitempty" yaml:"hellaswag,omitempty"`   // old: moved into the perplexity: block when loaded
	WinoGrande    float64  `json:"winogrande,omitempty" yaml:"winogrande,omitempty"` // old: as HellaSwag
	Minutes       int      `json:"minutes" yaml:"minutes"`                           // how long the whole eval of this model took
	LedgerMin     int      `json:"ledger_min,omitempty" yaml:"ledger_min,omitempty"` // minutes per test
	PlanMin       int      `json:"plan_min,omitempty" yaml:"plan_min,omitempty"`
	CodingMin     int      `json:"coding_min,omitempty" yaml:"coding_min,omitempty"`
	// Incomplete: why the result does not count (requests failed on the server side); such a result has no rank.
	Incomplete string `json:"incomplete,omitempty" yaml:"incomplete,omitempty"`
	// Mode "quick": the quick eval (ledger and 3 coding tasks, smaller thinking budget, 2-hour limit); "" = full.
	Mode     string `json:"mode,omitempty" yaml:"mode,omitempty"`
	TimedOut bool   `json:"timed_out,omitempty" yaml:"timed_out,omitempty"` // the quick eval's time limit ended it (the tests not run count 0)
}

// bonusText is ", bonus N" for the summary ("" when none was found).
func (r EvalResult) bonusText() string {
	if len(r.PlanBonus) == 0 {
		return ""
	}
	return fmt.Sprintf(", bonus %d", len(r.PlanBonus))
}

// Quick reports whether the result comes from the quick eval.
func (r EvalResult) Quick() bool { return r.Mode == EvalQuick }

// EvalQuick is the mode value of a quick eval result.
const EvalQuick = "quick"

// BenchResult is the result of llm-provision bench: prompt and generation speed (tokens/s) on ROCm and on Vulkan,
// or on the one engine of an engine row or a model Lemonade pulls. Fastest is the backend (ROCm or Vulkan only) that needs the least time for BenchPrompt
// prompt tokens plus BenchAnswer generated tokens. Since Method "api" the speeds are measured through Lemonade's
// API (streamed chat completions); older results ("" method) came from llama-bench and mean the same: prompt
// tokens/s on a BenchPrompt-token prompt and generated tokens/s.
type BenchResult struct {
	Date         string        `json:"date" yaml:"date"`
	Method       string        `json:"method,omitempty" yaml:"method,omitempty"` // api = Lemonade's API; "" = llama-bench (older results)
	Device       string        `json:"device,omitempty" yaml:"device,omitempty"` // the Vulkan device(s) used (the ROCm one has the same number)
	ROCmPP       float64       `json:"rocm_pp,omitempty" yaml:"rocm_pp,omitempty"`
	ROCmTG       float64       `json:"rocm_tg,omitempty" yaml:"rocm_tg,omitempty"`
	ROCmCached   float64       `json:"rocm_cached_s,omitempty" yaml:"rocm_cached_s,omitempty"` // seconds to the first token when the BenchPrompt prompt is cached
	ROCmPP32k    float64       `json:"rocm_pp_32k,omitempty" yaml:"rocm_pp_32k,omitempty"`     // prompt tokens/s on a BenchLong-token prompt
	VulkanPP     float64       `json:"vulkan_pp,omitempty" yaml:"vulkan_pp,omitempty"`
	VulkanTG     float64       `json:"vulkan_tg,omitempty" yaml:"vulkan_tg,omitempty"`
	VulkanCached float64       `json:"vulkan_cached_s,omitempty" yaml:"vulkan_cached_s,omitempty"`
	VulkanPP32k  float64       `json:"vulkan_pp_32k,omitempty" yaml:"vulkan_pp_32k,omitempty"`
	Engines      []EngineBench `json:"engines,omitempty" yaml:"engines,omitempty"` // the one engine of an engine row or of a model Lemonade pulls (vLLM, NPU, ...); older results: the extra engines of a llama.cpp model
	Media        []MediaBench  `json:"media,omitempty" yaml:"media,omitempty"`     // image and video models: one result per GPU (ComfyUI) or per engine (Lemonade)
	Fastest      string        `json:"fastest,omitempty" yaml:"fastest,omitempty"` // rocm | vulkan
	Minutes      int           `json:"minutes" yaml:"minutes"`
	Notes        string        `json:"notes,omitempty" yaml:"notes,omitempty"` // why a backend has no result
}

// MediaBench is the result of an image or video model on one GPU (ComfyUI) or its Lemonade engine.
type MediaBench struct {
	Where   string  `json:"where" yaml:"where"`                           // igpu | egpu (ComfyUI), or the Lemonade engine (thenoise, sd-cpp)
	FirstS  float64 `json:"first_s,omitempty" yaml:"first_s,omitempty"`   // the first image or clip: load, compile and make it
	Seconds float64 `json:"seconds,omitempty" yaml:"seconds,omitempty"`   // seconds per image or clip after the first (average of BenchImages)
	VRAMGiB float64 `json:"vram_gib,omitempty" yaml:"vram_gib,omitempty"` // GPU memory ComfyUI used at most (ComfyUI only)
	Size    string  `json:"size,omitempty" yaml:"size,omitempty"`         // WxH (and frames) measured
	Steps   int     `json:"steps,omitempty" yaml:"steps,omitempty"`
	Files   string  `json:"files,omitempty" yaml:"files,omitempty"` // folder with the images or clips, to judge the quality
	Notes   string  `json:"notes,omitempty" yaml:"notes,omitempty"`
}

// BenchImages is how many images (or clips) the bench makes after the first one.
const BenchImages = 3

// EngineBench is the result of one engine (shown next to ROCm and Vulkan, never picked automatically).
type EngineBench struct {
	Engine string  `json:"engine" yaml:"engine"` // an EngineList name, or the recipe of a pulled model (vllm, flm, halogen, ...)
	PP     float64 `json:"pp,omitempty" yaml:"pp,omitempty"`
	TG     float64 `json:"tg,omitempty" yaml:"tg,omitempty"`
	Cached float64 `json:"cached_s,omitempty" yaml:"cached_s,omitempty"`
	PP32k  float64 `json:"pp_32k,omitempty" yaml:"pp_32k,omitempty"`
	Notes  string  `json:"notes,omitempty" yaml:"notes,omitempty"`
}

// Engine is the result of one engine (ok = false when it was not measured).
func (b BenchResult) Engine(name string) (EngineBench, bool) {
	for _, x := range b.Engines {
		if x.Engine == name {
			return x, true
		}
	}
	return EngineBench{}, false
}

// The work the benchmark compares the backends on: a typical agent turn. BenchLong is the long-context prompt.
const (
	BenchPrompt = 4096
	BenchAnswer = 512
	BenchLong   = 32768
)

// Seconds is the time a backend needs for BenchPrompt prompt tokens plus BenchAnswer generated ones (0 = not measured).
func (b BenchResult) Seconds(backend string) float64 {
	pp, tg := b.VulkanPP, b.VulkanTG
	if backend == "rocm" {
		pp, tg = b.ROCmPP, b.ROCmTG
	}
	if pp <= 0 || tg <= 0 {
		return 0
	}
	return BenchPrompt/pp + BenchAnswer/tg
}

// PickFastest is the backend with the lower Seconds ("" = neither measured).
func (b BenchResult) PickFastest() string {
	r, v := b.Seconds("rocm"), b.Seconds("vulkan")
	switch {
	case r > 0 && (v == 0 || r < v):
		return "rocm"
	case v > 0:
		return "vulkan"
	}
	return ""
}

// TG is the generation speed measured on a backend (0 = not measured).
func (b BenchResult) TG(backend string) float64 {
	if backend == "rocm" {
		return b.ROCmTG
	}
	return b.VulkanTG
}

// SamplingInUse is the maker's sampling with the user's changes (sampling_override) on top.
func (m Model) SamplingInUse() *Sampling {
	if m.SamplingSet == nil {
		return m.Sampling
	}
	var s Sampling
	if m.Sampling != nil {
		s = *m.Sampling
	}
	o := m.SamplingSet
	if o.Temp != nil {
		s.Temp = o.Temp
	}
	if o.TopP != nil {
		s.TopP = o.TopP
	}
	if o.TopK != nil {
		s.TopK = o.TopK
	}
	if o.MinP != nil {
		s.MinP = o.MinP
	}
	if o.RepeatPenalty != nil {
		s.RepeatPenalty = o.RepeatPenalty
	}
	if o.PresencePen != nil {
		s.PresencePen = o.PresencePen
	}
	return &s
}

// PerplexityResult is the result of llm-provision perplexity: llama.cpp's llama-perplexity tool, HellaSwag and
// WinoGrande (400 tasks each, % correct). Information only: it is not part of the eval score or the rank.
type PerplexityResult struct {
	Date       string  `json:"date" yaml:"date"`
	HellaSwag  float64 `json:"hellaswag,omitempty" yaml:"hellaswag,omitempty"`
	WinoGrande float64 `json:"winogrande,omitempty" yaml:"winogrande,omitempty"`
	Minutes    int     `json:"minutes" yaml:"minutes"`
	Estimated  bool    `json:"estimated,omitempty" yaml:"estimated,omitempty"` // minutes estimated (moved from an eval run that included it)
	Notes      string  `json:"notes,omitempty" yaml:"notes,omitempty"`         // why a test has no score: one "<test>: <reason>" line per failed test
}

// Note is the failure reason of one test ("hellaswag" or "winogrande"), "" when it did not fail.
func (p PerplexityResult) Note(kind string) string {
	for _, l := range strings.Split(p.Notes, "\n") {
		if r, ok := strings.CutPrefix(l, kind+": "); ok {
			return r
		}
	}
	return ""
}

// Failed: the result holds no score, only failure reasons.
func (p PerplexityResult) Failed() bool { return p.Average() == 0 && p.Notes != "" }

// Average is the mean of the two scores (the ones that exist), used to order the models.
func (p PerplexityResult) Average() float64 {
	n, s := 0.0, 0.0
	for _, v := range []float64{p.HellaSwag, p.WinoGrande} {
		if v > 0 {
			s += v
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return s / n
}

// movePerplexity moves llama-perplexity scores that older eval runs stored in the eval: block into the perplexity:
// block; the minutes are the eval's total minus its tests.
func movePerplexity(m *Model) {
	e := m.Eval
	if e == nil || (e.HellaSwag == 0 && e.WinoGrande == 0) {
		return
	}
	if m.Perplexity == nil {
		m.Perplexity = &PerplexityResult{Date: e.Date, HellaSwag: e.HellaSwag, WinoGrande: e.WinoGrande,
			Minutes: max(e.Minutes-e.LedgerMin-e.PlanMin-e.CodingMin, 0), Estimated: true}
	}
	e.HellaSwag, e.WinoGrande = 0, 0
}

// The sizes of the eval tests (the eval package checks them against its keys).
const (
	EvalLedgerErrors = 20
	EvalPlanIssues   = 34 // planted issues: the plan score counts these
	EvalPlanBonus    = 14 // bonus issues: real faults models found that were not planted (shown, not scored)
)

// Points are the parts of the score: 25 ledger (found minus wrong), 25 plan (planted issues found minus half the
// wrong lines; bonus issues give no points),
// 50 coding (cases passed). A skipped test gives 0.
func (r EvalResult) Points() (ledger, plan, coding float64) {
	if r.Quick() { // quick eval: no plan test, the ledger counts 50
		if r.LedgerSkipped == "" {
			ledger = 50 * float64(max(r.LedgerFound-r.LedgerWrong, 0)) / EvalLedgerErrors
		}
		if r.CodingTotal > 0 {
			coding = 50 * float64(r.CodingFinal) / float64(r.CodingTotal)
		}
		return
	}
	if r.LedgerSkipped == "" {
		ledger = 25 * float64(max(r.LedgerFound-r.LedgerWrong, 0)) / EvalLedgerErrors
	}
	if r.PlanSkipped == "" {
		plan = 25 * max(float64(r.PlanFound)-float64(r.PlanWrong)/2, 0) / EvalPlanIssues
	}
	if r.CodingTotal > 0 {
		coding = 50 * float64(r.CodingFinal) / float64(r.CodingTotal)
	}
	return
}

// Summary is the one-line result shown in the menu.
func (r EvalResult) Summary() string {
	part := func(found, of, wrong int, skipped string) string {
		if skipped != "" {
			return "skipped (" + skipped + ")"
		}
		return fmt.Sprintf("%d/%d found, %d wrong", found, of, wrong)
	}
	s := fmt.Sprintf("score %.1f: ledger %s; plan %s; coding %d/%d (first try %d)", r.Score, part(r.LedgerFound, EvalLedgerErrors, r.LedgerWrong, r.LedgerSkipped),
		part(r.PlanFound, EvalPlanIssues, r.PlanWrong, r.PlanSkipped)+r.bonusText(), r.CodingFinal, r.CodingTotal, r.CodingFirst)
	if r.Quick() {
		s = fmt.Sprintf("quick eval, score %.1f: ledger %s; coding %d/%d (first try %d)", r.Score, part(r.LedgerFound, EvalLedgerErrors, r.LedgerWrong, r.LedgerSkipped),
			r.CodingFinal, r.CodingTotal, r.CodingFirst)
		if r.TimedOut {
			s += "; stopped by the time limit"
		}
	}
	s += fmt.Sprintf(" (%s, %d min)", r.Date, r.Minutes)
	if r.Incomplete != "" {
		s = "INCOMPLETE, not ranked (" + r.Incomplete + "): " + s
	}
	return s
}

// RankByEval sets every model's rank from its eval score (eval is the only ranking): 1 is the best score, "=" marks a tie; a model without a complete eval result has no rank.
func RankByEval(l []Model) {
	var idx []int
	for i := range l {
		l[i].Rank = ""
		l[i].EvalScore = ""
		if l[i].Eval != nil && l[i].Eval.Incomplete == "" {
			idx = append(idx, i)
		}
	}
	sort.SliceStable(idx, func(a, b int) bool { return l[idx[a]].Eval.Score > l[idx[b]].Eval.Score })
	pos := 0
	for k, i := range idx {
		s := l[i].Eval.Score
		if k == 0 || s < l[idx[k-1]].Eval.Score {
			pos = k + 1
		}
		l[i].Rank = strconv.Itoa(pos)
		if (k > 0 && s == l[idx[k-1]].Eval.Score) || (k+1 < len(idx) && s == l[idx[k+1]].Eval.Score) {
			l[i].Rank += "="
		}
	}
}
