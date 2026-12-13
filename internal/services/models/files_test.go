package models

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/hw"
	"llm-provisioner/internal/sys"
)

func testEnv() *env.Env {
	o := config.Defaults()
	o.DataDisk, o.DataMount = "/dev/test", "/opt/llm"
	return &env.Env{O: o}
}

func TestPlanFolderVariant(t *testing.T) {
	hfCache["o/r"] = []hfFile{
		{"file", "UD-Q4_K_XL/M-UD-Q4_K_XL-00002-of-00002.gguf", 2},
		{"file", "UD-Q4_K_XL/M-UD-Q4_K_XL-00001-of-00002.gguf", 1},
		{"file", "UD-IQ4_XS/M-UD-IQ4_XS-00001-of-00001.gguf", 1},
		{"file", "mmproj-BF16.gguf", 1}, {"file", "mmproj-F16.gguf", 1}, {"file", "README.md", 1},
	}
	m := config.Model{ID: "x", LemonadeName: "M-Q4", Source: "o/r:UD-Q4_K_XL", MMProj: "mmproj-BF16.gguf"}
	p, err := planFiles(testEnv(), m, "/R")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.files) != 3 || p.main != "/R/x/UD-Q4_K_XL/M-UD-Q4_K_XL-00001-of-00002.gguf" || p.mmproj != "/R/x/mmproj-BF16.gguf" {
		t.Fatalf("got %d files, main %s, mmproj %s", len(p.files), p.main, p.mmproj)
	}
}

func TestPlanNameVariant(t *testing.T) {
	hfCache["o/s"] = []hfFile{{"file", "s-Q4_K_M.gguf", 1}, {"file", "s-Q4_K_S.gguf", 1}, {"file", "Q4_K_M/big-00001-of-00002.gguf", 1}}
	p, err := planFiles(testEnv(), config.Model{ID: "s", Source: "o/s:Q4_K_M"}, "/R")
	if err != nil {
		t.Fatal(err)
	}
	// a folder named like the variant wins over a file name that contains it
	if p.main != "/R/s/Q4_K_M/big-00001-of-00002.gguf" || len(p.files) != 1 {
		t.Fatalf("main %s, %d files", p.main, len(p.files))
	}
	hfCache["o/t"] = []hfFile{{"file", "t-Q4_K_M.gguf", 1}, {"file", "t-Q4_K_S.gguf", 1}}
	p, _ = planFiles(testEnv(), config.Model{ID: "t", Source: "o/t:Q4_K_M"}, "/R")
	if p.main != "/R/t/t-Q4_K_M.gguf" || len(p.files) != 1 {
		t.Fatalf("main %s, %d files", p.main, len(p.files))
	}
}

func TestPlanHFSpecWithLink(t *testing.T) {
	hfCache["a/coder"] = []hfFile{{"file", "IQ2/c-00001-of-00002.gguf", 1}, {"file", "IQ2/c-00002-of-00002.gguf", 1}}
	hfCache["a/base"] = []hfFile{{"file", "Engram.gguf", 1}, {"file", "other.gguf", 1}}
	m := config.Model{ID: "c", LemonadeName: "C", HF: &config.HFSpec{
		Files:  []config.HFFile{{Repo: "a/coder", Dir: "Coder", Include: []string{"IQ2/*.gguf"}}, {Repo: "a/base", Dir: "Base", Include: []string{"Engram.gguf"}}},
		Links:  []config.HFLink{{Link: "Coder/IQ2/c-00003-of-00003.gguf", Target: "Base/Engram.gguf"}},
		Expose: []string{"Coder/IQ2/*.gguf"}}}
	p, err := planFiles(testEnv(), m, "/R")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.files) != 3 || len(p.links) != 1 || p.links[0][1] != "/R/Base/Engram.gguf" || p.main != "/R/Coder/IQ2/c-00001-of-00002.gguf" {
		t.Fatalf("%+v", p)
	}
}

func TestRootNeedsSecondDisk(t *testing.T) {
	e := testEnv()
	e.O.DataDisk = "none"
	if _, err := root(e, "data"); err == nil {
		t.Fatal("data disk accepted without a second disk")
	}
	if r, _ := root(testEnv(), "data"); r != "/opt/llm/models" {
		t.Fatalf("got %s", r)
	}
}

