package models

import (
	tea "github.com/charmbracelet/bubbletea"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/sys"
)

// The Lemonade name is the id, also for the recommended helper; an obsolete lemonade_name is ignored.
func TestNameIsID(t *testing.T) {
	sys.StatePath = filepath.Join(t.TempDir(), "state.json")
	if n := name(config.Model{ID: "x", LemonadeName: "Small-Helper", Helper: true}); n != "x" {
		t.Fatalf("name %s", n)
	}
	m := config.Model{ID: "pub-x", Source: "pub/r:Q4"}
	sys.StateSet("lemonade_name:pub-x", "Old-Name") // registered by an older version: apply renames it
	if lemonadeID(m) != "user.Old-Name" || routerName(m) != "user.Old-Name-Vision" {
		t.Fatalf("before apply: %s %s", lemonadeID(m), routerName(m))
	}
	sys.StateSet("lemonade_name:pub-x", "pub-x")
	if lemonadeID(m) != "user.pub-x" {
		t.Fatalf("after apply: %s", lemonadeID(m))
	}
}

// HELPER: Enter lists the roles, Enter on a role the models it can use ("this model itself" first, the recommended
// helper next); a choice is a pending change shown on the apply screen; h opens the keys page.
func TestMenuHelperField(t *testing.T) {
	m := testMenu(t, true)
	h := m.goTo(t, "unsloth-qwen35-4b-helper")
	h.Install = true
	r := m.goTo(t, "unsloth-qwen38-27b")
	r.Install = true
	m.col = colHelper
	if s := m.helpHelper(*r); !strings.Contains(s, "Recommended") || !strings.Contains(s, "unsloth-qwen35-4b-helper") || !strings.Contains(s, "waits behind your own requests") {
		t.Fatalf("HELPER help:\n%s", s)
	}
	m.Update(key("enter"))
	if m.md != mdAct || len(m.acts) != 5 || !strings.Contains(m.acts[0].label, "this model itself") || !strings.HasPrefix(m.acts[1].label, "Agent helper") {
		t.Fatalf("roles: md %v acts %+v", m.md, m.acts)
	}
	m.Update(key("enter")) // main helper
	if m.helperRole != roleMain || !strings.Contains(m.acts[0].label, "this model itself") || !strings.Contains(m.acts[1].label, "unsloth-qwen35-4b-helper (recommended)") {
		t.Fatalf("main helper list: %+v", m.acts)
	}
	m.Update(key("down"))
	m.Update(key("enter"))
	if r.Helpers == nil || r.Helpers.Main != "unsloth-qwen35-4b-helper" || m.md != mdNone || !m.pending() {
		t.Fatalf("chosen: %+v md %v msg %q", r.Helpers, m.md, m.msg)
	}
	if m.helperCell(*r) != "✓" {
		t.Fatalf("cell %q", m.helperCell(*r))
	}
	m.Update(key("a"))
	if s := screen(m); !strings.Contains(s, "Helpers of unsloth-qwen38-27b: main helper unsloth-qwen35-4b-helper") {
		t.Fatalf("apply screen:\n%s", s)
	}
	m.Update(key("esc"))
	// back to the default: this model itself (nothing written)
	m.goTo(t, "unsloth-qwen38-27b")
	m.col = colHelper
	m.Update(key("enter"))
	m.Update(key("enter"))
	m.Update(key("enter"))
	if r.Helpers != nil {
		t.Fatalf("this model itself is the default: %+v", r.Helpers)
	}
	m.goTo(t, "lemonade-kokoro-v1")
	m.col = colHelper
	m.Update(key("enter"))
	if m.md == mdAct || !strings.Contains(m.msg, "only chat models") {
		t.Fatalf("speech model: md %v %q", m.md, m.msg)
	}
	m.Update(key("h"))
	if m.md != mdKeys {
		t.Fatal("h opens the keys page")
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
	if r := m.row("unsloth-qwen4-35b-a3b-ud-q8_k_xl"); r.Rank != "1" || r.Eval == nil || len(r.Eval.PlanBonus) == 0 {
		t.Fatalf("unsloth-qwen4-35b-a3b-ud-q8_k_xl: rank %q eval %+v", r.Rank, r.Eval)
	}
	if r := m.row("unsloth-qwen4-35b"); r.Rank != "2" || r.Bench == nil {
		t.Fatalf("unsloth-qwen4-35b: rank %q bench %+v", r.Rank, r.Bench)
	}
}

// e lists the installed chat models, ticks the unranked ones and shows the time.
func TestMenuEvalScreen(t *testing.T) {
	m := testMenu(t, true)
	noResults(m)
	sys.StateSet("model_disk:unsloth-qwen38-27b", "system")
	sys.StateSet("model_disk:unsloth-gpt-oss-20b", "system")
	for i := range m.rows {
		if m.rows[i].ID == "unsloth-gpt-oss-20b" {
			m.rows[i].Eval = &config.EvalResult{Date: "2026-12-07", Score: 40, Minutes: 60}
			m.rows[i].SpeedTPS = 60
		}
		if m.rows[i].ID == "unsloth-qwen38-27b" {
			m.rows[i].SpeedTPS = 12
		}
	}
	config.RankByEval(m.rows)
	m.Update(key("e"))
	if m.md != mdEval || len(m.evalIDs) != 2 || m.evalIDs[0] != "unsloth-qwen38-27b" || !m.evalSel["unsloth-qwen38-27b"] || m.evalSel["unsloth-gpt-oss-20b"] {
		t.Fatalf("eval screen: md %v ids %v sel %v msg %q", m.md, m.evalIDs, m.evalSel, m.msg)
	}
	s := screen(m)
	for _, want := range []string{"unsloth-qwen38-27b", "~5 h 00 min", "not ranked", "rank 1, score 40.0 (2026-12-07)", "1 model(s), about 5 h 00 min"} {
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

// The help pane of the RANK column shows each test's result, points and minutes.
func TestRankHelpDetail(t *testing.T) {
	m := testMenu(t, true)
	noResults(m)
	r := m.goTo(t, "unsloth-qwen38-27b")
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
	sys.StateSet("model_disk:unsloth-qwen38-27b", "system")
	sys.StateSet("model_disk:unsloth-gpt-oss-20b", "system")
	for i := range m.rows {
		if m.rows[i].ID == "unsloth-gpt-oss-20b" {
			m.rows[i].Perplexity = &config.PerplexityResult{Date: "2026-12-07", HellaSwag: 58.2, WinoGrande: 68.8, Minutes: 4}
		}
	}
	m.Update(key("p"))
	if m.md != mdEval || m.job != jobPPL || !m.evalSel["unsloth-qwen38-27b"] || m.evalSel["unsloth-gpt-oss-20b"] {
		t.Fatalf("perplexity screen: md %v job %v sel %v msg %q", m.md, m.job, m.evalSel, m.msg)
	}
	title, text := m.help()
	s := ansi.Strip(text)
	for _, want := range []string{"llama-perplexity", "NOT in the score", "1. unsloth-gpt-oss-20b", "HellaSwag  58.2"} {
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

// A failed perplexity run shows "failed" in the PPL cell, its reason in the PPL help, and takes no place in the order.
func TestMenuPerplexityFailed(t *testing.T) {
	m := testMenu(t, true)
	noResults(m)
	note := "hellaswag: src/models/qwen4exp.cpp:1455: GGML_ASSERT(...) failed\nwinogrande: exit status 1"
	for i := range m.rows {
		switch m.rows[i].ID {
		case "unsloth-qwen4-35b":
			m.rows[i].Perplexity = &config.PerplexityResult{Date: "2026-12-12", Minutes: 1, Notes: note}
		case "unsloth-gpt-oss-20b":
			m.rows[i].Perplexity = &config.PerplexityResult{Date: "2026-12-07", HellaSwag: 58.2, WinoGrande: 68.8, Minutes: 4}
		}
	}
	r := m.row("unsloth-qwen4-35b")
	if got := pplText(r); got != "failed" {
		t.Fatalf("PPL cell %q", got)
	}
	s := ansi.Strip(m.helpPPL(r))
	for _, want := range []string{"HellaSwag  failed", "WinoGrande failed", "Why there is no score", "qwen4exp.cpp:1455", "winogrande: exit status 1"} {
		if !strings.Contains(s, want) {
			t.Fatalf("PPL help missing %q:\n%s", want, s)
		}
	}
	if place, of := pplPlace(m.rows, "unsloth-qwen4-35b"); place != 0 || of != 1 {
		t.Fatalf("failed run placed %d of %d", place, of)
	}
}

// Space on INST cycles [ ] -> [x] install -> [D] default -> [ ] remove; the old default loses its mark; apply shows it.
func TestMenuInstCycle(t *testing.T) {
	m := testMenu(t, true)
	old := m.goTo(t, "unsloth-flashnext-q4kxl")
	if !old.Default {
		t.Fatal("the template's default is unsloth-flashnext-q4kxl")
	}
	r := m.goTo(t, "unsloth-qwen4-35b-a3b-ud-q8_k_xl")
	m.Update(key(" "))
	if !r.Install || r.Default {
		t.Fatalf("first press installs: install %v default %v", r.Install, r.Default)
	}
	m.Update(key(" "))
	if !r.Default || old.Default || !m.pending() {
		t.Fatalf("second press makes it the default: new %v, old %v; msg %q", r.Default, old.Default, m.msg)
	}
	if s := screen(m); !strings.Contains(s, "[D]") {
		t.Fatalf("[D] missing:\n%s", s)
	}
	m.Update(key("a"))
	if s := screen(m); !strings.Contains(s, "Default model: unsloth-flashnext-q4kxl → unsloth-qwen4-35b-a3b-ud-q8_k_xl") {
		t.Fatalf("apply screen:\n%s", s)
	}
	m.Update(key("esc"))
	m.goTo(t, "unsloth-qwen4-35b-a3b-ud-q8_k_xl")
	m.Update(key(" "))
	if r.Install || r.Default {
		t.Fatalf("third press removes it: install %v default %v", r.Install, r.Default)
	}
	k := m.goTo(t, "lemonade-kokoro-v1") // not a chat model: [ ] -> [x] -> [ ]
	was := k.Install
	m.Update(key(" "))
	m.Update(key(" "))
	if k.Default || k.Install != was {
		t.Fatalf("speech model: install %v (was %v) default %v", k.Install, was, k.Default)
	}
}

// The footer shows the keys of the screen in use, 7 per row; h explains them; ? scrolls the help panel.
func TestMenuKeysAndHelpScroll(t *testing.T) {
	m := testMenu(t, false)
	m.goTo(t, "unsloth-qwen38-27b")
	s := screen(m)
	if !strings.Contains(s, "h keys") || !strings.Contains(s, "? scroll help") || strings.Contains(s, "m default") {
		t.Fatalf("footer:\n%s", s)
	}
	sys.StateSet("model_disk:unsloth-qwen38-27b", "system")
	m.Update(key("e"))
	lines := strings.Split(screen(m), "\n")
	if f := strings.Join(lines[len(lines)-4:], "\n"); m.md != mdEval || strings.Contains(f, "d disk") || !strings.Contains(f, "space tick") {
		t.Fatalf("eval screen footer (md %v):\n%s", m.md, f)
	}
	m.Update(key("esc"))
	m.Update(key("h"))
	if m.md != mdKeys || !strings.Contains(screen(m), "[ ] → [x] install → [D]") {
		t.Fatalf("keys page:\n%s", screen(m))
	}
	m.Update(key("esc"))
	if m.md != mdNone {
		t.Fatal("Esc leaves the keys page")
	}
	m.Update(tea.WindowSizeMsg{Width: 150, Height: 24}) // the help does not fit
	m.col = colRank
	if s := screen(m); !strings.Contains(s, "? scrolls the help") {
		t.Fatalf("no scroll hint:\n%s", s)
	}
	m.Update(key("?"))
	m.Update(key("down"))
	if !m.helpFocus || m.helpTop != 1 {
		t.Fatalf("focus %v top %d", m.helpFocus, m.helpTop)
	}
	m.Update(key("esc"))
	if m.helpFocus {
		t.Fatal("Esc leaves the help panel")
	}
	// up at the top of the list reaches the reserve
	m.cur = 0
	m.Update(key("up"))
	if m.focus != focReserve {
		t.Fatalf("focus %d", m.focus)
	}
	m.Update(key("down"))
	if m.focus != focList || m.cur != 0 {
		t.Fatalf("down from the reserve: focus %d cur %d", m.focus, m.cur)
	}
}

// The unit after lemond start loads the default model unpinned (state default_model).
func TestSetDefaultState(t *testing.T) {
	e := menuEnv(t, false)
	list := []config.Model{{ID: "a", Type: "chat", LemonadeName: "A", Default: true}, {ID: "h", Type: "chat", Helper: true}}
	sys.SetMode(true, true) // dry run: nothing is written
	setDefaultModel(e, list)
	sys.SetMode(false, true)
	if d, ok := defaultOf(list); !ok || lemonadeID(d) != "user.a" {
		t.Fatalf("default %v %v", d, ok)
	}
}
