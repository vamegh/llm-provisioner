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
}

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
	Description  string            `json:"description,omitempty" yaml:"description,omitempty"`
	Type         string            `json:"type,omitempty" yaml:"type,omitempty"`                   // chat (default) | stt | tts | embedding | rerank | audio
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
	Bench        *BenchResult      `json:"bench,omitempty" yaml:"bench,omitempty"`                         // result of llm-provision bench (ROCm vs Vulkan)
	Options      ModelOptions      `json:"options" yaml:"options,omitempty"`                               // recommended Lemonade load options (ctx = recommended context)
	DGPU         *ModelOptions     `json:"dgpu,omitempty" yaml:"dgpu,omitempty"`                           // overrides when the external GPU is present
	Abilities    []string          `json:"abilities,omitempty" yaml:"abilities,omitempty"`                 // what the model does natively (vision, tts, stt, image, tools); vision is also implied by mmproj
	Helper       bool              `json:"helper,omitempty" yaml:"helper,omitempty"`                       // the recommended helper (tested as one): listed first after "this model itself" in the HELPER menu
	Helpers      *HelperSet        `json:"helpers,omitempty" yaml:"helpers,omitempty"`                     // a chat model's helpers (models menu, HELPER); missing = the defaults
	Default      bool              `json:"default,omitempty" yaml:"default,omitempty"`                     // the default chat model: loaded after every Lemonade start, the one OpenCode and dsh start with
	Pull         string            `json:"pull,omitempty" yaml:"pull,omitempty"`                           // Lemonade registry name: Lemonade downloads and runs it itself (speech, vLLM and NPU models)
	Recipe       string            `json:"recipe,omitempty" yaml:"recipe,omitempty"`                       // for pull models: the Lemonade backend: vllm (setup: vLLM), flm (setup: NPU), whispercpp, kokoro
	PullRepo     string            `json:"pull_repo,omitempty" yaml:"pull_repo,omitempty"`                 // for pull models from Hugging Face: repo[:file]; Lemonade registers it as user.<pull> with the recipe
	EvalScore    string            `json:"-" yaml:"eval_score,omitempty"`                                  // old (before eval: blocks); read so older files load, removed on save
	Eval         *EvalResult       `json:"eval,omitempty" yaml:"eval,omitempty"`                           // result of llm-provision eval; the rank is calculated from it
	Perplexity   *PerplexityResult `json:"perplexity,omitempty" yaml:"perplexity,omitempty"`               // result of llm-provision perplexity (information, not in the rank)
}

// HelperSet are the helpers of one chat model. Empty = the default: main = the model itself, vision = the smallest
// vision model that runs next to it, voice / speech to text = the installed ones. "none" = no helper for that role,
// "self" (main only) = the model itself, else the id of a catalog model.
type HelperSet struct {
	Main   string `json:"main,omitempty" yaml:"main,omitempty"`     // titles, summaries, subagent work (a chat model)
	Vision string `json:"vision,omitempty" yaml:"vision,omitempty"` // image requests when the model has no vision (a chat model with vision)
	Voice  string `json:"voice,omitempty" yaml:"voice,omitempty"`   // text to speech (a tts model)
	STT    string `json:"stt,omitempty" yaml:"stt,omitempty"`       // speech to text (an stt model)
}

// Role is one field of the set by name: main, vision, voice or stt.
func (h *HelperSet) Role(role string) string {
	if h == nil {
		return ""
	}
	return map[string]string{"main": h.Main, "vision": h.Vision, "voice": h.Voice, "stt": h.STT}[role]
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
var HelperRoleType = map[string]string{"main": "chat", "vision": "chat", "voice": "tts", "stt": "stt"}

// PullRecipes are the Lemonade backends a pull model can name.
var PullRecipes = []string{"vllm", "flm", "whispercpp", "kokoro"}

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
var ModelTypes = []string{"chat", "stt", "tts", "embedding", "rerank", "audio"}

// LoadCatalog checks the model_catalog of the settings and makes it the catalog in use. The config file is the
// only model list: models are added by the menu / update or by editing the file.
func LoadCatalog(o *Options) {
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
		if m.Source == "" && m.HF == nil && m.Pull == "" {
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
		if m.Recipe != "" && (m.Pull == "" || !sys.ContainsStr(PullRecipes, m.Recipe)) {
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
		for _, role := range []string{"main", "vision", "voice", "stt"} {
			v := m.Helpers.Role(role)
			switch {
			case v == "" || v == "none" || (v == "self" && role == "main"):
			case types[v] == "":
				sys.Die("%s: model %q: helpers.%s is %q, which is not in model_catalog (use a model id, none%s)", o.ConfigFile, m.ID, role, v, map[bool]string{true: " or self", false: ""}[role == "main"])
			case types[v] != HelperRoleType[role]:
				sys.Die("%s: model %q: helpers.%s is %q, a %s model (it takes a %s model)", o.ConfigFile, m.ID, role, v, types[v], HelperRoleType[role])
			case v == m.ID:
				sys.Die("%s: model %q: helpers.%s names the model itself (use self for main)", o.ConfigFile, m.ID, role)
			}
		}
	}
	RankByEval(o.ModelCatalog)
	RankByEval(o.Catalog)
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

// BenchResult is the result of llm-provision bench: llama-bench on ROCm and on Vulkan (prompt and generation
// speed, tokens/s). Fastest is the backend that needs the least time for BenchPrompt prompt tokens plus BenchAnswer
// generated tokens.
type BenchResult struct {
	Date     string  `json:"date" yaml:"date"`
	Device   string  `json:"device,omitempty" yaml:"device,omitempty"` // the Vulkan device(s) used (the ROCm one has the same number)
	ROCmPP   float64 `json:"rocm_pp,omitempty" yaml:"rocm_pp,omitempty"`
	ROCmTG   float64 `json:"rocm_tg,omitempty" yaml:"rocm_tg,omitempty"`
	VulkanPP float64 `json:"vulkan_pp,omitempty" yaml:"vulkan_pp,omitempty"`
	VulkanTG float64 `json:"vulkan_tg,omitempty" yaml:"vulkan_tg,omitempty"`
	Fastest  string  `json:"fastest,omitempty" yaml:"fastest,omitempty"` // rocm | vulkan
	Minutes  int     `json:"minutes" yaml:"minutes"`
	Notes    string  `json:"notes,omitempty" yaml:"notes,omitempty"` // why a backend has no result
}

// The work the benchmark compares the backends on: a typical agent turn.
const (
	BenchPrompt = 4096
	BenchAnswer = 512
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
