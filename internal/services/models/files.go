package models

// Model files: the tool downloads every model from Hugging Face into a folder on the disk
// chosen for it (disk: system -> paths.ModelsDir, disk: data -> <data_mount>/models) and registers it with
// Lemonade by path (POST /api/v1/models/register, source local_path, name user.<id>). A move is: put the
// files on the new disk, register again under the same name, remove the old copies. The state file records, per
// model, its disk and the files it owns, so a delete or move never touches files another model still uses.

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/services/comfyui"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/storage"
	"llm-provisioner/internal/sys"
)

// diskOf is the disk a model is set to ("system" when empty).
func diskOf(m config.Model) string {
	if m.Disk == "" {
		return "system"
	}
	return m.Disk
}

// root is the models folder of a disk.
func root(e *env.Env, disk string) (string, error) {
	switch disk {
	case "system":
		return paths.ModelsDir, nil
	case "data":
		if e.O.DataDisk == "none" || e.O.DataDisk == "ask" || e.O.DataDisk == "" {
			return "", fmt.Errorf("disk: data, but no second disk is set up (data_disk is none)")
		}
		return storage.ModelsDir(e), nil
	}
	return "", fmt.Errorf("disk must be system or data (got %q)", disk)
}

// rootOf is the folder a model's files go into on a disk: ComfyUI's model folders for a ComfyUI model, else the
// disk's models folder.
func rootOf(e *env.Env, m config.Model, disk string) (string, error) {
	if m.Comfy() {
		return comfyui.ModelsRoot(e, disk)
	}
	return root(e, disk)
}

// name is the model's name in Lemonade (registered as user.<name>): the catalog id, for every model this tool
// registers.
func name(m config.Model) string { return m.ID }

// registeredName is the name the model was last registered under in Lemonade (name() when not recorded). Before the
// next models --apply it can be an older name (an older llm-provision named models by lemonade_name); apply
// registers the model under name() and removes the old entry.
func registeredName(m config.Model) string {
	if n := sys.StateGet("lemonade_name:" + m.ID); n != "" {
		return n
	}
	return name(m)
}

// renamedNow are the models apply registered under a new name in this run (id -> old name): their old recipe
// options are removed (modelsWriteOptions).
var renamedNow = map[string]string{}

// moveToNewName moves the files of a source: model from the folder of its old Lemonade name to the folder of the
// new one below r (same disk: a rename, no download) and records the new paths. Models with hf: file lists keep
// their folders (the folder does not follow the name).
func moveToNewName(e *env.Env, m config.Model, r string) {
	old := registeredName(m)
	if old == name(m) || m.Source == "" || m.HF != nil || e.O.DryRun {
		return
	}
	from, to := r+"/"+old+"/", r+"/"+name(m)+"/"
	files := recordedFiles(m.ID)
	moved := false
	for i, f := range files {
		if !strings.HasPrefix(f, from) {
			continue
		}
		nf := to + strings.TrimPrefix(f, from)
		if sys.FileExists(f) {
			mkdirs(e, filepath.Dir(nf))
			if err := os.Rename(f, nf); err != nil {
				sys.Warn("[%s] could not move %s to %s (%v); it is downloaded again", m.ID, f, nf, err)
				continue
			}
			moved = true
		}
		files[i] = nf
	}
	if !moved {
		return
	}
	record(m.ID, recordedDisk(m.ID), files)
	removeEmptyDirs(strings.TrimSuffix(from, "/"))
	sys.Info("[%s] files moved to %s (Lemonade name user.%s -> user.%s)", m.ID, strings.TrimSuffix(to, "/"), old, name(m))
}