// Files another installed model still uses are kept when one model is removed.
func TestRemoveKeepsSharedFiles(t *testing.T) {
	dir := t.TempDir()
	sys.StatePath = filepath.Join(dir, "state.json")
	r := filepath.Join(dir, "models")
	shared, own := filepath.Join(r, "Base/Engram.gguf"), filepath.Join(r, "A/a.gguf")
	for _, f := range []string{shared, own} {
		os.MkdirAll(filepath.Dir(f), 0755)
		os.WriteFile(f, []byte("x"), 0644)
	}
	e := testEnv()
	e.O.Catalog = []config.Model{{ID: "a"}, {ID: "b"}}
	record("a", "system", []string{shared, own})
	record("b", "system", []string{shared})
	removeFiles(e, "a", recordedFiles("a"), r)
	if _, err := os.Stat(own); err == nil {
		t.Error("own file not removed")
	}
	if _, err := os.Stat(filepath.Join(r, "A")); err == nil {
		t.Error("empty folder not removed")
	}
	if _, err := os.Stat(shared); err != nil {
		t.Error("shared file removed")
	}
}

// A new install that fails at the register step keeps its files in the state file, so deselecting the model
// later finds and deletes them (including a half-finished download).
func TestFailedInstallIsRecorded(t *testing.T) {
	dir := t.TempDir()
	sys.StatePath = filepath.Join(dir, "state.json")
	e := testEnv()
	e.O.DataMount, e.O.Port = dir, 1 // port 1: nothing answers, register fails
	hfCache["t/r"] = []hfFile{{"file", "M-Q4.gguf", 5}}
	m := config.Model{ID: "t", LemonadeName: "M", Source: "t/r:Q4", Disk: "data"}
	f := filepath.Join(dir, "models", "t", "M-Q4.gguf")
	os.MkdirAll(filepath.Dir(f), 0755)
	os.WriteFile(f, []byte("12345"), 0644) // already downloaded: no network needed
	os.WriteFile(f+".part", []byte("1"), 0644)
	if err := placeModel(e, m); err == nil {
		t.Fatal("register without Lemonade did not fail")
	}
	if recordedDisk("t") != "data" {
		t.Fatalf("not recorded: %q", recordedDisk("t"))
	}
	e.O.Catalog = []config.Model{m}
	removeFiles(e, "t", recordedFiles("t"), filepath.Join(dir, "models"))
	if _, err := os.Stat(filepath.Join(dir, "models", "t")); err == nil {
		t.Error("files left behind after delete")
	}
}

// Select counts the space that deleted models give back, because Install deletes before it places.
func TestSelectCountsFreedSpace(t *testing.T) {
	dir := t.TempDir()
	sys.StatePath = filepath.Join(dir, "state.json")
	e := testEnv()
	e.O.DataMount = dir
	e.HW = hw.New(e.O)
	e.HW.GTT = 120
	e.O.ReserveGB = sys.FreeGiB(dir) - 10 // 10 GB left to use on the second disk
	e.O.ModelCatalog = []config.Model{
		{ID: "old", Source: "o/r:A", SizeGB: 30, RAMGiB: 10, Disk: "data", Install: false},
		{ID: "new", Source: "o/r:B", SizeGB: 30, RAMGiB: 10, Disk: "data", Install: true},
	}
	Select(e)
	if len(e.Selected) != 0 {
		t.Fatalf("selected %v although 30 GB does not fit in 10 GB", e.Selected)
	}
	record("old", "data", []string{filepath.Join(dir, "models", "old.gguf")}) // installed, now set to false
	Select(e)
	if len(e.Selected) != 1 || e.O.Catalog[e.Selected[0]].ID != "new" {
		t.Fatalf("the space of the deleted model was not counted: %v", e.Selected)
	}
}

// The abliterated Q4_K_XL build downloads its four shards and the vision file, not the 1.2 GB imatrix file.
func TestAbliteratedNoImatrix(t *testing.T) {
	e := testEnv()
	config.LoadCatalog(e.O)
	var m config.Model
	for _, c := range e.O.Catalog {
		if c.ID == "huihui-ai-abl-flashnext-q4kxl" {
			m = c
		}
	}
	repo := m.HF.Files[0].Repo
	var l []hfFile
	for i := 1; i <= 4; i++ {
		l = append(l, hfFile{"file", fmt.Sprintf("unsloth-UD-Q4_K_XL-V2/Qwen3.8-Flash-Next-UD-Q4_K_XL-0000%d-of-00004.gguf", i), 1})
	}
	l = append(l, hfFile{"file", "unsloth-UD-Q4_K_XL-V2/imatrix_micro3.gguf", 1}, hfFile{"file", "unsloth-UD-Q4_K_XL/Qwen3.8-Flash-Next-UD-Q4_K_XL-00001-of-00004.gguf", 1},
		hfFile{"file", "mmproj-Qwen3.8-Flash-Next-BF16.gguf", 1})
	hfCache[repo] = l
	p, err := planFiles(e, m, "/R")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.files) != 5 {
		t.Fatalf("%d files: %v", len(p.files), p.files)
	}
	for _, f := range p.files {
		if strings.Contains(f.rel, "imatrix") {
			t.Errorf("imatrix file planned: %s", f.rel)
		}
	}
	if !strings.HasSuffix(p.main, "UD-Q4_K_XL-00001-of-00004.gguf") || !strings.HasSuffix(p.mmproj, "mmproj-Qwen3.8-Flash-Next-BF16.gguf") {
		t.Errorf("main %s mmproj %s", p.main, p.mmproj)
	}
}

