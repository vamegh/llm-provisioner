package models

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestHubModelFromJSON(t *testing.T) {
	var j hubJSON
	_ = json.Unmarshal([]byte(`{"id":"org/X-GGUF","author":"org","downloads":5,"lastModified":"2026-12-01T00:00:00Z","pipeline_tag":"text-generation",
		"gguf":{"total":30e9,"architecture":"qwen4","context_length":262144},"cardData":{"base_model":["org/X"],"license":["mit","other"]}}`), &j)
	m := j.model()
	if m.Author != "org" || m.Updated != "2026-12-01" || m.Arch != "qwen4" || m.License != "mit, other" || accountOf(m.Base[0]) != "org" {
		t.Fatalf("%+v", m)
	}
	e := menuEnv(t, false)
	if !runnable(e, "gguf", &m) || m.SizeGB < 16 || m.SizeGB > 17 {
		t.Fatalf("30B GGUF on 120 GiB: runnable, about 17 GB: %+v", m)
	}
	big := hubModel{ID: "o/Big-GGUF", Params: 400e9, Pipeline: "text-generation"}
	if runnable(e, "gguf", &big) {
		t.Fatal("a 400B model does not fit")
	}
	noIndex := hubModel{ID: "o/kokoro-y", Files: []string{"kokoro-v1.0.onnx", "voices-v1.0.bin"}}
	if runnable(e, "tts", &noIndex) {
		t.Fatal("a Kokoro repo without index.json does not load in Lemonade")
	}
	tts := hubModel{ID: "o/kokoro-x", Files: []string{"index.json", "kokoro-v1.0.onnx", "voices-v1.0.bin"}}
	stt := hubModel{ID: "o/whisper", Files: []string{"README.md", "ggml-base.bin", "x/ggml-tiny.bin"}}
	if !runnable(e, "tts", &tts) || !runnable(e, "stt", &stt) || len(stt.Files) != 2 {
		t.Fatalf("speech: %+v %+v", tts, stt)
	}
}

// The makers' own repos come first, then the most downloaded.
func TestSortHub(t *testing.T) {
	l := []hubModel{{ID: "a", Downloads: 10, Created: "2026-12-01"}, {ID: "b", Downloads: 5, Official: true}, {ID: "c", Downloads: 20, Created: "2026-01-01"}}
	sortHub(l)
	if l[0].ID != "b" || l[1].ID != "c" {
		t.Fatalf("%v", l)
	}
	sortHubBy(l, true) // newest first (the makers' repos still first)
	if l[0].ID != "b" || l[1].ID != "a" {
		t.Fatalf("newest: %v", l)
	}
}

func TestReadmeSummary(t *testing.T) {
	s := readmeSummary("---\nlicense: mit\n---\n# Title\n\n![img](x.png)\nA [model](http://x) <b>for</b> chat.\n\n```\ncode\n```\n| a | b |\n", 100)
	if s != "Title\n\nA model for chat." {
		t.Fatalf("%q", s)
	}
}

