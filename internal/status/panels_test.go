package status

import (
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// ---- Lemonade catalogue and launch arguments ------------------------------------------------------------------

func TestCatalog(t *testing.T) {
	b := `{"data":[
	 {"id":"Qwen3.5-4B-MTP-GGUF","recipe":"llamacpp","labels":["chat","vision","mtp"],"downloaded":true},
	 {"id":"kokoro-v1","recipe":"kokoro","labels":["tts"],"downloaded":true},
	 {"id":"ggml-org-qwen4-35b-a3b-q8_0","recipe":"llamacpp","labels":["chat","custom"],"downloaded":true},
	 {"id":"not-downloaded","recipe":"llamacpp","labels":["chat"],"downloaded":false},
	 {"id":"user.Default","recipe":"collection.router","labels":["chat"],"downloaded":true}]}`
	cat, err := parseCatalog([]byte(b))
	if err != nil || len(cat) != 5 {
		t.Fatalf("%v %+v", err, cat)
	}
	ms := []modelView{{loaded: loaded{Name: "ggml-org-qwen4-35b-a3b-q8_0"}}}
	if un := unloadedChat(cat, ms); len(un) != 1 || un[0] != "Qwen3.5-4B-MTP-GGUF" {
		t.Errorf("unloaded = %v (only downloaded chat models that are no routers and not loaded)", un)
	}
	if !hasLabel(cat, "user.Qwen3.5-4B-MTP-GGUF", "mtp") || hasLabel(cat, "ggml-org-qwen4-35b-a3b-q8_0", "mtp") || hasLabel(cat, "x", "mtp") {
		t.Error("hasLabel")
	}
}

func TestLaunchArgs(t *testing.T) {
	l := loaded{Launch: []string{"llama-server", "-m", "/m/Q-00001-of-00003.gguf", "--mmproj", "/m/mmproj.gguf",
		"-md", "/m/draft.gguf", "--spec-type", "draft-mtp", "--spec-draft-n-max", "2", "-ctk", "q8_0"}}
	if l.specType("none") != "draft-mtp" {
		t.Errorf("specType = %q", l.specType(""))
	}
	if n, ok := l.draftMax(); !ok || n != 2 {
		t.Errorf("draftMax = %d %v", n, ok)
	}
	if k, v, set := l.cacheTypes(); k != "q8_0" || v != "f16" || !set {
		t.Errorf("cacheTypes = %q %q %v", k, v, set)
	}
	want := []string{"/m/Q-00001-of-00003.gguf", "/m/Q-00002-of-00003.gguf", "/m/Q-00003-of-00003.gguf", "/m/mmproj.gguf", "/m/draft.gguf"}
	if got := l.weightFiles(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("weightFiles = %v", got)
	}
	plain := loaded{Launch: []string{"llama-server", "--model", "/m/x.gguf"}}
	if plain.specType("") != "none" || plain.specType("ngram-mod") != "ngram-mod" {
		t.Errorf("specType default / props: %q %q", plain.specType(""), plain.specType("ngram-mod"))
	}
	if _, ok := plain.draftMax(); ok {
		t.Error("no --spec-draft-n-max: not set")
	}
	if k, v, set := plain.cacheTypes(); k != "f16" || v != "f16" || set {
		t.Errorf("default cache types: %q %q %v", k, v, set)
	}
	if (loaded{Launch: []string{"--spec-default"}}).specType("") != "default" {
		t.Error("--spec-default")
	}
	if got := plain.weightFiles(); len(got) != 1 || got[0] != "/m/x.gguf" {
		t.Errorf("weightFiles = %v", got)
	}
}

// ---- llama-server ---------------------------------------------------------------------------------------------

func TestSlotParamsAndProps(t *testing.T) {
	sl, err := parseSlots([]byte(`[{"id":0,"n_ctx":1048576,"speculative":true,"is_processing":true,"params":{"temperature":0.7,
	"top_k":20,"top_p":0.949999988079071,"min_p":0.05,"repeat_penalty":1.0,"max_tokens":128,"n_predict":128,"speculative.types":"draft-mtp"}}]`))
	if err != nil || len(sl) != 1 {
		t.Fatal(err)
	}
	p := sl[0].Params
	if p == nil || !sl[0].Speculative || p.TopK != 20 || p.MaxTokens != 128 || p.SpecTypes != "draft-mtp" {
		t.Fatalf("params: %+v", p)
	}
	if s := samplingStr(p); s != "temp 0.70  top_p 0.95  top_k 20  min_p 0.05  repeat 1.00  max 128" {
		t.Errorf("samplingStr = %q", s)
	}
	if s := samplingStr(&slotParams{MaxTokens: -1, NPredict: -1}); !strings.HasSuffix(s, "max none") {
		t.Errorf("no limit: %q", s)
	}
	pr, err := parseProps([]byte(`{"total_slots":2,"model_path":"/m/x.gguf","build_info":"b1-a48159c","chat_template":"{{ x }}",
	"modalities":{"vision":true,"audio":false},"default_generation_settings":{"n_ctx":1048576,"params":{"temperature":1.0,"speculative.types":"none"}}}`))
	if err != nil || pr.Slots != 2 || !pr.Modalities.Vision || pr.specTypes() != "none" || pr.Build != "b1-a48159c" {
		t.Errorf("props: %v %+v", err, pr)
	}
	var none *props
	if none.specTypes() != "" {
		t.Error("nil props")
	}
	m := modelView{loaded: loaded{Launch: []string{"--mmproj", "x"}}}
	if !m.vision() || (modelView{}).vision() || !(modelView{Props: pr}).vision() {
		t.Error("vision")
	}
}

func TestParsePerPos(t *testing.T) {
	m := parsePerPos(`# TYPE llamacpp:spec_decode_num_accepted_tokens_per_pos_total counter
llamacpp:spec_decode_num_accepted_tokens_per_pos_total{position="0"} 709856
llamacpp:spec_decode_num_accepted_tokens_per_pos_total{model="x",position="1"} 5.1e+05
llamacpp:spec_decode_num_accepted_tokens_per_pos_total{position="x"} 1
llamacpp:spec_decode_num_drafts_total 100
`)
	if len(m) != 2 || m[0] != 709856 || m[1] != 510000 {
		t.Errorf("perPos = %v", m)
	}
}

// ---- host -----------------------------------------------------------------------------------------------------

func TestHost(t *testing.T) {
	root := t.TempDir()
	write(t, root+"/sys/class/hwmon/hwmon0/name", "acpitz\n")
	write(t, root+"/sys/class/hwmon/hwmon0/temp1_input", "99000\n")
	write(t, root+"/sys/class/hwmon/hwmon4/name", "k10temp\n")
	write(t, root+"/sys/class/hwmon/hwmon4/temp1_input", "53250\n")
	write(t, root+"/proc/loadavg", "1.07 0.84 0.50 1/1184 1659861\n")
	write(t, root+"/proc/meminfo", "MemTotal:       130500396 kB\nMemFree:  1 kB\nMemAvailable:   50228676 kB\n")
	h := readHost(root+"/sys", root+"/proc")
	if !h.CPUTempC.ok || h.CPUTempC.v != 53.25 {
		t.Errorf("cpu temp = %+v (k10temp, not acpitz)", h.CPUTempC)
	}
	if h.Load[0].v != 1.07 || h.Load[2].v != 0.5 || !h.Load[1].ok {
		t.Errorf("load = %+v", h.Load)
	}
	if h.RAMTotal.v != 130500396*1024 || h.RAMAvail.v != 50228676*1024 {
		t.Errorf("ram = %+v %+v", h.RAMTotal, h.RAMAvail)
	}
	if e := readHost(t.TempDir(), t.TempDir()); e.CPUTempC.ok || e.Load[0].ok || e.RAMTotal.ok {
		t.Errorf("missing files must be n/a: %+v", e)
	}
}

func TestProcAge(t *testing.T) {
	root := t.TempDir()
	stat := func(comm string, ppid, start int) string {
		f := []string{"S", strconv.Itoa(ppid)}
		for i := 0; i < 17; i++ {
			f = append(f, "0")
		}
		f = append(f, strconv.Itoa(start), "0")
		return "123 (" + comm + ") " + strings.Join(f, " ") + "\n"
	}
	write(t, root+"/1656265/stat", stat("lemond", 1, 34119190))      // started at 341191.90 s
	write(t, root+"/1656300/stat", stat("lemond", 1656265, 3412000)) // a child: not the service
	write(t, root+"/77/stat", stat("my (odd) name", 1, 5))
	write(t, root+"/self/stat", stat("lemond", 1, 1)) // not a pid directory
	age := procAge(root, "lemond", some(341356.45))
	if !age.ok || math.Abs(age.v-164.55) > 0.01 {
		t.Errorf("age = %+v", age)
	}
	if c, p, st, ok := parseStat(stat("my (odd) name", 1, 5)); !ok || c != "my (odd) name" || p != 1 || st != 5 {
		t.Errorf("parseStat = %q %d %v %v", c, p, st, ok)
	}
	if procAge(root, "nothing", some(1)).ok || procAge(root, "lemond", num{}).ok {
		t.Error("no process / no uptime: n/a")
	}
}

func TestFilesSize(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "a"), "12345")
	write(t, filepath.Join(d, "b"), "123")
	if n, ok := filesSize([]string{d + "/a", d + "/b"}); !ok || n != 8 {
		t.Errorf("size = %v %v", n, ok)
	}
	if _, ok := filesSize([]string{d + "/a", d + "/missing"}); ok {
		t.Error("a missing file must make the size unknown")
	}
	if _, ok := filesSize(nil); ok {
		t.Error("no files: unknown")
	}
}

