package models

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/sys"
)

// The helper's Lemonade name ends in -Helper and follows the mark.
func TestHelperName(t *testing.T) {
	m := config.Model{ID: "x", LemonadeName: "Small-Helper"}
	if name(m) != "Small" {
		t.Fatalf("unmarked: %s", name(m))
	}
	m.Helper = true
	if name(m) != "Small-Helper" {
		t.Fatalf("marked: %s", name(m))
	}
	if n := name(config.Model{ID: "y", Helper: true}); n != "y-Helper" {
		t.Fatalf("by id: %s", n)
	}
}

// h makes the model under the cursor the helper (it is ticked), the old helper loses the mark, apply shows it.
func TestMenuHelperKey(t *testing.T) {
	m := testMenu(t, true)
	old := m.goTo(t, "qwen35-4b-helper")
	old.Install = true
	r := m.goTo(t, "qwen38-27b")
	m.Update(key("h"))
	if !r.Helper || !r.Install || old.Helper {
		t.Fatalf("helper: new %v (install %v), old %v; msg %q", r.Helper, r.Install, old.Helper, m.msg)
	}
	if !m.pending() {
		t.Fatal("a helper change is a pending change")
	}
	m.Update(key("a"))
	if s := screen(m); !strings.Contains(s, "Helper: qwen35-4b-helper → qwen38-27b") {
		t.Fatalf("apply screen:\n%s", s)
	}
	m.Update(key("esc"))
	m.goTo(t, "qwen38-27b")
	m.Update(key("h"))
	if r.Helper {
		t.Fatal("h on the helper removes the mark")
	}
	m.goTo(t, "kokoro-v1")
	m.Update(key("h"))
	if m.row("kokoro-v1").Helper || !strings.Contains(m.msg, "cannot be the helper") {
		t.Fatalf("speech model as helper: %q", m.msg)
	}
}

// noResults removes the results the template ships with (the tests set their own).
func noResults(m *menu) {
	for i := range m.rows {
		m.rows[i].Eval, m.rows[i].Perplexity, m.rows[i].Bench = nil, nil, nil
	}
	config.RankByEval(m.rows)
}

// The template ships with eval results, so a new install comes ranked.
func TestTemplateRanked(t *testing.T) {
	m := testMenu(t, false)
	if r := m.row("qwen4-35b"); r.Rank != "1" || r.Eval == nil || len(r.Eval.PlanBonus) == 0 {
		t.Fatalf("qwen4-35b: rank %q eval %+v", r.Rank, r.Eval)
	}
}

// e lists the installed chat models, ticks the unranked ones and shows the time.
func TestMenuEvalScreen(t *testing.T) {
	m := testMenu(t, true)
	noResults(m)
	sys.StateSet("model_disk:qwen38-27b", "system")
	sys.StateSet("model_disk:gpt-oss-20b", "system")
	for i := range m.rows {
		if m.rows[i].ID == "gpt-oss-20b" {
			m.rows[i].Eval = &config.EvalResult{Date: "2026-12-07", Score: 40, Minutes: 60}
			m.rows[i].SpeedTPS = 60
		}
		if m.rows[i].ID == "qwen38-27b" {
			m.rows[i].SpeedTPS = 12
		}
	}
	config.RankByEval(m.rows)
	m.Update(key("e"))
	if m.md != mdEval || len(m.evalIDs) != 2 || m.evalIDs[0] != "qwen38-27b" || !m.evalSel["qwen38-27b"] || m.evalSel["gpt-oss-20b"] {
		t.Fatalf("eval screen: md %v ids %v sel %v msg %q", m.md, m.evalIDs, m.evalSel, m.msg)
	}
	s := screen(m)
	for _, want := range []string{"qwen38-27b", "~5 h 00 min", "not ranked", "rank 1, score 40.0 (2026-12-07)", "1 model(s), about 5 h 00 min"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q:\n%s", want, s)
		}
	}
	m.Update(key("down"))
	m.Update(key(" "))
	if _, n := m.evalTotal(); n != 2 {
		t.Fatalf("ticked %d", n)
	}
	m.Update(key("esc"))
	if m.md != mdNone {
		t.Fatal("esc leaves the eval screen")
	}
}

