package models

import (
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/hw"
	"llm-provisioner/internal/sys"
)

func key(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "left":
		return tea.KeyMsg{Type: tea.KeyLeft}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
	case "backspace":
		return tea.KeyMsg{Type: tea.KeyBackspace}
	case " ":
		return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func typeKeys(m *menu, s string) {
	for _, r := range s {
		m.Update(key(string(r)))
	}
}

func menuEnv(t *testing.T, data bool) *env.Env {
	sys.StatePath = filepath.Join(t.TempDir(), "state.json")
	o := config.Defaults()
	o.DataMount = t.TempDir()
	if data {
		o.DataDisk = "/dev/test"
	}
	config.LoadCatalog(o)
	h := hw.New(o)
	h.GTT = 120
	return &env.Env{O: o, HW: h}
}

// testMenu has 1000 GB free on the system disk (and 500 on the second one with data), no reserve.
func testMenu(t *testing.T, data bool) *menu {
	m := newMenu(menuEnv(t, data))
	m.raw, m.total, m.reserve = map[string]int{"system": 1000}, map[string]int{"system": 2000}, 0
	m.e.O.ReserveGB = 0
	if data {
		m.raw["data"], m.total["data"] = 500, 2000
	}
	m.Update(tea.WindowSizeMsg{Width: 150, Height: 46})
	return m
}

// goTo puts the cursor on a model (opening its family).
func (m *menu) goTo(t *testing.T, id string) *config.Model {
	for i, r := range m.rows {
		if r.ID == id {
			m.fold[famKey(typeOf(r), famOf(r))] = false
			m.rebuild()
			for j, it := range m.items {
				if it.kind == itModel && it.row == i {
					m.cur, m.focus = j, focList
					return &m.rows[i]
				}
			}
		}
	}
	t.Fatalf("model %s not in the list", id)
	return nil
}

func screen(m *menu) string { return ansi.Strip(m.View()) }

func TestMenuToggleDiskContextApply(t *testing.T) {
	m := testMenu(t, true)
	r := m.goTo(t, "unsloth-flashnext-iq4xs")
	before := m.left()["system"]
	m.Update(key(" "))
	if !r.Install || m.left()["system"] != before-r.SizeGB {
		t.Fatalf("toggle: install %v, left %d", r.Install, m.left()["system"])
	}
	m.Update(key("d"))
	if r.Disk != "data" || m.left()["system"] != before {
		t.Fatalf("disk: %q, system left %d", r.Disk, m.left()["system"])
	}
	// context: the chooser, then a typed number
	m.Update(key("c"))
	if m.md != mdCtx || !strings.Contains(screen(m), "recommended") {
		t.Fatalf("chooser not shown:\n%s", screen(m))
	}
	typeKeys(m, "131072")
	m.Update(key("enter"))
	if r.ContextSize != 131072 || m.md != mdNone {
		t.Fatalf("context %d md %d (%s)", r.ContextSize, m.md, m.msg)
	}
	v := screen(m)
	for _, want := range []string{"unsloth-flashnext-iq4xs", "System disk", "Second disk", "Reserve", "[ Apply ]", "Pending:", "+4 download 339 GB"} {
		if !strings.Contains(v, want) {
			t.Errorf("screen misses %q:\n%s", want, v)
		}
	}
	m.Update(key("a"))
	if s := screen(m); !strings.Contains(s, "Download") || !strings.Contains(s, "unsloth-flashnext-iq4xs (94 GB) on the data disk") {
		t.Fatalf("summary:\n%s", s)
	}
	m.Update(key("y"))
	if m.action != "apply" {
		t.Fatal("apply not chosen")
	}
}

func TestMenuRefusesWhenFull(t *testing.T) {
	m := testMenu(t, false)
	m.raw["system"] = 10
	r := m.goTo(t, "unsloth-flashnext-iq4xs")
	m.Update(key(" "))
	if r.Install || !strings.Contains(m.msg, "not enough space") {
		t.Fatalf("install %v msg %q", r.Install, m.msg)
	}
	m.Update(key("d"))
	if !strings.Contains(m.msg, "no second disk") {
		t.Fatalf("msg %q", m.msg)
	}
	m.Update(key("q"))
	if m.action != "" || m.md == mdQuit {
		t.Fatal("quit without changes should leave at once")
	}
}

// A model the apply step would skip cannot be selected.
func TestMenuRefusesWhatApplyWouldSkip(t *testing.T) {
	m := testMenu(t, false)
	r := m.goTo(t, "unsloth-flashnext-iq4xs")
	r.RAMGiB = m.e.HW.GTT + 100
	m.Update(key(" "))
	if r.Install || !strings.Contains(m.msg, "GPU memory") {
		t.Fatalf("too big: install %v msg %q", r.Install, m.msg)
	}
	r.RAMGiB, r.NeedsDGPU, r.KVGiBPer100k = 10, true, 0
	m.Update(key(" "))
	if r.Install || !strings.Contains(m.msg, "external GPU") {
		t.Fatalf("needs dgpu: install %v msg %q", r.Install, m.msg)
	}
	r.NeedsDGPU, r.Disk = false, "data"
	m.Update(key(" "))
	if r.Install || !strings.Contains(m.msg, "second disk") {
		t.Fatalf("no second disk: install %v msg %q", r.Install, m.msg)
	}
}

// The cursor moves between fields; the help panel follows the focused field.
func TestMenuFieldsAndHelp(t *testing.T) {
	m := testMenu(t, false)
	m.goTo(t, "unsloth-glm53-flash")
	want := map[colID]string{colInst: "Install:", colModel: "Family:", colBackend: "what runs the model", colSlots: "full context", colDisk: "Disk:", colSize: "Size:", colRAM: "KV cache",
		colSpeed: "measures over the API", colCtx: "iGPU maximum", colSamp: "SAMPLING", colRank: "llm-provision eval", colPPL: "llama-perplexity"}
	for c := colInst; c < nCols; c++ {
		if m.col != c {
			t.Fatalf("column %d, want %d", m.col, c)
		}
		title, text := m.help()
		if !strings.Contains(title, colNames[c]) || !strings.Contains(ansi.Strip(text), want[c]) {
			t.Errorf("%s: title %q text:\n%s", colNames[c], title, ansi.Strip(text))
		}
		m.Update(key("right"))
	}
	// Tab goes on to the buttons, then the reserve, then back to the first field
	for _, f := range []int{focApply, focUpdate, focQuit, focReserve} {
		m.Update(key("tab"))
		if m.focus != f {
			t.Fatalf("tab: focus %d, want %d", m.focus, f)
		}
	}
	m.Update(key("tab"))
	if m.focus != focList || m.col != colInst {
		t.Fatalf("tab around: focus %d col %d", m.focus, m.col)
	}
	// Enter on an information-only field explains instead of changing anything
	m.col = colSize
	m.Update(key("enter"))
	if !strings.Contains(m.msg, "information only") {
		t.Errorf("msg %q", m.msg)
	}
	// the side panel is beside the list on a wide terminal, below it on a narrow one
	if !strings.Contains(screen(m), "┬─ Help:") {
		t.Error("no side panel at 150 columns")
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	if s := screen(m); strings.Contains(s, "┬─ Help:") || !strings.Contains(s, "├─ Help:") {
		t.Errorf("narrow layout:\n%s", s)
	}
}

// Families fold; search and filter open every family with a match.
func TestMenuFoldSearchFilter(t *testing.T) {
	m := testMenu(t, false)
	ids := func() []string {
		var l []string
		for _, it := range m.items {
			if it.kind == itModel {
				l = append(l, m.rows[it.row].ID)
			}
		}
		return l
	}
	// at start only the families with a chosen model are open (Qwen)
	for _, id := range ids() {
		if !strings.HasPrefix(id, "unsloth-flashnext") && !strings.HasPrefix(id, "unsloth-qwen") && !strings.HasPrefix(id, "huihui-ai-abl-") && !strings.HasPrefix(id, "lemonade-qwen") {
			t.Fatalf("model %s of a folded family is shown", id)
		}
	}
	m.Update(key("z")) // fold all
	if len(ids()) != 0 {
		t.Fatalf("fold all left %v", ids())
	}
	m.Update(key("z")) // open all
	if len(ids()) != len(m.rows) {
		t.Fatalf("open all: %d of %d", len(ids()), len(m.rows))
	}
	// search
	m.Update(key("/"))
	typeKeys(m, "deepseek")
	m.Update(key("enter"))
	got := ids()
	if len(got) != 9 { // 5 GGUF builds, 4 DS4 engine models
		t.Fatalf("search deepseek: %v", got)
	}
	if it := m.items[m.cur]; it.kind != itModel {
		t.Error("cursor not on the first match")
	}
	m.Update(key("/"))
	m.Update(key("esc"))
	if len(ids()) != len(m.rows) {
		t.Fatal("esc did not clear the search")
	}
	// filter: installed only
	m.Update(key("f"))
	m.Update(key(" ")) // show: all -> installed
	m.Update(key("esc"))
	if got := ids(); len(got) != 3 { // the three defaults (the helper is not ticked by default)
		t.Fatalf("installed only: %v", got)
	}
	// filter: family DeepSeek only
	m.flt = defaultFilter()
	toggle(m.flt.fams, m.famList(), "DeepSeek") // all ticked but DeepSeek
	m.rebuild()
	for _, id := range ids() {
		if strings.HasPrefix(id, "ds") {
			t.Fatalf("DeepSeek shown after unticking it: %s", id)
		}
	}
	// sort by size inside a format group of a family
	m.flt = defaultFilter()
	m.sortBy = 2
	m.rebuild()
	prev := -1
	for _, it := range m.items {
		if it.kind == itFamily || it.kind == itFormat {
			prev = -1
		}
		if it.kind == itModel {
			if m.rows[it.row].SizeGB < prev {
				t.Fatalf("not sorted by size: %v", ids())
			}
			prev = m.rows[it.row].SizeGB
		}
	}
}

// The reserve is edited in the menu and counted at once; quitting with changes asks first.
func TestMenuReserveAndQuit(t *testing.T) {
	m := testMenu(t, false)
	before := m.left()["system"]
	m.Update(key("r"))
	m.input.SetValue("50")
	m.Update(key("enter"))
	if m.reserve != 50 || m.left()["system"] != before-50 {
		t.Fatalf("reserve %d left %d", m.reserve, m.left()["system"])
	}
	m.Update(key("q"))
	if m.md != mdQuit {
		t.Fatal("quit with a changed reserve did not ask")
	}
	m.Update(key("esc"))
	m.Update(key("q"))
	m.Update(key("d"))
	if m.action != "" {
		t.Fatal("discard chose an action")
	}
}

// u opens the Update menu: the installed models with changed files are ticked; Enter there runs the update.
func TestMenuUpdateScreen(t *testing.T) {
	m := testMenu(t, false)
	m.Update(key("u"))
	if m.md != mdUpdate || m.hub.screen != uHome {
		t.Fatalf("md %d", m.md)
	}
	npu := config.Model{ID: "npu", Pull: "x-FLM", Recipe: "flm"}
	m.Update(hubChangedMsg{changed: []Changed{{Model: m.rows[0], Files: 2, Of: 4, GB: 50}, {Model: m.rows[2], Unknown: true}, {Model: npu, Note: "not checked"}}})
	if m.updSel[2] {
		t.Fatal("the NPU model (not checked) must not be ticked: Enter would download it again")
	}
	if !strings.Contains(screen(m), "1 with newer files") {
		t.Fatalf("home:\n%s", screen(m))
	}
	m.Update(key("enter"))
	if m.hub.screen != uChanged || !m.updSel[0] || m.updSel[1] {
		t.Fatalf("screen %d sel %v", m.hub.screen, m.updSel)
	}
	s := screen(m)
	for _, want := range []string{"2 of 4 files changed", "cannot check"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q:\n%s", want, s)
		}
	}
	m.Update(key("down"))
	m.Update(key(" ")) // the unknown one cannot be ticked
	if m.updSel[1] {
		t.Error("unknown model ticked")
	}
	m.Update(key("enter"))
	if m.action != "update" {
		t.Fatal("update not started")
	}
}

// Families (and types) with the most installed and chosen models come first; the order is fixed while choosing.
func TestMenuGroupOrder(t *testing.T) {
	m := testMenu(t, false)
	m.Update(key("z"))
	m.Update(key("z")) // all open
	var fams []string
	for _, it := range m.items {
		if it.kind == itFamily {
			fams = append(fams, it.fam)
		}
	}
	if len(fams) < 2 || fams[0] != "Qwen" || fams[1] != "DeepSeek" { // Qwen has the 3 defaults, the rest by name
		t.Fatalf("order %v", fams)
	}
	// choose two DeepSeek models and a GLM: the order changes only when the menu is weighed again
	for i := range m.rows {
		if strings.HasPrefix(m.rows[i].ID, "unsloth-dsv4") || m.rows[i].ID == "ista-daslab-dsv41-coder" {
			m.rows[i].Install = true
		}
	}
	m.rebuild()
	if m.items[1].fam != "Qwen" {
		t.Fatal("the order moved while choosing")
	}
	m.weigh()
	m.rebuild()
	if m.items[1].fam != "DeepSeek" {
		t.Fatalf("after weighing: %s first", m.items[1].fam)
	}
	// a type with chosen models comes before an empty one
	m.rows = append(m.rows, config.Model{ID: "voice", Type: "tts", Family: "Kokoro", Install: true, SizeGB: 1, RAMGiB: 1})
	m.weigh()
	m.rebuild()
	if m.items[0].typ != "chat" {
		t.Fatalf("chat (3 + 3 chosen) should stay first, got %s", m.items[0].typ)
	}
	m.weight["t:tts"] = 100
	m.rebuild()
	if m.items[0].typ != "tts" {
		t.Fatalf("the type with more models should come first, got %s", m.items[0].typ)
	}
}

// Under each family the models are grouped by how they run (llama.cpp, vLLM, ...); the groups fold.
func TestMenuFormatGroups(t *testing.T) {
	m := testMenu(t, false)
	for k := range m.fold {
		m.fold[k] = false
	}
	m.rebuild()
	var groups []string
	for _, it := range m.items {
		if it.kind == itFormat && it.fam == "Qwen" {
			groups = append(groups, it.format)
		}
	}
	if strings.Join(groups, ",") != "gguf,vllm,engine" {
		t.Fatalf("Qwen groups %v", groups)
	}
	if !strings.Contains(screen(m), "▼ vLLM (2)") {
		t.Fatalf("screen:\n%s", screen(m))
	}
	for i, it := range m.items {
		if it.kind == itFormat && it.fam == "Qwen" && it.format == "vllm" {
			m.cur = i
		}
	}
	m.Update(key("enter"))
	for _, it := range m.items {
		if it.kind == itModel && it.fam == "Qwen" && it.format == "vllm" {
			t.Fatal("the vLLM group did not fold")
		}
	}
}

// abliterated builds are marked by their name, also when the id carries the publisher (huihui-ai-abl-...)
func TestIsAblWithPublisher(t *testing.T) {
	if !isAbl(config.Model{ID: "huihui-ai-abl-x", LemonadeName: "X"}) || !isAbl(config.Model{ID: "abl-x", LemonadeName: "X"}) {
		t.Fatal("abl- id not marked")
	}
	if isAbl(config.Model{ID: "unsloth-table-x", LemonadeName: "X"}) {
		t.Fatal("a name with abl inside a word is not abliterated")
	}
}

func TestRefusalKind(t *testing.T) {
	for id, want := range map[string]string{
		"huihui-ai-abl-x": "abl", "abl-x": "abl", "x-abliterated-q4": "abl", "dreamfast-qwen3-4b-heretic": "abl",
		"atomicchat-qwen4-35b-a3b-uncensored-q4_k_m": "unc", "x-decensored": "unc", "unsloth-table-x": "",
	} {
		if got := refusalKind(config.Model{ID: id, LemonadeName: "X"}); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}