// ---- counters, throughput, speculative decoding ---------------------------------------------------------------

func TestCounters(t *testing.T) {
	c := &counters{last: map[string]float64{}, acc: map[string]float64{}}
	c.add(map[string]float64{"tok": 100, "sec": 2})
	c.add(map[string]float64{"tok": 160, "sec": 3})
	if c.acc["tok"] != 160 || c.acc["sec"] != 3 {
		t.Errorf("increase: %v", c.acc)
	}
	c.add(map[string]float64{"tok": 40, "sec": 1}) // a reset: counts from zero again
	if c.acc["tok"] != 200 || c.acc["sec"] != 4 {
		t.Errorf("after reset: %v", c.acc)
	}

	h := newHistory()
	m := modelView{loaded: loaded{Name: "m", PID: 7}, Metrics: map[string]float64{"prompt_tokens_total": 1000,
		"prompt_seconds_total": 2, "tokens_predicted_total": 50, "requests_processing": 1}, PerPos: map[int]float64{0: 9}}
	if h.totals(m)["prompt_tokens_total"] != 1000 {
		t.Error("before the first refresh the raw counters are used")
	}
	h.add(&snapshot{Models: []modelView{m}})
	m.Metrics = map[string]float64{"prompt_tokens_total": 1500, "prompt_seconds_total": 3, "tokens_predicted_total": 60}
	m.PerPos = map[int]float64{0: 12}
	h.add(&snapshot{Models: []modelView{m}})
	tot := h.totals(m)
	if tot["prompt_tokens_total"] != 1500 || tot[posKey(0)] != 12 || tot["requests_processing"] != 0 {
		t.Errorf("totals = %v (gauges are not added up)", tot)
	}
	a := throughput(tot)
	if !a.promptTPS.ok || a.promptTPS.v != 500 || a.genTPS.ok || a.cacheShare.v != 0 {
		t.Errorf("throughput = %+v", a)
	}
	m2 := m
	m2.PID = 8 // reloaded: a new process starts from its own counters
	m2.Metrics = map[string]float64{"prompt_tokens_total": 10}
	h.add(&snapshot{Models: []modelView{m2}})
	if h.totals(m2)["prompt_tokens_total"] != 10 || h.ctr[procKey{"m", 7}] != nil {
		t.Errorf("reload: %v", h.ctr)
	}
	h.add(&snapshot{LemonadeErr: "refused"}) // Lemonade restarting: the counters are kept
	if h.ctr[procKey{"m", 8}] == nil {
		t.Error("counters dropped while Lemonade did not answer")
	}
}