func TestPlanNestedVariant(t *testing.T) {
	hfCache["o/n"] = []hfFile{
		{"file", "unsloth/UD-Q4_K_XL/Q-UD-Q4_K_XL-00002-of-00002.gguf", 1}, {"file", "unsloth/UD-Q4_K_XL/Q-UD-Q4_K_XL-00001-of-00002.gguf", 1},
		{"file", "ISTA-DASLab/Q-RCO-IQ3_S-00001-of-00002.gguf", 1}, {"file", "ISTA-DASLab/Q-RCO-IQ3_S-00002-of-00002.gguf", 1},
		{"file", "ISTA-DASLab/Q-RCO-Q2_K_XL-00001-of-00001.gguf", 1},
	}
	p, err := planFiles(testEnv(), config.Model{ID: "n", Source: "o/n:unsloth/UD-Q4_K_XL"}, "/R")
	if err != nil || len(p.files) != 2 || p.main != "/R/n/unsloth/UD-Q4_K_XL/Q-UD-Q4_K_XL-00001-of-00002.gguf" {
		t.Fatalf("folder: %v %d %s", err, len(p.files), p.main)
	}
	p, err = planFiles(testEnv(), config.Model{ID: "n", Source: "o/n:ISTA-DASLab/IQ3_S"}, "/R")
	if err != nil || len(p.files) != 2 || p.main != "/R/n/ISTA-DASLab/Q-RCO-IQ3_S-00001-of-00002.gguf" {
		t.Fatalf("named: %v %d %s", err, len(p.files), p.main)
	}
}

// A source: model registered under an older name moves to the folder of its id (no download) on apply.
func TestMoveToNewName(t *testing.T) {
	dir := t.TempDir()
	sys.StatePath = filepath.Join(dir, "state.json")
	e := testEnv()
	r := filepath.Join(dir, "models")
	old := filepath.Join(r, "Old-Q4", "Q4", "m.gguf")
	os.MkdirAll(filepath.Dir(old), 0755)
	os.WriteFile(old, []byte("x"), 0644)
	record("pub-m", "system", []string{old})
	sys.StateSet("lemonade_name:pub-m", "Old-Q4")
	m := config.Model{ID: "pub-m", Source: "pub/r:Q4"}
	moveToNewName(e, m, r)
	nf := filepath.Join(r, "pub-m", "Q4", "m.gguf")
	if !sys.FileExists(nf) || recordedFiles("pub-m")[0] != nf {
		t.Fatalf("not moved: %v", recordedFiles("pub-m"))
	}
	if _, err := os.Stat(filepath.Join(r, "Old-Q4")); err == nil {
		t.Error("old folder left behind")
	}
	hf := config.Model{ID: "pub-h", HF: &config.HFSpec{}} // hf: models keep their folder
	record("pub-h", "system", []string{filepath.Join(r, "Old-H", "h.gguf")})
	sys.StateSet("lemonade_name:pub-h", "Old-H")
	moveToNewName(e, hf, r)
	if recordedFiles("pub-h")[0] != filepath.Join(r, "Old-H", "h.gguf") {
		t.Fatal("hf model moved")
	}
}

// models --apply on an installed model needs no network: a source: model registered under an older name moves to
// the folder of its id and registers from its recorded files; a model with a file missing is placed again.
func TestKeepModel(t *testing.T) {
	dir := t.TempDir()
	sys.StatePath = filepath.Join(dir, "state.json")
	e := testEnv()
	e.O.DryRun = false
	old := filepath.Join(dir, "no-such-folder", "Old", "m.gguf")
	m := config.Model{ID: "pub-m", Source: "pub/r:Q4"}
	record("pub-m", "system", []string{old})
	sys.StateSet("lemonade_name:pub-m", "Old")
	sys.StateSet("model_ckpt:pub-m", `{"main":"`+old+`"}`)
	if done, err := keepModel(e, m, nil); done || err != nil { // the file is not there: placed again
		t.Fatalf("missing file: done %v err %v", done, err)
	}
}
