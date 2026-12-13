package config

// Model ids carry the publisher: <publisher>-<name>, the publisher being the Hugging Face account of the model's
// repo ("lemonade" for models from Lemonade's own registry). Older config files are renamed once (MigrateIDs).

import (
	"encoding/json"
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
var renamedIDs = map[string]string{"qwen4-35b-q8": "unsloth-qwen4-35b-a3b-ud-q8_k_xl"}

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

// MigrateLemonadeNames gives every entry whose Lemonade name another entry (another publisher's build) uses too a
// name with its publisher in front, so neither overwrites the other in Lemonade. The model's files move to the
// folder of the new name on the same disk (no download); `models --apply` registers the new names. It returns true
// when the config changed. Only as root, not in a dry run.
func MigrateLemonadeNames(path string, dryRun bool) bool {
	if dryRun || os.Geteuid() != 0 {
		return false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var s Settings
	if yaml.Unmarshal(dropObsolete(b), &s) != nil {
		return false
	}
	users := map[string][]Model{}
	for _, m := range s.ModelCatalog {
		if m.LemonadeName != "" && m.Pull == "" {
			users[m.LemonadeName] = append(users[m.LemonadeName], m)
		}
	}
	ren := map[string]string{} // id -> new Lemonade name
	for n, l := range users {
		if len(l) < 2 {
			continue
		}
		for _, m := range l {
			if p := Publisher(m); p != "" && !strings.HasPrefix(n, p+"-") {
				ren[m.ID] = p + "-" + n
			}
		}
	}
	if len(ren) == 0 {
		return false
	}
	lines := strings.Split(string(b), "\n")
	idLine := regexp.MustCompile(`^  - id: (\S+)\s*$`)
	nameLine := regexp.MustCompile(`^    lemonade_name: `)
	cur := ""
	for i, l := range lines {
		if m := idLine.FindStringSubmatch(l); m != nil {
			cur = m[1]
		} else if n, ok := ren[cur]; ok && nameLine.MatchString(l) {
			lines[i] = "    lemonade_name: " + n
		}
	}
	sys.Backup(path)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0644); err != nil {
		sys.Die("cannot write %s: %v", path, err)
	}
	for _, l := range users {
		for _, m := range l {
			if n, ok := ren[m.ID]; ok {
				moveModelFiles(m.ID, m.LemonadeName, n)
				fmt.Printf("[info]  %s: Lemonade name %s -> %s (another publisher's build had the same name); run: sudo llm-provision models --apply\n", m.ID, m.LemonadeName, n)
			}
		}
	}
	return true
}

// moveModelFiles moves a model's recorded files from the folder of its old Lemonade name to the new one (same disk)
// and records the new paths.
func moveModelFiles(id, oldName, newName string) {
	var files []string
	_ = json.Unmarshal([]byte(sys.StateGet("model_files:"+id)), &files)
	seg := "/" + oldName + "/"
	var out []string
	for _, f := range files {
		i := strings.Index(f, seg)
		if i < 0 {
			out = append(out, f)
			continue
		}
		nf := f[:i] + "/" + newName + "/" + f[i+len(seg):]
		_ = os.MkdirAll(filepath.Dir(nf), 0755)
		if err := os.Rename(f, nf); err != nil && !sys.FileExists(nf) {
			fmt.Printf("[warn]  %s: could not move %s (%v); it is downloaded again on apply\n", id, f, err)
		}
		out = append(out, nf)
		for d := filepath.Dir(f); strings.HasSuffix(d+"/", seg) || strings.Contains(d+"/", seg); d = filepath.Dir(d) {
			if os.Remove(d) != nil { // stops at a folder that is not empty (another model's files)
				break
			}
		}
	}
	bs, _ := json.Marshal(out)
	sys.StateSet("model_files:"+id, string(bs))
}

// stateModelKeys are the state file records kept per model id.
var stateModelKeys = []string{"model_disk", "model_files", "model_oids", "lemonade_name"}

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
			for _, mm := range s.ModelCatalog { // keep the Lemonade name: it came from the id
				if mm.ID == m[2] && mm.LemonadeName == "" && mm.Pull == "" && ren[m[2]] != "" {
					out = append(out, "    lemonade_name: "+m[2])
				}
			}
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
