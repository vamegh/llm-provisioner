package config

// Model ids carry the publisher: <publisher>-<name>, the publisher being the Hugging Face account of the model's
// repo ("lemonade" for models from Lemonade's own registry). Older config files are renamed once (MigrateIDs).

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"llm-provisioner/internal/sys"
)

// Publisher is the Hugging Face account a model comes from ("lemonade" for Lemonade's registry, "" = unknown).
func Publisher(m Model) string {
	repo := ""
	switch {
	case m.Source != "":
		repo, _, _ = strings.Cut(m.Source, ":")
	case m.HF != nil && len(m.HF.Files) > 0:
		repo = m.HF.Files[0].Repo
	case m.PullRepo != "":
		repo, _, _ = strings.Cut(m.PullRepo, ":")
	case m.Pull != "":
		return "lemonade"
	}
	owner, _, ok := strings.Cut(repo, "/")
	if !ok {
		return ""
	}
	return owner
}

var idRe = regexp.MustCompile(`[^a-z0-9._-]+`)

// IDWithPublisher is the id with the publisher in front ("" publisher: the id as it is).
func IDWithPublisher(publisher, id string) string {
	p := idRe.ReplaceAllString(strings.ToLower(publisher), "-")
	if p == "" || strings.HasPrefix(id, p+"-") {
		return id
	}
	return p + "-" + id
}

// renamedIDs are template entries whose new id is not just the publisher in front: the Q8 build of Qwen4-35B got the
// id the Update menu gives that build.
var renamedIDs = map[string]string{"qwen4-35b-q8": "unsloth-qwen4-35b-a3b-ud-q8_k_xl",
	// the first ComfyUI entries (development builds) had ids that got the publisher in front of "comfyui-"
	"comfy-org-comfyui-z-image-turbo": "comfy-org-z-image-turbo", "comfy-org-comfyui-z-image-turbo-heretic": "comfy-org-z-image-turbo-heretic",
	"comfy-org-comfyui-flux2-klein-4b": "comfy-org-flux2-klein-4b", "comfy-org-comfyui-flux2-klein-4b-heretic": "comfy-org-flux2-klein-4b-heretic",
	"comfy-org-comfyui-wan2.2-ti2v-5b": "comfy-org-wan2.2-ti2v-5b"}

// buildKey is repo:build of a model in lower case ("" = unknown): from source, or from the first file list (its
// first include pattern's folder, else the pattern).
func buildKey(m Model) string {
	if r, v, ok := strings.Cut(m.Source, ":"); ok {
		return strings.ToLower(r + ":" + v)
	}
	if m.HF != nil && len(m.HF.Files) > 0 && len(m.HF.Files[0].Include) > 0 {
		inc := m.HF.Files[0].Include[0]
		if d, _, ok := strings.Cut(inc, "/"); ok {
			inc = d
		}
		return strings.ToLower(m.HF.Files[0].Repo + ":" + inc)
	}
	return ""
}

// MigrateNamesToIDs drops the lemonade_name lines of an older config file: the Lemonade name of every model is
// now its id (user.<id>). Installed models keep the name they are registered under in the state file
// (lemonade_name:<id>, recorded here when an older version did not); the next models --apply registers them under
// the id, moves the files of source: models to the folder of the new name (same disk, no download) and removes the
// old Lemonade entry. It returns true when the config changed. Only as root, not in a dry run.
func MigrateNamesToIDs(path string, dryRun bool) bool {
	if dryRun || os.Geteuid() != 0 {
		return false
	}
	b, err := os.ReadFile(path)
	if err != nil || !nameLineRe.Match(b) {
		return false
	}
	var s Settings
	if yaml.Unmarshal(dropObsolete(b), &s) != nil {
		return false
	}
	n := 0
	for _, m := range s.ModelCatalog {
		if m.Pull != "" || sys.StateGet("model_disk:"+m.ID) == "" {
			continue
		}
		if sys.StateGet("lemonade_name:"+m.ID) == "" {
			sys.StateSet("lemonade_name:"+m.ID, oldLemonadeName(m))
		}
		if sys.StateGet("lemonade_name:"+m.ID) != m.ID {
			n++
		}
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if nameLineRe.MatchString(l) || strings.HasPrefix(l, "#   lemonade_name ") {
			continue
		}
		out = append(out, l)
	}
	sys.Backup(path)
	if err := os.WriteFile(path, []byte(strings.Join(out, "\n")), 0644); err != nil {
		sys.Die("cannot write %s: %v", path, err)
	}
	fmt.Printf("[info]  the Lemonade name of every model is now its id (user.<id>); lemonade_name removed from %s (backup kept)\n", path)
	if n > 0 {
		fmt.Printf("[info]  %d installed model(s) get the new name on: sudo llm-provision models --apply (no download; then re-run llm-client)\n", n)
	}
	return true
}

var nameLineRe = regexp.MustCompile(`(?m)^    lemonade_name: .*$`)

// oldLemonadeName is the name an older llm-provision registered a model under: lemonade_name, else the id; the
// recommended helper's name ended in -Helper.
func oldLemonadeName(m Model) string {
	n := m.LemonadeName
	if n == "" {
		n = m.ID
	}
	n = strings.TrimSuffix(n, "-Helper")
	if m.Helper {
		n += "-Helper"
	}
	return n
}

// stateModelKeys are the state file records kept per model id.
var stateModelKeys = []string{"model_disk", "model_files", "model_oids", "lemonade_name", "model_ckpt"}