func TestEvalMinutes(t *testing.T) {
	rows := []config.Model{{ID: "a", SpeedTPS: 50, Eval: &config.EvalResult{Minutes: 40}}, {ID: "b", SpeedTPS: 25}, {ID: "c"}}
	if n, _ := evalMinutes(rows, rows[0]); n != 40 {
		t.Errorf("own run: %d", n)
	}
	if n, _ := evalMinutes(rows, rows[1]); n != 80 {
		t.Errorf("scaled by speed: %d", n)
	}
	if n, _ := evalMinutes(rows, rows[2]); n != 40 {
		t.Errorf("no speed: %d", n)
	}
	if n, basis := evalMinutes(rows[1:], rows[1]); n != 120 || !strings.Contains(basis, "rough guess") {
		t.Errorf("nothing measured: %d %s", n, basis)
	}
}

// No recorded helper: nothing to pin.
func TestPinHelperNone(t *testing.T) {
	menuEnv(t, false)
	if err := PinHelper(nil); err != nil {
		t.Fatal(err)
	}
}

// The help pane of the RANK column shows each test's result, points and minutes.
func TestRankHelpDetail(t *testing.T) {
	m := testMenu(t, true)
	noResults(m)
	r := m.goTo(t, "qwen38-27b")
	PlanBonusText["P41"] = "T53 is NOT STARTED, but L107 and L119 say the template documents every key."
	r.Eval = &config.EvalResult{Date: "2026-12-07", Score: 94.1, LedgerFound: 20, PlanFound: 31, PlanWrong: 1, PlanBonus: []string{"P41"}, CodingFirst: 145,
		CodingFinal: 145, CodingTotal: 145, Minutes: 30, LedgerMin: 12, PlanMin: 11, CodingMin: 7}
	r.Perplexity = &config.PerplexityResult{Date: "2026-12-07", HellaSwag: 70.5, WinoGrande: 72, Minutes: 6}
	config.RankByEval(m.rows)
	m.col = colRank
	_, text := m.help()
	s := ansi.Strip(text)
	for _, want := range []string{"Rank 1 of 1", "score 94.1", "25.0 / 25", "20 of 20 found, 0 wrong, 12 min", "22.4 / 25", "31 of 34 found, 1 wrong, 11 min", "Bonus 1 of 14", "P41 T53 is NOT STARTED",
		"50.0 / 50", "145 of 145 test cases (145 on the first try), 7 min", "not in the score", "HellaSwag 70.5", "place 1 of 1", "6 min", "Total eval time 30 min"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q:\n%s", want, s)
		}
	}
}

// p opens the perplexity screen: models without a perplexity result ticked; its help lists the results and caveats.
func TestMenuPerplexityScreen(t *testing.T) {
	m := testMenu(t, true)
	noResults(m)
	sys.StateSet("model_disk:qwen38-27b", "system")
	sys.StateSet("model_disk:gpt-oss-20b", "system")
	for i := range m.rows {
		if m.rows[i].ID == "gpt-oss-20b" {
			m.rows[i].Perplexity = &config.PerplexityResult{Date: "2026-12-07", HellaSwag: 58.2, WinoGrande: 68.8, Minutes: 4}
		}
	}
	m.Update(key("p"))
	if m.md != mdEval || m.job != jobPPL || !m.evalSel["qwen38-27b"] || m.evalSel["gpt-oss-20b"] {
		t.Fatalf("perplexity screen: md %v job %v sel %v msg %q", m.md, m.job, m.evalSel, m.msg)
	}
	title, text := m.help()
	s := ansi.Strip(text)
	for _, want := range []string{"llama-perplexity", "NOT in the score", "1. gpt-oss-20b", "HellaSwag  58.2"} {
		if !strings.Contains(s, want) {
			t.Fatalf("%s missing %q:\n%s", title, want, s)
		}
	}
	if s := screen(m); !strings.Contains(s, "~4 min") {
		t.Fatalf("time estimate missing:\n%s", s)
	}
	m.Update(key("esc"))
	if m.job != "" || m.md != mdNone {
		t.Fatal("esc leaves the perplexity screen")
	}
}