// The Update menu: a kind's list (canned), the builds screen, ticking a build, adding it when the menu is left,
// sorting by a field, the safe list.
func TestMenuHubFlow(t *testing.T) {
	m := testMenu(t, false)
	m.e.O.ConfigFile = filepath.Join(t.TempDir(), "config.yaml")
	m.e.O.PublisherSafeList = false
	m.Update(key("u"))
	h := m.hub
	lk := m.hubListKey("vllm", "", false)
	h.lists[lk] = []hubModel{{ID: "Qwen/Qwen9-8B", Author: "Qwen", Official: true, Downloads: 900, SizeGB: 16, Updated: "2026-01-01", Pipeline: "text-generation"},
		{ID: "bob/Fine-8B", Author: "bob", Downloads: 100, SizeGB: 8, Updated: "2026-12-01", Base: []string{"Qwen/Qwen9-8B"}}}
	h.homeCur = 2 // vLLM
	m.Update(key("enter"))
	if h.screen != uList || len(m.view()) != 2 {
		t.Fatalf("screen %d list %d", h.screen, len(m.view()))
	}
	if s := screen(m); !strings.Contains(s, "Qwen/Qwen9-8B") || !strings.Contains(s, "★") || !strings.Contains(s, "[ ]") {
		t.Fatalf("list:\n%s", s)
	}
	// sort by SIZE: smallest first on the second Enter, back to the default on the third
	h.col = ucSize
	m.Update(key("enter"))
	if v := m.view(); v[0].ID != "Qwen/Qwen9-8B" {
		t.Fatalf("largest first: %v", v[0].ID)
	}
	m.Update(key("enter"))
	if v := m.view(); v[0].ID != "bob/Fine-8B" {
		t.Fatalf("smallest first: %v", v[0].ID)
	}
	m.Update(key("enter"))
	if h.sortCol != 0 {
		t.Fatal("not back to the default order")
	}
	// search
	h.search = "fine"
	if v := m.view(); len(v) != 1 || v[0].ID != "bob/Fine-8B" {
		t.Fatalf("search: %v", v)
	}
	h.search = ""
	// the builds screen (canned): Enter ticks the build, the row shows [x], leaving the menu adds it
	h.col, h.cur = ucCheck, 0
	m.Update(hubDetailMsg{gen: h.gen, d: &hubDetail{Model: m.view()[0], Builds: []hubBuild{{Name: "Qwen9-8B", SizeGB: 16, Default: true}}, Summary: "A chat model."}})
	if h.screen != uDetail || !strings.Contains(screen(m), "A chat model.") {
		t.Fatalf("detail:\n%s", screen(m))
	}
	n := len(m.rows)
	h.detail.Builds = append(h.detail.Builds, hubBuild{Name: "Qwen9-8B-AWQ", SizeGB: 6})
	m.Update(key("enter")) // tick the first build
	m.Update(key("down"))
	m.Update(key("enter")) // and the second
	if tk := m.ticked("Qwen/Qwen9-8B"); len(tk) != 2 || len(m.rows) != n {
		t.Fatalf("ticked %v, rows %d (nothing added yet)", tk, len(m.rows))
	}
	if _, help := m.help(); !strings.Contains(help, "Ticked builds: Qwen9-8B, Qwen9-8B-AWQ") {
		t.Fatalf("help:\n%s", help)
	}
	m.Update(key("esc"))
	if s := screen(m); !strings.Contains(s, "[x]") {
		t.Fatalf("no [x]:\n%s", s)
	}
	m.Update(key("esc")) // to the Update menu
	m.Update(key("esc")) // leave it: the ticked build is added
	if m.md != mdNone || len(m.rows) != n+2 {
		t.Fatalf("md %v rows %d msg %q", m.md, len(m.rows), m.msg)
	}
	r := m.rows[n]
	if r.Recipe != "vllm" || r.PullRepo != "Qwen/Qwen9-8B" || r.Install {
		t.Fatalf("added %+v", r)
	}
	// the safe list keeps unticked publishers and has an empty line to add one
	m.Update(key("u"))
	h.homeCur = len(m.homeItems()) - 1
	m.Update(key("enter"))
	rows := m.pubRows()
	if !h.safe || rows[len(rows)-1].Name != "" {
		t.Fatalf("safe list rows %v", rows)
	}
	h.pcur = 0
	first := rows[0].Name
	m.Update(key(" "))
	if safePublisher(m.e, first) || len(m.pubRows()) != len(rows) {
		t.Fatalf("unticked %s: still listed %d of %d", first, len(m.pubRows()), len(rows))
	}
	h.pcur = len(m.pubRows()) - 1 // the empty line
	m.Update(key("enter"))
	if m.md != mdInput || m.inputFor != "publisher" {
		t.Fatalf("md %v input %q", m.md, m.inputFor)
	}
	m.input.SetValue("bob")
	m.Update(key("enter"))
	if !safePublisher(m.e, "bob") || m.pubRows()[len(m.pubRows())-1].Name != "" {
		t.Fatal("bob not added, or no new empty line")
	}
}

// The official mark: Hugging Face's own accounts, or the maker of the original model.
func TestOfficialAccounts(t *testing.T) {
	if !isOfficial(hubModel{ID: "ggml-org/X-GGUF", Author: "ggml-org", Base: []string{"Qwen/X"}}) {
		t.Fatal("ggml-org is official")
	}
	var l = []hubModel{{ID: "unsloth/X-GGUF", Author: "unsloth", Base: []string{"Qwen/X"}}}
	markOfficial(l) // built from another account's model: not official, nothing read
	if l[0].Official {
		t.Fatal("a quantization by another account is not official")
	}
}
