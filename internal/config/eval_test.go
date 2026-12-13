package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Ranks come from the eval scores only: best score first, ties get "=", no result means no rank.
func TestRankByEval(t *testing.T) {
	l := []Model{{ID: "a", Eval: &EvalResult{Score: 50}}, {ID: "b", Rank: "1"}, {ID: "c", Eval: &EvalResult{Score: 70}},
		{ID: "d", Eval: &EvalResult{Score: 50}}, {ID: "e", Eval: &EvalResult{Score: 10}}}
	RankByEval(l)
	got := []string{}
	for _, m := range l {
		got = append(got, m.ID+":"+m.Rank)
	}
	if s := strings.Join(got, " "); s != "a:2= b: c:1 d:2= e:4" {
		t.Fatalf("ranks %s", s)
	}
}

// An eval result written while a menu had the config open survives the menu's save; the old eval_score key loads
// and is removed.
func TestSaveKeepsEvalResults(t *testing.T) {
	f := filepath.Join(t.TempDir(), "config.yaml")
	in := "port: 13305\nmodel_catalog:\n  - id: mine\n    install: true\n    source: o/r:Q\n    rank: '3'\n    eval_score: old text\n  - id: two\n    source: o/r:Q2\n"
	if err := os.WriteFile(f, []byte(in), 0644); err != nil {
		t.Fatal(err)
	}
	menu := Defaults()
	menu.ConfigFile = f
	Load(menu, f)
	LoadCatalog(menu)

	ev := Defaults()
	ev.ConfigFile = f
	Load(ev, f)
	SaveEval(ev, "two", EvalResult{Date: "2026-12-07", Score: 61.5, CodingFinal: 100, CodingTotal: 145, Minutes: 80})

	menu.ModelCatalog[0].Install = false // the menu's change, saved with its stale copy of the catalog
	Save(menu)
	b, _ := os.ReadFile(f)
	s := string(b)
	for _, want := range []string{"score: 61.5", "minutes: 80", "install: false"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "eval_score") || strings.Contains(s, "rank: '3'") {
		t.Fatalf("old eval_score / rank kept:\n%s", s)
	}
	o := Defaults()
	Load(o, f)
	LoadCatalog(o)
	for _, m := range o.Catalog {
		if m.ID == "two" && (m.Rank != "1" || m.Eval == nil || m.Eval.Score != 61.5) {
			t.Fatalf("two: rank %q eval %+v", m.Rank, m.Eval)
		}
		if m.ID == "mine" && m.Rank != "" {
			t.Fatalf("mine has no eval but rank %q", m.Rank)
		}
	}
}

// The template has no ranks from the old review test.
func TestTemplateHasNoOldRanks(t *testing.T) {
	o := Defaults()
	LoadCatalog(o)
	for _, m := range o.Catalog {
		if m.Rank != "" && m.Eval == nil {
			t.Errorf("%s has rank %q without an eval result", m.ID, m.Rank)
		}
	}
}

// An incomplete result (server errors) gets no rank and says so.
func TestRankSkipsIncomplete(t *testing.T) {
	l := []Model{{ID: "a", Eval: &EvalResult{Score: 50}}, {ID: "b", Eval: &EvalResult{Score: 90, Incomplete: "3 request(s) failed"}}}
	RankByEval(l)
	if l[0].Rank != "1" || l[1].Rank != "" || !strings.HasPrefix(l[1].Eval.Summary(), "INCOMPLETE, not ranked") {
		t.Fatalf("ranks %q %q, summary %s", l[0].Rank, l[1].Rank, l[1].Eval.Summary())
	}
}

// llama-perplexity scores of older eval runs move into the perplexity: block (minutes = total minus the tests).
func TestMovePerplexity(t *testing.T) {
	m := Model{ID: "a", Eval: &EvalResult{Date: "d", HellaSwag: 80, WinoGrande: 70, Minutes: 30, LedgerMin: 10, PlanMin: 10, CodingMin: 5}}
	movePerplexity(&m)
	if m.Eval.HellaSwag != 0 || m.Perplexity == nil || m.Perplexity.HellaSwag != 80 || m.Perplexity.Minutes != 5 || !m.Perplexity.Estimated || m.Perplexity.Average() != 75 {
		t.Fatalf("%+v %+v", m.Eval, m.Perplexity)
	}
}

// A chat model's helpers: one role at a time, an empty set is nil (nothing written), and they survive a save.
func TestHelperSet(t *testing.T) {
	h := SetRole(nil, "main", "unsloth-qwen35-4b-helper")
	h = SetRole(h, "vision", "none")
	if h.Role("main") != "unsloth-qwen35-4b-helper" || h.Role("vision") != "none" || h.Role("voice") != "" {
		t.Fatalf("%+v", h)
	}
	if SetRole(SetRole(h, "main", ""), "vision", "") != nil {
		t.Fatal("an empty set is nil")
	}
	dir := t.TempDir()
	o := Defaults()
	o.ConfigFile = dir + "/c.yaml"
	Load(o, o.ConfigFile)
	for i := range o.ModelCatalog {
		if o.ModelCatalog[i].ID == "unsloth-qwen38-27b" {
			o.ModelCatalog[i].Helpers = h
		}
	}
	SaveQuiet(o)
	n := Defaults()
	n.ConfigFile = o.ConfigFile
	Load(n, n.ConfigFile)
	LoadCatalog(n)
	for _, m := range n.Catalog {
		if m.ID == "unsloth-qwen38-27b" && (m.Helpers == nil || m.Helpers.Main != "unsloth-qwen35-4b-helper" || m.Helpers.Vision != "none") {
			t.Fatalf("after save: %+v", m.Helpers)
		}
	}
}

// Only the same build of the same repo is a duplicate: two publishers' builds with one Lemonade name are not.
func TestBuildKey(t *testing.T) {
	manual := Model{HF: &HFSpec{Files: []HFFile{{Repo: "unsloth/Qwen4-35B-A3B-GGUF", Include: []string{"UD-Q8_K_XL/*.gguf", "mmproj-BF16.gguf"}}}}}
	upd := Model{Source: "unsloth/Qwen4-35B-A3B-GGUF:UD-Q8_K_XL"}
	if buildKey(manual) != buildKey(upd) {
		t.Fatalf("%q vs %q", buildKey(manual), buildKey(upd))
	}
	if buildKey(Model{Source: "AtomicChat/X-GGUF:Q4_K_M"}) == buildKey(Model{Source: "OpenUncensored/X-GGUF:Q4_K_M"}) {
		t.Fatal("two publishers are two models")
	}
}