// removeEmptyDirs removes empty folders below and including d (deepest first; folders with files stay).
func removeEmptyDirs(d string) {
	var dirs []string
	_ = filepath.WalkDir(d, func(p string, x os.DirEntry, err error) error {
		if err == nil && x.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, x := range dirs {
		_ = os.Remove(x)
	}
}

type dlFile struct{ repo, rel, dest string } // rel: path in the repo
type fileplan struct {
	files        []dlFile
	links        [][2]string // link, target
	main, mmproj string      // absolute paths that are registered
}

// planFiles works out which files a model needs and where they go below r (lists the repos on Hugging Face).
func planFiles(e *env.Env, m config.Model, r string) (fileplan, error) {
	var p fileplan
	if m.HF != nil {
		var names []string
		for _, f := range m.HF.Files {
			list, err := hfList(f.Repo)
			if err != nil {
				return p, fmt.Errorf("listing %s: %v", f.Repo, err)
			}
			n := 0
			for _, x := range list {
				if x.Type != "file" || !matchAny(f.Include, x.Path) {
					continue
				}
				n++
				p.files = append(p.files, dlFile{f.Repo, x.Path, filepath.Join(r, f.Dir, x.Path)})
				names = append(names, filepath.Join(f.Dir, x.Path))
			}
			if n == 0 {
				return p, fmt.Errorf("no file in %s matches %v", f.Repo, f.Include)
			}
		}
		for _, l := range m.HF.Links {
			t := l.Target // a path with a "/" is relative to the models folder, a bare file name to the link's folder
			if strings.Contains(t, "/") && !filepath.IsAbs(t) {
				t = filepath.Join(r, t)
			}
			p.links = append(p.links, [2]string{filepath.Join(r, l.Link), t})
			names = append(names, l.Link)
		}
		sort.Strings(names)
		for _, g := range m.HF.Expose {
			for _, n := range names {
				if ok, _ := path.Match(g, n); !ok {
					continue
				}
				if strings.Contains(strings.ToLower(filepath.Base(n)), "mmproj") {
					if p.mmproj == "" {
						p.mmproj = filepath.Join(r, n)
					}
				} else if p.main == "" {
					p.main = filepath.Join(r, n)
				}
			}
		}
	} else {
		repo, variant, ok := strings.Cut(m.Source, ":")
		if !ok || !strings.Contains(repo, "/") {
			return p, fmt.Errorf("source must be owner/repo:VARIANT (got %q)", m.Source)
		}
		list, err := hfList(repo)
		if err != nil {
			return p, fmt.Errorf("listing %s: %v", repo, err)
		}
		// the variant is a folder, else an exact file path, else part of a file name at the top of the repo
		mode := "part"
		for _, x := range list {
			if strings.HasPrefix(x.Path, variant+"/") && strings.HasSuffix(x.Path, ".gguf") {
				mode = "folder"
				break
			}
			if x.Path == variant {
				mode = "exact"
			}
		}
		if mode == "part" && strings.Contains(variant, "/") { // folder/quantization: files of a folder, told apart by the name
			for _, x := range list {
				if x.Type == "file" && buildOf(x.Path) == variant {
					mode = "build"
					break
				}
			}
		}
		var mains []string
		for _, x := range list {
			if x.Type != "file" || !strings.HasSuffix(x.Path, ".gguf") {
				continue
			}
			base := filepath.Base(x.Path)
			isMM := strings.Contains(strings.ToLower(base), "mmproj")
			switch {
			case m.MMProj != "" && x.Path == m.MMProj:
				p.mmproj = filepath.Join(r, name(m), x.Path)
			case isMM:
				continue
			case mode == "folder" && strings.HasPrefix(x.Path, variant+"/"), mode == "exact" && x.Path == variant, mode == "build" && buildOf(x.Path) == variant,
				mode == "part" && !strings.Contains(x.Path, "/") && strings.Contains(base, variant):
			default:
				continue
			}
			p.files = append(p.files, dlFile{repo, x.Path, filepath.Join(r, name(m), x.Path)})
			if !isMM {
				mains = append(mains, filepath.Join(r, name(m), x.Path))
			}
		}
		if len(mains) == 0 {
			return p, fmt.Errorf("no file in %s matches the variant %q", repo, variant)
		}
		if m.MMProj != "" && p.mmproj == "" {
			return p, fmt.Errorf("%s has no %s", repo, m.MMProj)
		}
		sort.Strings(mains)
		p.main = mains[0]
	}
	if p.main == "" && m.Comfy() && len(p.files) > 0 { // ComfyUI: no Lemonade entry, the first file stands for the model
		p.main = p.files[0].dest
	}
	if p.main == "" {
		return p, fmt.Errorf("no main model file found (check hf.expose)")
	}
	return p, nil
}

func matchAny(patterns []string, p string) bool {
	for _, g := range patterns {
		if ok, _ := path.Match(g, p); ok {
			return true
		}
	}
	return false
}

// ---- what the state file records per model ------------------------------------------------------------
func recordedDisk(id string) string { return sys.StateGet("model_disk:" + id) }

func recordedFiles(id string) []string {
	var l []string
	_ = json.Unmarshal([]byte(sys.StateGet("model_files:"+id)), &l)
	return l
}

func record(id, disk string, files []string) {
	b, _ := json.Marshal(files)
	sys.StateSet("model_disk:"+id, disk)
	sys.StateSet("model_files:"+id, string(b))
}

func forget(id string) {
	sys.StateSet("model_ckpt:"+id, "")
	sys.StateSet("model_disk:"+id, "")
	sys.StateSet("model_files:"+id, "")
	sys.StateSet("model_oids:"+id, "")
	sys.StateSet("lemonade_name:"+id, "")
}

// recordedOids are the Hugging Face file ids of a model's files when they were downloaded ("repo/path" -> id).
func recordedOids(id string) map[string]string {
	m := map[string]string{}
	_ = json.Unmarshal([]byte(sys.StateGet("model_oids:"+id)), &m)
	return m
}

func recordOids(id string, files []dlFile) {
	m := map[string]string{}
	for _, f := range files {
		if o := fileOid(f.repo, f.rel); o != "" {
			m[f.repo+"/"+f.rel] = o
		}
	}
	b, _ := json.Marshal(m)
	sys.StateSet("model_oids:"+id, string(b))
}

// changedOnHF: the file has a recorded id and Hugging Face now has a different one.
func changedOnHF(rec map[string]string, f dlFile) bool {
	old, cur := rec[f.repo+"/"+f.rel], fileOid(f.repo, f.rel)
	return old != "" && cur != "" && old != cur
}

// usedByOthers: files that another installed model (state) also owns.
func usedByOthers(e *env.Env, id string) map[string]bool {
	u := map[string]bool{}
	for _, m := range e.O.Catalog {
		if m.ID == id || recordedDisk(m.ID) == "" {
			continue
		}
		for _, f := range recordedFiles(m.ID) {
			u[f] = true
		}
	}
	return u
}

// ---- install / move / delete --------------------------------------------------------------------------

// placeModel downloads (or moves) the files of m onto its disk and registers it with Lemonade.
// Files are owned by the model in the state file from the moment they are created, so a failure never leaves
// files that a later delete would not find: a new install records what it has (a retry resumes it); a move that
// fails removes the new copies (the old files stay registered and recorded).
func placeModel(e *env.Env, m config.Model) (err error) {
	want := diskOf(m)
	r, err := rootOf(e, m, want)
	if err != nil {
		return err
	}
	p, err := planFiles(e, m, r)
	if err != nil {
		return err
	}
	if d := recordedDisk(m.ID); d != "" { // registered under an older name: its folder follows the new name
		if dr, err := rootOf(e, m, d); err == nil && !m.Comfy() {
			moveToNewName(e, m, dr)
		}
	}
	old := recordedDisk(m.ID)
	oldFiles := recordedFiles(m.ID)
	var oldRoot string
	if old != "" && old != want {
		if oldRoot, err = rootOf(e, m, old); err != nil {
			return fmt.Errorf("it is recorded on the %s disk, which is not set up: %v", old, err)
		}
		sys.Info("[%s] moving from the %s disk to the %s disk", m.ID, old, want)
	}
	rec := recordedOids(m.ID)
	var owned []string
	defer func() {
		if err == nil || e.O.DryRun || len(owned) == 0 {
			return
		}
		if oldRoot != "" {
			removeFiles(e, m.ID, withPart(owned), r)
			return
		}
		record(m.ID, want, withPart(owned))
	}()
	for _, f := range p.files {
		owned = append(owned, f.dest)
		size := hfSize(f.repo, f.rel)
		changed := changedOnHF(rec, f) // a newer version on Hugging Face: download it (the old file stays until the new one is complete)
		if fi, err := os.Stat(f.dest); err == nil && (size == 0 || fi.Size() == size) && !changed {
			continue
		}
		if oldRoot != "" && !changed { // copy from the old disk instead of downloading again
			src := filepath.Join(oldRoot, strings.TrimPrefix(f.dest, r+"/"))
			if fi, err := os.Stat(src); err == nil && (size == 0 || fi.Size() == size) {
				mkdirs(e, filepath.Dir(f.dest))
				if err := sys.Run("cp", "-p", "--reflink=auto", src, f.dest); err != nil {
					return fmt.Errorf("copy %s: %v", f.rel, err)
				}
				continue
			}
		}
		mkdirs(e, filepath.Dir(f.dest))
		sys.Info("  downloading %s/%s (%.1f GB)", f.repo, f.rel, float64(size)/1e9)
		if _, err := sys.Download("https://huggingface.co/"+f.repo+"/resolve/main/"+f.rel, f.dest, hfHeaders()); err != nil {
			return fmt.Errorf("%s: %v", f.rel, err)
		}
	}
	for _, l := range p.links {
		mkdirs(e, filepath.Dir(l[0]))
		_ = sys.Run("ln", "-sfn", l[1], l[0])
		owned = append(owned, l[0])
	}
	if m.HF != nil && m.HF.Readme != "" {
		f := filepath.Join(filepath.Dir(p.main), "README-"+name(m)+".txt")
		sys.WriteFile(f, m.HF.Readme+"\n", 0644, "")
		owned = append(owned, f)
	}
	sys.MakeReadable(r)
	if err = register(e, m, p); err != nil {
		return err
	}
	if oldRoot != "" {
		removeFiles(e, m.ID, oldFiles, oldRoot)
	} else if renamedNow[m.ID] != "" { // files of the old name that the new one does not use (README-<old name>.txt)
		keep := map[string]bool{}
		for _, f := range owned {
			keep[f] = true
		}
		var stale []string
		for _, f := range oldFiles {
			if !keep[f] && strings.Contains(filepath.Base(f), renamedNow[m.ID]) {
				stale = append(stale, f)
			}
		}
		removeFiles(e, m.ID, stale, r)
	}
	if !e.O.DryRun {
		record(m.ID, want, owned)
		recordOids(m.ID, p.files)
	}
	return nil
}

// withPart adds the partial-download name of every file (a failed download leaves <file>.part).
func withPart(files []string) []string {
	out := append([]string(nil), files...)
	for _, f := range files {
		out = append(out, f+".part")
	}
	return out
}

// register tells Lemonade where the files are (registers or updates user.<name>).
func register(e *env.Env, m config.Model, p fileplan) error {
	if m.Comfy() {
		return writeWorkflow(e, m)
	}
	cp := map[string]string{"main": p.main}
	body := map[string]any{"model_name": "user." + name(m), "recipe": "llamacpp", "source": "local_path", "checkpoints": cp}
	if p.mmproj != "" {
		cp["mmproj"] = p.mmproj
		body["labels"] = []string{"vision"}
	}
	if e.O.DryRun {
		b, _ := json.Marshal(body)
		sys.Dry("register in Lemonade: %s", b)
		return nil
	}
	out, err := lemonade.Post(e, "/api/v1/models/register", body)
	if err != nil {
		if strings.Contains(string(out), "variant") {
			return fmt.Errorf("this Lemonade cannot register model files by path (needs 2026.50.2 or newer; run: sudo llm-provision setup, Update): %s", out)
		}
		return fmt.Errorf("register: %v: %s", err, out)
	}
	if old := registeredName(m); old != name(m) { // the name changed: remove the old entry (unless another model is registered under it)
		renamedNow[m.ID] = old
		if !nameInUse(m.ID, old) {
			if err := lemonade.CLI("delete", "user."+old); err != nil {
				sys.Warn("[%s] Lemonade did not delete the old entry user.%s (%v)", m.ID, old, err)
			}
		}
		sys.OK("[%s] Lemonade name user.%s -> user.%s", m.ID, old, name(m))
	}
	sys.StateSet("lemonade_name:"+m.ID, name(m))
	b, _ := json.Marshal(map[string]string{"main": p.main, "mmproj": p.mmproj})
	sys.StateSet("model_ckpt:"+m.ID, string(b))
	return nil
}

// recordedPlan is the registered main and mmproj file of an installed model: recorded at registration, else read
// from Lemonade's entry (an older llm-provision did not record them). ok = false when neither knows them.
func recordedPlan(e *env.Env, m config.Model) (fileplan, bool) {
	var c map[string]string
	if json.Unmarshal([]byte(sys.StateGet("model_ckpt:"+m.ID)), &c) != nil || c["main"] == "" {
		b, err := lemonade.Get(e, "/api/v1/models/"+lemonadeID(m))
		var r struct {
			Checkpoints map[string]string `json:"checkpoints"`
		}
		if err != nil || json.Unmarshal(b, &r) != nil || !filepath.IsAbs(r.Checkpoints["main"]) {
			return fileplan{}, false
		}
		c = r.Checkpoints
	}
	return fileplan{main: c["main"], mmproj: c["mmproj"]}, true
}

// keepModel is models --apply for an installed model on the disk it is set to: no network. A model registered under
// an older name moves to the folder of its id and is registered under it; a model Lemonade does not list is
// registered again from its recorded files. done = false: its files are not all there (or not known), so it is
// placed like a new install (placeModel).
func keepModel(e *env.Env, m config.Model, list []lemonade.Model) (done bool, err error) {
	r, err := rootOf(e, m, diskOf(m))
	if err != nil {
		return false, err
	}
	if m.Comfy() { // no Lemonade entry: its files and its workflow
		for _, f := range recordedFiles(m.ID) {
			if !strings.HasSuffix(f, ".part") && !sys.FileExists(f) && !e.O.DryRun {
				sys.Warn("[%s] %s is missing: downloading the model's missing files", m.ID, f)
				return false, nil
			}
		}
		return true, writeWorkflow(e, m)
	}
	p, ok := recordedPlan(e, m)
	if !ok {
		return false, nil
	}
	old := registeredName(m)
	if old != name(m) && m.Source != "" && m.HF == nil { // the folder follows the name
		from, to := r+"/"+old+"/", r+"/"+name(m)+"/"
		moveToNewName(e, m, r)
		p.main, p.mmproj = strings.Replace(p.main, from, to, 1), strings.Replace(p.mmproj, from, to, 1)
	}
	for _, f := range recordedFiles(m.ID) {
		if !strings.HasSuffix(f, ".part") && !sys.FileExists(f) && !e.O.DryRun {
			sys.Warn("[%s] %s is missing: downloading the model's missing files", m.ID, f)
			return false, nil
		}
	}
	if known, _ := lemonadeState(m, list); known && old == name(m) {
		return true, nil // registered under its id, files there: nothing to do
	}
	if err := register(e, m, p); err != nil {
		return true, err
	}
	if old := renamedNow[m.ID]; old != "" { // README-<old name>.txt of hf: models becomes README-<id>.txt
		files := recordedFiles(m.ID)
		if m.HF != nil && m.HF.Readme != "" && !e.O.DryRun {
			f := filepath.Join(filepath.Dir(p.main), "README-"+name(m)+".txt")
			sys.WriteFile(f, m.HF.Readme+"\n", 0644, "")
			if !sys.ContainsStr(files, f) {
				record(m.ID, diskOf(m), append(files, f))
			}
		}
		var stale []string
		for _, f := range recordedFiles(m.ID) {
			if strings.Contains(filepath.Base(f), old) && strings.HasPrefix(filepath.Base(f), "README-") {
				stale = append(stale, f)
			}
		}
		if len(stale) > 0 {
			removeFiles(e, m.ID, stale, r)
			var keep []string
			for _, f := range recordedFiles(m.ID) {
				if !sys.ContainsStr(stale, f) {
					keep = append(keep, f)
				}
			}
			record(m.ID, diskOf(m), keep)
		}
	}
	return true, nil
}

// removeFiles deletes the given files of a model below r, except files another model still uses, then empty folders.
func removeFiles(e *env.Env, id string, files []string, r string) {
	keep := usedByOthers(e, id)
	dirs := map[string]bool{}
	for _, f := range files {
		if !strings.HasPrefix(f, r+"/") || keep[f] {
			continue
		}
		_ = sys.Run("rm", "-f", f)
		for d := filepath.Dir(f); strings.HasPrefix(d, r+"/"); d = filepath.Dir(d) {
			dirs[d] = true
		}
	}
	var ds []string
	for d := range dirs {
		ds = append(ds, d)
	}
	sort.Slice(ds, func(i, j int) bool { return len(ds[i]) > len(ds[j]) }) // deepest first
	for _, d := range ds {
		if e.O.DryRun {
			continue
		}
		_ = os.Remove(d) // only removes empty folders
	}
}

// removeModel unregisters a model and deletes its files.
func removeModel(e *env.Env, m config.Model) {
	if pulled(m) {
		removePulled(e, m)
		return
	}
	if m.IsRow() { // only the Lemonade entry: the files belong to its base
		if e.O.DryRun {
			sys.Dry("lemonade delete %s", lemonadeID(m))
		} else if err := lemonade.CLI("delete", lemonadeID(m)); err != nil {
			sys.Warn("[%s] Lemonade did not delete %s (%v)", m.ID, lemonadeID(m), err)
			return
		}
		if !e.O.DryRun {
			forget(m.ID)
		}
		sys.OK("[%s] removed from Lemonade (the files stay with %s)", m.ID, m.Base)
		return
	}
	d := recordedDisk(m.ID)
	r, err := rootOf(e, m, d)
	if err != nil {
		sys.Warn("[%s] %v; files not removed", m.ID, err)
		return
	}
	if m.Comfy() { // no Lemonade entry: the workflow and the files no other model uses
		comfyui.RemoveWorkflow(e, m.ID)
		removeFiles(e, m.ID, recordedFiles(m.ID), r)
		if !e.O.DryRun {
			forget(m.ID)
		}
		sys.OK("[%s] removed from ComfyUI's folders on the %s disk", m.ID, d)
		return
	}
	removeOldEngineEntries(e, m)
	if e.O.DryRun {
		sys.Dry("lemonade delete %s", registeredName(m))
	} else if err := lemonade.CLI("delete", registeredName(m)); err != nil {
		sys.Warn("[%s] Lemonade did not delete the registration (%v)", m.ID, err)
	}
	removeFiles(e, m.ID, recordedFiles(m.ID), r)
	if !e.O.DryRun {
		forget(m.ID)
	}
	sys.OK("[%s] removed from the %s disk", m.ID, d)
}

// toRemove lists installed models (state) that are set to install: false, and the engine rows of a base that is
// (or that is no longer in the catalog's install list).
func toRemove(e *env.Env) []config.Model {
	var l []config.Model
	for _, m := range e.O.Catalog {
		if recordedDisk(m.ID) == "" {
			continue
		}
		if b, _ := baseOf(e.O.Catalog, m); !m.Install || (m.IsRow() && !b.Install) {
			l = append(l, m)
		}
	}
	return l
}

// mkdirs creates missing folders (not in dry-run mode; existing folders are not changed).
func mkdirs(e *env.Env, d string) {
	if !e.O.DryRun {
		sys.EnsureDirQuiet(d, 0755)
	}
}

// nameInUse: another model of the state file is registered in Lemonade under this name.
func nameInUse(id, n string) bool {
	for k, v := range sys.StateValues("lemonade_name:") {
		if k != id && v == n {
			return true
		}
	}
	return false
}
