package models

// The Update menu's "Lemonade engine models": the models of Lemonade's own registry that run on the installed
// chat engines (Gufo, Loom, Halogen, DS4, ROCm FPX, Strata). They are not on Hugging Face as builds this tool could
// download: Lemonade downloads them itself (Loom packages, Halogen's .hgn files, the GGUFs DS4 and Gufo pin), so
// the list comes from Lemonade (GET /api/v1/models?show_all=true) and a ticked model becomes a lemonade-* catalog
// entry with pull: and recipe:, like the ones the catalog ships with.

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/sys"
)

// hubEngineKind is the Update menu kind of Lemonade's engine models.
const hubEngineKind = "engine"

// registryModel is one model of Lemonade's model list.
type registryModel struct {
	ID             string   `json:"id"`
	Recipe         string   `json:"recipe"`
	Checkpoint     string   `json:"checkpoint"`
	Labels         []string `json:"labels"`
	Size           float64  `json:"size"` // GB
	ContextLength  int      `json:"context_length"`
	Downloaded     bool     `json:"downloaded"`
	UserRegistered bool     `json:"user_registered"`
}

// engineRegistry is the engine models of Lemonade's registry for the installed engines: chat models only, the ones
// that fit the iGPU (the engines run there), biggest engine group first, then by name.
func engineRegistry(e *env.Env, engines []string) ([]hubModel, error) {
	b, err := lemonade.Get(e, "/api/v1/models?show_all=true")
	if err != nil {
		return nil, fmt.Errorf("Lemonade's model list: %v", err)
	}
	var r struct {
		Data []registryModel `json:"data"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("Lemonade's model list: %v", err)
	}
	installed := lemonade.InstalledEngines(e)
	return engineModels(e, r.Data, installed, engines), nil
}

// engineModels picks the engine models from Lemonade's list (installed: the engines Lemonade has ready; engines:
// only these engine names, none = all).
func engineModels(e *env.Env, list []registryModel, installed map[string]bool, engines []string) []hubModel {
	var out []hubModel
	for _, x := range list {
		eng, ok := config.EngineOfRecipe(x.Recipe)
		switch {
		case !ok || !installed[eng.Name] || x.UserRegistered || strings.HasPrefix(x.ID, "user."):
			continue
		case len(engines) > 0 && !sys.ContainsStr(engines, eng.Name):
			continue
		case !sys.ContainsStr(x.Labels, "chat"):
			continue
		}
		m := hubModel{ID: x.ID, Author: eng.Name, SizeGB: x.Size, Ctx: x.ContextLength, Recipe: x.Recipe,
			Checkpoint: x.Checkpoint, Labels: x.Labels}
		if x.Size > 0 && fitsIGPU(e, config.Model{RAMGiB: ramOf(x.Size)}) != "" {
			continue
		}
		out = append(out, m)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Author != out[j].Author {
			return out[i].Author < out[j].Author
		}
		return strings.ToLower(out[i].ID) < strings.ToLower(out[j].ID)
	})
	return out
}

// ramOf is the memory a model of size GB needs (the catalog's rule: the file size in GiB plus 4).
func ramOf(sizeGB float64) int { return int(math.Ceil(sizeGB*0.9313)) + 4 }

// checkpointRepo is the Hugging Face repo of a Lemonade checkpoint ("" for a local path).
func checkpointRepo(cp string) string {
	repo, _, _ := strings.Cut(cp, ":")
	if strings.HasPrefix(repo, "/") || strings.Count(repo, "/") != 1 {
		return ""
	}
	return repo
}

// engineDetail is the details screen of an engine model: one build (the model), what Lemonade says about it and
// the start of its Hugging Face card.
func engineDetail(m hubModel) *hubDetail {
	d := &hubDetail{Model: m, Builds: []hubBuild{{Name: m.ID, SizeGB: m.SizeGB, Default: true}}, Tags: m.Labels}
	eng, _ := config.EngineOfRecipe(m.Recipe)
	var s strings.Builder
	fmt.Fprintf(&s, "Runs on %s (Lemonade downloads it: %s).\n", eng.Label, m.Checkpoint)
	if len(m.Labels) > 0 {
		fmt.Fprintf(&s, "Lemonade's labels: %s.\n", strings.Join(m.Labels, ", "))
	}
	if m.Ctx > 0 {
		fmt.Fprintf(&s, "Context: %d tokens.\n", m.Ctx)
	}
	if repo := checkpointRepo(m.Checkpoint); repo != "" {
		if b, err := sys.HTTPGet("https://huggingface.co/"+repo+"/resolve/main/README.md", hfHeaders()); err == nil {
			s.WriteString("\n" + readmeSummary(string(b), 1500))
		}
	}
	d.Summary = strings.TrimSpace(s.String())
	return d
}

// engineEntry is the catalog entry of a ticked engine model (install: false).
func engineEntry(m hubModel, taken map[string]bool) config.Model {
	id := "lemonade-" + strings.Trim(strings.ToLower(slugRe.ReplaceAllString(m.ID, "-")), "-")
	for taken[id] {
		id += "-new"
	}
	taken[id] = true
	eng, _ := config.EngineOfRecipe(m.Recipe)
	nm := config.Model{ID: id, Type: "chat", Family: familyOf(strings.ToLower(m.ID), checkpointRepo(m.Checkpoint)),
		Description: fmt.Sprintf("%s on %s (Lemonade registry, added from the Update menu on %s)", m.ID, eng.Label, time.Now().Format("2006-01-02")),
		Pull:        m.ID, Recipe: m.Recipe, SizeGB: int(math.Ceil(m.SizeGB)), RAMGiB: ramOf(m.SizeGB),
		Options: config.ModelOptions{Ctx: 32768},
		Notes: fmt.Sprintf("Lemonade registry model for the %s engine (%s), downloaded and run by Lemonade on the iGPU. Not tested on this machine. ram_gib is the download size plus 4 GiB.",
			eng.Label, m.Checkpoint)}
	if m.Ctx > 0 {
		nm.NativeCtx = m.Ctx
		nm.Options.Ctx = min(m.Ctx, 65536)
	}
	if !config.EngineTakesCtx(m.Recipe) {
		nm.Notes += " The context is the package preset's; options.ctx is only the memory check's."
	}
	for _, l := range m.Labels {
		switch l {
		case "vision":
			nm.Abilities = append(nm.Abilities, "vision")
		case "tool-calling":
			nm.Abilities = append(nm.Abilities, "tools")
		}
	}
	return nm
}