func TestThroughputAndSpec(t *testing.T) {
	a := throughput(map[string]float64{"prompt_tokens_total": 244985, "prompt_tokens_cached_total": 15429,
		"prompt_seconds_total": 391.3, "tokens_predicted_total": 1611, "tokens_predicted_seconds_total": 24.19})
	if math.Abs(a.promptTPS.v-626) > 0.5 || math.Abs(a.genTPS.v-66.6) > 0.05 || math.Abs(a.cacheShare.v-5.92) > 0.01 {
		t.Errorf("throughput = %+v", a)
	}
	st := specBreakdown(map[string]float64{"spec_decode_num_draft_tokens_total": 1632, "spec_decode_num_accepted_tokens_total": 797,
		"spec_decode_num_drafts_total": 545, posKey(1): 255, posKey(0): 366.4})
	if len(st.perPos) != 2 || st.perPos[0].pos != 0 || math.Abs(st.perPos[0].pct-67.2) > 0.05 || math.Abs(st.perPos[1].pct-46.8) > 0.05 {
		t.Errorf("perPos = %+v", st.perPos)
	}
	if v, ok := acceptance(map[string]float64{"spec_decode_num_draft_tokens_total": 1632, "spec_decode_num_accepted_tokens_total": 797}); !ok || math.Abs(v-48.8) > 0.05 {
		t.Errorf("acceptance = %v %v", v, ok)
	}
	if _, ok := acceptance(nil); ok {
		t.Error("no drafts: no acceptance")
	}
	s := testSnapshot()
	off := strings.Join(specLines(s.Models[1], s.Catalog, nil), "\n")
	if !strings.Contains(off, "spec-type = none") || !strings.Contains(off, "its GGUF has MTP heads") {
		t.Errorf("spec off: %s", off)
	}
	m := s.Models[0]
	m.Launch = []string{"--spec-type", "draft-mtp"}
	m.Metrics = map[string]float64{"spec_decode_num_draft_tokens_total": 10, "spec_decode_num_accepted_tokens_total": 5, "spec_decode_num_drafts_total": 5}
	m.PerPos = nil
	on := ansi.Strip(strings.Join(specLines(m, s.Catalog, nil), "\n"))
	if !strings.Contains(on, "llama-server's default 3, at most 4") || !strings.Contains(on, "K f16 / V f16") {
		t.Errorf("spec on without depth: %s", on)
	}
	m.Metrics = map[string]float64{}
	if l := ansi.Strip(strings.Join(specLines(m, s.Catalog, nil), "\n")); !strings.Contains(l, "no draft tokens counted yet") {
		t.Errorf("spec on, no drafts: %s", l)
	}
}