// MigrateIDs renames the models of an older config file to ids with the publisher, once: the config file (a backup
// is kept), the state file records and the saved eval answers (evalDir). Entries that are the same Lemonade model
// (same lemonade_name) are merged: the one with a source: line stays, the other is removed (no files are deleted)
// and its results move over. It returns true when the file changed. Only as root, not in a dry run.
func MigrateIDs(path, evalDir string, dryRun bool) bool {
	if dryRun || os.Geteuid() != 0 {
		return false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var s Settings
	if yaml.Unmarshal(dropObsolete(b), &s) != nil || len(s.ModelCatalog) == 0 {
		return false
	}
	ren := map[string]string{}
	drop := map[string]string{} // dropped id -> kept id
	byName := map[string]int{}
	for i, m := range s.ModelCatalog {
		key := buildKey(m)
		if m.LemonadeName == "" || key == "" {
			continue
		}
		key = m.LemonadeName + "|" + key
		if j, ok := byName[key]; ok { // the same build of the same repo twice
			k, d := j, i
			if s.ModelCatalog[i].Source != "" && s.ModelCatalog[j].Source == "" {
				k, d = i, j
			}
			drop[s.ModelCatalog[d].ID] = s.ModelCatalog[k].ID
			byName[key] = k
			continue
		}
		byName[key] = i
	}
	for _, m := range s.ModelCatalog {
		if _, gone := drop[m.ID]; gone {
			continue
		}
		if n, ok := renamedIDs[m.ID]; ok {
			ren[m.ID] = n
		} else if n := IDWithPublisher(Publisher(m), m.ID); n != m.ID {
			ren[m.ID] = n
		}
	}
	if len(ren) == 0 && len(drop) == 0 {
		return false
	}
	newID := func(id string) string {
		if k, ok := drop[id]; ok {
			id = k
		}
		if n, ok := ren[id]; ok {
			return n
		}
		return id
	}
	lines := strings.Split(string(b), "\n")
	var out []string
	idLine := regexp.MustCompile(`^(  - id: )(\S+)\s*$`)
	roleLine := regexp.MustCompile(`^(      (?:main|vision|voice|stt): )(\S+)\s*$`)
	skip := false
	for _, l := range lines {
		if m := idLine.FindStringSubmatch(l); m != nil {
			_, skip = drop[m[2]]
			if skip {
				continue
			}
			out = append(out, m[1]+newID(m[2]))
			continue
		}
		if skip {
			if strings.HasPrefix(l, "    ") || strings.TrimSpace(l) == "" {
				continue
			}
			skip = false
		}
		if m := roleLine.FindStringSubmatch(l); m != nil {
			l = m[1] + newID(m[2])
		}
		out = append(out, l)
	}
	sys.Backup(path)
	if err := os.WriteFile(path, []byte(strings.Join(out, "\n")), 0644); err != nil {
		sys.Die("cannot write %s: %v", path, err)
	}
	// the results of a dropped entry move to the one that stays (when that one has none)
	if len(drop) > 0 {
		o := Defaults()
		o.ConfigFile = path
		Load(o, path)
		for d, k := range drop {
			var dm Model
			for _, m := range s.ModelCatalog {
				if m.ID == d {
					dm = m
				}
			}
			for i := range o.ModelCatalog {
				r := &o.ModelCatalog[i]
				if r.ID != newID(k) {
					continue
				}
				if r.Eval == nil {
					r.Eval = dm.Eval
				}
				if r.Bench == nil {
					r.Bench = dm.Bench
				}
				if r.Perplexity == nil {
					r.Perplexity = dm.Perplexity
				}
				if r.Helpers == nil {
					r.Helpers = dm.Helpers
				}
				r.Install = r.Install || dm.Install
				r.Default = r.Default || dm.Default
			}
		}
		quietSave = true
		saveResults(o)
		quietSave = false
	}
	dropped := map[string]bool{}
	for d, k := range drop {
		dropped[d] = true
		ren[d] = newID(k) // its eval answers belong to the kept entry
	}
	stateRen := map[string]string{}
	for o, n := range ren {
		if !dropped[o] {
			stateRen[o] = n
		}
	}
	for _, m := range s.ModelCatalog { // the name an installed model is registered under came from its old id
		if stateRen[m.ID] != "" && m.Pull == "" && sys.StateGet("model_disk:"+m.ID) != "" && sys.StateGet("lemonade_name:"+m.ID) == "" {
			sys.StateSet("lemonade_name:"+m.ID, oldLemonadeName(m))
		}
	}
	sys.StateRenameModels(stateModelKeys, stateRen, dropped)
	files, _ := filepath.Glob(filepath.Join(evalDir, "*.json"))
	for _, f := range files {
		base := filepath.Base(f)
		for o, n := range ren {
			if strings.HasPrefix(base, o+"-2") { // <id>-<date>-<time>.json
				_ = os.Rename(f, filepath.Join(evalDir, n+strings.TrimPrefix(base, o)))
				break
			}
		}
	}
	fmt.Printf("[info]  model ids now carry the publisher (%d renamed, %d duplicate entries merged); backup of %s kept\n", len(ren)-len(drop), len(drop), path)
	return true
}

// saveResults writes o's catalog (results, flags) into its config file like the menus do.
func saveResults(o *Options) {
	cur, err := os.ReadFile(o.ConfigFile)
	if err != nil {
		return
	}
	LoadCatalog(o)
	out, err := merged(cur, o.Settings)
	if err != nil {
		sys.Die("cannot update %s: %v", o.ConfigFile, err)
	}
	sys.WriteFile(o.ConfigFile, out, 0644, "")
}