// ---- hardware -------------------------------------------------------------------------------------------------

func TestMemSplit(t *testing.T) {
	s := testSnapshot()
	ig := s.GPUs[1]
	if sp := memSplit(ig, s.Models); sp != "split 51.8 GiB weights · 19.2 GiB KV + buffers · 1.0 GiB other · 48.0 GiB free" {
		t.Errorf("split = %q", sp)
	}
	ms := append([]modelView(nil), s.Models...)
	ms[0].MemOK = false // no fdinfo: everything but the weights
	if sp := memSplit(ig, ms); sp != "split 51.8 GiB weights · 20.2 GiB KV + buffers + other · 48.0 GiB free" {
		t.Errorf("split without fdinfo = %q", sp)
	}
	ms[0].Weights = num{}
	if sp := memSplit(ig, ms); sp != "" {
		t.Errorf("unknown weights: no split, got %q", sp)
	}
	if sp := memSplit(GPU{PCI: "x", VRAMUsed: some(1), VRAMTotal: some(2)}, s.Models); sp != "" {
		t.Errorf("no model on that GPU: %q", sp)
	}
	h := newHistory()
	h.add(s)
	h.add(s)
	f := ansi.Strip(render(s, h, 160, 200, viewState{}).text)
	if !strings.Contains(f, "trend ") || !strings.Contains(f, "GTT used, last 2m0s") {
		t.Error("memory trend line missing")
	}
}

// ---- Lemonade restarting --------------------------------------------------------------------------------------

func TestLemonadeState(t *testing.T) {
	s := testSnapshot()
	if lemonadeState(s) != lsOK {
		t.Error("ok")
	}
	good := s.Models
	s.Models, s.Stale, s.StaleAt = nil, good, s.At.Add(-14*time.Second)
	s.LemonadeErr = "Get http://127.0.0.1:13305/api/v1/health: dial tcp 127.0.0.1:13305: connect: connection refused"
	for _, c := range []struct {
		unit string
		age  num
		want int
	}{
		{"activating", num{}, lsRestarting}, {"deactivating", some(9999), lsRestarting}, {"active", some(12), lsRestarting},
		{"active", some(600), lsError}, {"active", num{}, lsError}, {"failed", num{}, lsDown}, {"inactive", num{}, lsDown},
	} {
		s.Units[0][1], s.LemondAge = c.unit, c.age
		if got := lemonadeState(s); got != c.want {
			t.Errorf("%s age %+v: state %d, want %d", c.unit, c.age, got, c.want)
		}
	}
	s.Units[0][1], s.LemondAge = "active", some(12)
	f := ansi.Strip(render(s, newHistory(), 100, 80, viewState{}).text)
	for _, want := range []string{"Lemonade restarting (models unload and reload)", "last answer 14s ago", "unsloth-qwen4-35b-a3b-ud-q8"} {
		if !strings.Contains(f, want) {
			t.Errorf("restarting frame lacks %q", want)
		}
	}
	if strings.Contains(f, "connection refused") {
		t.Error("while restarting the raw error must not show")
	}
	for _, h := range hints(s, nil) {
		if h.level >= lvError {
			t.Errorf("restarting is no error: %+v", h)
		}
	}
	s.LemondAge = some(600) // active for 10 minutes and still refusing: the raw error
	if f := render(s, newHistory(), 160, 80, viewState{}).text; !strings.Contains(f, "connection refused") {
		t.Error("raw error missing")
	}
}

// ---- focus ----------------------------------------------------------------------------------------------------

func TestFocus(t *testing.T) {
	s := testSnapshot()
	a, b := s.Models[0].Name, s.Models[1].Name
	if nextFocus(s, "") != a || nextFocus(s, a) != b || nextFocus(s, b) != a || nextFocus(nil, "") != "" {
		t.Error("m cycles through the llama.cpp models")
	}
	f := ansi.Strip(render(s, newHistory(), 160, 200, viewState{focus: b}).text)
	if strings.Contains(f, "Slots - "+a) || !strings.Contains(f, "Slots - "+b) || !strings.Contains(f, "focus "+b) {
		t.Errorf("focus shows only that model's panels:\n%s", f)
	}
	if !strings.Contains(f, "● "+a) {
		t.Error("the Models panel keeps every model")
	}
	f = ansi.Strip(render(s, newHistory(), 160, 200, viewState{focus: "gone"}).text)
	if !strings.Contains(f, "Slots - "+a) || !strings.Contains(f, "Slots - "+b) {
		t.Error("a focus on a model that is gone shows all")
	}
}

func TestHuman(t *testing.T) {
	for in, want := range map[float64]string{0: "0", 999: "999", 1000: "1,000", 1048576: "1,048,576", 568020000: "568,020,000", -1500: "-1,500"} {
		if got := human(in); got != want {
			t.Errorf("human(%v) = %q, want %q", in, got, want)
		}
	}
	if durStr(42) != "42s" || durStr(420) != "7m" || durStr(7200) != "2h" {
		t.Error("durStr")
	}
}

func TestGPUDeviceContainer(t *testing.T) {
	l := loaded{Launch: []string{"podman", "run", "--device", "/dev/dri", "gufo"}}
	if d := l.gpuDevice(); d != "" {
		t.Errorf("a container's --device is no llama.cpp device: %q", d)
	}
}
