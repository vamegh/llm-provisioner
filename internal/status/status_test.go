package status

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0644); err != nil {
		t.Fatal(err)
	}
}

// ---- sysfs ----------------------------------------------------------------------------------------------------

func TestParseSclk(t *testing.T) {
	if v := parseSclk("0: 600Mhz \n1: 1100Mhz \n2: 2900Mhz *\n"); !v.ok || v.v != 2900 {
		t.Errorf("got %+v", v)
	}
	if v := parseSclk("S: 41Mhz *\n1: 500Mhz \n"); !v.ok || v.v != 41 { // the sleep state is the current clock too
		t.Errorf("sleep state: %+v", v)
	}
	if v := parseSclk("0: 600Mhz\n1: 1100Mhz\n"); v.ok {
		t.Errorf("no current level must be n/a, got %+v", v)
	}
}

func TestReadGPUs(t *testing.T) {
	root := t.TempDir()
	igpu := filepath.Join(root, "class/drm/card1/device")
	write(t, igpu+"/vendor", "0x1002\n")
	write(t, igpu+"/device", "0x1586\n")
	write(t, igpu+"/uevent", "DRIVER=amdgpu\nPCI_SLOT_NAME=0000:69:00.0\n")
	write(t, igpu+"/gpu_busy_percent", "98\n")
	write(t, igpu+"/mem_info_vram_used", "1008730112\n")
	write(t, igpu+"/mem_info_vram_total", "1073741824\n")
	write(t, igpu+"/mem_info_gtt_used", "77489500160\n")
	write(t, igpu+"/mem_info_gtt_total", "128849018880\n")
	write(t, igpu+"/pp_dpm_sclk", "0: 600Mhz \n2: 2900Mhz *\n")
	write(t, igpu+"/pp_dpm_mclk", "0: 400Mhz \n1: 800Mhz \n2: 1000Mhz *\n")
	write(t, igpu+"/hwmon/hwmon8/power1_input", "73252000\n") // no power1_average
	write(t, igpu+"/hwmon/hwmon8/temp1_input", "67000\n")
	egpu := filepath.Join(root, "class/drm/card0/device")
	write(t, egpu+"/vendor", "0x1002\n")
	write(t, egpu+"/device", "0x7550\n")
	write(t, egpu+"/uevent", "PCI_SLOT_NAME=0000:68:00.0\n")
	write(t, egpu+"/mem_info_vram_total", "17095983104\n") // nothing else: every other reading is n/a
	write(t, filepath.Join(root, "class/drm/card0-DP-1/device/vendor"), "0x1002\n")
	write(t, filepath.Join(root, "class/drm/card2/device/vendor"), "0x10de\n") // not AMD

	g := readGPUs(root)
	if len(g) != 2 {
		t.Fatalf("want 2 GPUs, got %d: %+v", len(g), g)
	}
	e, i := g[0], g[1]
	if e.Card != "card0" || e.Name != "RX 9070 XT" || e.Integrated || e.PCI != "0000:68:00.0" {
		t.Errorf("eGPU: %+v", e)
	}
	if e.Busy.ok || e.VRAMUsed.ok || e.PowerW.ok || e.TempC.ok || e.SclkMHz.ok || !e.VRAMTotal.ok {
		t.Errorf("missing sensors must stay n/a: %+v", e)
	}
	if i.Name != "Radeon 8060S" || !i.Integrated || i.Busy.v != 98 || i.SclkMHz.v != 2900 || i.MclkMHz.v != 1000 || e.MclkMHz.ok {
		t.Errorf("iGPU: %+v", i)
	}
	if !i.PowerW.ok || i.PowerW.v < 73.2 || i.PowerW.v > 73.3 || i.TempC.v != 67 || gib(i.GTTTotal.v) != 120 {
		t.Errorf("iGPU sensors: %+v", i)
	}
}

func TestGPUNameFallback(t *testing.T) {
	if n, in := gpuName("abcd", "AMD Radeon Pro W7900", some(48<<30)); n != "AMD Radeon Pro W7900" || in {
		t.Errorf("product name: %q %v", n, in)
	}
	if n, in := gpuName("abcd", "", some(512<<20)); n != "AMD GPU 0xabcd" || !in {
		t.Errorf("unknown APU: %q %v", n, in)
	}
}

// ---- GPU order ------------------------------------------------------------------------------------------------

func TestDeviceMap(t *testing.T) {
	pci, ok := kfdPCI("gfx_target_version 110501\ndevice_id 5510\nlocation_id 26880\ndomain 0\n")
	if !ok || pci != "0000:69:00.0" {
		t.Errorf("kfdPCI = %q %v", pci, ok)
	}
	if _, ok := kfdPCI("gfx_target_version 0\nlocation_id 0\n"); ok {
		t.Error("the CPU node is not a GPU")
	}
	vk, hip := parseOrderEnv("MESA_VK_DEVICE_SELECT=1002:1586\nHIP_VISIBLE_DEVICES=1,0\n")
	if vk != "1586" || len(hip) != 2 || hip[0] != 1 || hip[1] != 0 {
		t.Fatalf("parseOrderEnv = %q %v", vk, hip)
	}
	gpus := []GPU{{PCI: "0000:68:00.0", Device: "7550"}, {PCI: "0000:69:00.0", Device: "1586"}}
	m := deviceMap(gpus, []string{"0000:68:00.0", "0000:69:00.0"}, vk, hip)
	want := map[string]string{"ROCm0": "0000:69:00.0", "ROCm1": "0000:68:00.0", "Vulkan0": "0000:69:00.0", "Vulkan1": "0000:68:00.0"}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %q, want %q", k, m[k], v)
		}
	}
	m = deviceMap(gpus, []string{"0000:68:00.0", "0000:69:00.0"}, "", nil) // no order file: the plain orders
	if m["ROCm0"] != "0000:68:00.0" || m["Vulkan0"] != "0000:68:00.0" {
		t.Errorf("default order: %v", m)
	}
}

// ---- fdinfo ---------------------------------------------------------------------------------------------------

func TestProcGPUMem(t *testing.T) {
	root := t.TempDir()
	fd := filepath.Join(root, "1671/fdinfo")
	write(t, fd+"/3", "pos:\t0\nflags:\t02\n") // not a DRM file
	write(t, fd+"/10", "drm-driver:\tamdgpu\ndrm-client-id:\t10\ndrm-pdev:\t0000:69:00.0\ndrm-memory-vram:\t23768 KiB\ndrm-memory-gtt: \t74398020 KiB\n")
	write(t, fd+"/11", "drm-driver:\tamdgpu\ndrm-client-id:\t10\ndrm-pdev:\t0000:69:00.0\ndrm-memory-gtt: \t74398020 KiB\n") // same client
	write(t, fd+"/12", "drm-driver:\tamdgpu\ndrm-client-id:\t9\ndrm-pdev:\t0000:68:00.0\ndrm-memory-vram:\t23244 KiB\ndrm-memory-gtt: \t2 MiB\n")
	write(t, fd+"/13", "drm-driver:\tamdxdna\ndrm-client-id:\t11\ndrm-pdev:\t0000:6a:00.1\n")
	mem, ok := procGPUMem(root, 1671)
	if !ok {
		t.Fatal("fdinfo not read")
	}
	if got := mem["0000:69:00.0"]; got != (23768+74398020)*1024 {
		t.Errorf("iGPU bytes = %v (a client counts once)", got)
	}
	if got := mem["0000:68:00.0"]; got != 23244*1024+2<<20 {
		t.Errorf("eGPU bytes = %v", got)
	}
	gpus := []GPU{{PCI: "0000:68:00.0"}, {PCI: "0000:69:00.0"}}
	if p, _ := mainGPU(mem, gpus); p != "0000:69:00.0" {
		t.Errorf("mainGPU = %q", p)
	}
	if p, _ := mainGPU(map[string]float64{"0000:68:00.0": 30 << 20}, gpus); p != "" {
		t.Errorf("a few MiB is no placement, got %q", p)
	}
	if _, ok := procGPUMem(root, 999); ok {
		t.Error("missing process must be not ok")
	}
	f, _ := parseFdinfo("drm-driver:\tamdgpu\ndrm-pdev:\t0000:68:00.0\ndrm-total-vram:\t1 GiB\ndrm-total-gtt:\t1024\n")
	if f.bytes != 1<<30+1024 {
		t.Errorf("drm-total fallback = %v", f.bytes)
	}
	if r := parseRSS("Name:\tkoko\nVmRSS:\t  1887436 kB\n"); !r.ok || r.v != 1887436*1024 {
		t.Errorf("parseRSS = %+v", r)
	}
}

// ---- Lemonade -------------------------------------------------------------------------------------------------

// healthJSON is GET /api/v1/health of Lemonade 2026.50.10, shortened.
const healthJSON = `{"version":"2026.50.10","model_loaded":"unsloth-qwen4-35b-a3b-ud-q8_k_xl","status":"ok",
"all_models_loaded":[
 {"backend_alive":true,"backend_health":"busy","backend_url":"http://127.0.0.1:8001/v1","device":"gpu","is_busy":true,
  "is_streaming":true,"launch_command":["/opt/llama.cpp/llama-server","-m","x.gguf","--ctx-size","1048576","--device","ROCm0","--port","8001"],
  "max_context_window":1048576,"model_name":"unsloth-qwen4-35b-a3b-ud-q8_k_xl","pid":1671,"pinned":false,"recipe":"llamacpp",
  "recipe_options":{"ctx_size":1048576,"llamacpp_backend":"rocm","llamacpp_device":"ROCm0"},"status":"in_use","type":"llm"},
 {"backend_alive":true,"backend_url":"http://127.0.0.1:8002/v1","device":"gpu","launch_command":["/opt/llama.cpp/llama-server",
  "--ctx-size","32768","--device","Vulkan1","--port","8002"],"model_name":"unsloth-qwen35-4b-helper","pid":1813,"pinned":true,
  "recipe":"llamacpp","recipe_options":{"llamacpp_backend":"vulkan","llamacpp_device":"Vulkan1","pinned":true},"type":"llm"},
 {"backend_alive":true,"backend_url":"http://127.0.0.1:8003/v1","device":"cpu","model_name":"kokoro-v1","pid":1867,
  "recipe":"kokoro","recipe_options":{},"type":"tts"}]}`

func TestParseHealth(t *testing.T) {
	h, err := parseHealth([]byte(healthJSON))
	if err != nil {
		t.Fatal(err)
	}
	if h.Version != "2026.50.10" || len(h.Loaded) != 3 {
		t.Fatalf("health: %+v", h)
	}
	m, hp, k := h.Loaded[0], h.Loaded[1], h.Loaded[2]
	if m.ctx() != 1048576 || m.gpuDevice() != "ROCm0" || m.engine() != "llamacpp rocm" || !m.Busy || m.PID != 1671 {
		t.Errorf("main: %+v", m)
	}
	if hp.ctx() != 32768 || hp.gpuDevice() != "Vulkan1" || !hp.Pinned { // ctx from the command line
		t.Errorf("helper: ctx %d dev %q pinned %v", hp.ctx(), hp.gpuDevice(), hp.Pinned)
	}
	if m.llamaBase() != "http://127.0.0.1:8001" || k.llamaBase() != "" {
		t.Errorf("llamaBase: %q %q", m.llamaBase(), k.llamaBase())
	}
	remote := loaded{Recipe: "llamacpp", BackendURL: "http://10.0.0.5:8001/v1"}
	if remote.llamaBase() != "" {
		t.Error("only loopback llama-servers are read")
	}
	noURL := loaded{Recipe: "llamacpp", Launch: []string{"llama-server", "--port", "8005"}}
	if noURL.llamaBase() != "http://127.0.0.1:8005" {
		t.Errorf("port fallback: %q", noURL.llamaBase())
	}
}

func TestParseRoutes(t *testing.T) {
	b := `{"data":[
	 {"id":"unsloth-qwen35-4b-helper","recipe":"llamacpp"},
	 {"id":"user.Default","recipe":"collection.router","routing":{"default_model":"user.unsloth-qwen4-35b-a3b-ud-q8_k_xl"}},
	 {"id":"user.Helper","recipe":"collection.router","routing":{"default_model":"user.unsloth-qwen35-4b-helper"}},
	 {"id":"user.gpt-oss-Vision","recipe":"collection.router","routing":{"default_model":"user.gpt-oss"}}]}`
	r, err := parseRoutes([]byte(b))
	if err != nil {
		t.Fatal(err)
	}
	if r.Default != "user.unsloth-qwen4-35b-a3b-ud-q8_k_xl" || r.Helper != "user.unsloth-qwen35-4b-helper" {
		t.Errorf("routes: %+v", r)
	}
	if !sameID(r.Helper, "unsloth-qwen35-4b-helper") || sameID("", "") {
		t.Error("sameID")
	}
}

// ---- llama-server ---------------------------------------------------------------------------------------------

func TestParseSlots(t *testing.T) {
	b := `[{"id":0,"n_ctx":1048576,"is_processing":true,"id_task":906557,"n_prompt_tokens":388206,
	"n_prompt_tokens_processed":2080,"n_prompt_tokens_cache":366106,"next_token":[{"has_next_token":true,"n_decoded":20017}]},
	{"id":1,"n_ctx":32768,"is_processing":false},
	{"id":2,"n_ctx":32768,"is_processing":true,"n_prompt_tokens":1000,"n_prompt_tokens_processed":400,"n_prompt_tokens_cache":100,
	"next_token":[{"n_decoded":0}]}]`
	s, err := parseSlots([]byte(b))
	if err != nil || len(s) != 3 {
		t.Fatalf("%v %+v", err, s)
	}
	if s[0].phase() != "gen" || s[1].phase() != "idle" || s[2].phase() != "prompt" {
		t.Errorf("phases: %q %q %q", s[0].phase(), s[1].phase(), s[2].phase())
	}
	if s[0].used() != 388206 || s[0].promptLen() != 368186 {
		t.Errorf("used %d prompt %d", s[0].used(), s[0].promptLen())
	}
	if s[2].used() != 1000 { // older builds: n_prompt_tokens without the written tokens
		t.Errorf("used = %d", s[2].used())
	}
}

func TestParseMetrics(t *testing.T) {
	m := parseMetrics(`# HELP llamacpp:prompt_tokens_total Number of prompt tokens
# TYPE llamacpp:prompt_tokens_total counter
llamacpp:prompt_tokens_total 1.95308e+06
llamacpp:prompt_tokens_cached_total 5.6802e+08
llamacpp:requests_deferred 2
llamacpp:spec_decode_num_accepted_tokens_per_pos_total{position="0"} 709856
`)
	if m["prompt_tokens_total"] != 1953080 || m["prompt_tokens_cached_total"] != 568020000 || m["requests_deferred"] != 2 {
		t.Errorf("metrics: %v", m)
	}
	if len(m) != 3 {
		t.Errorf("labelled series must be left out: %v", m)
	}
}

// ---- journal --------------------------------------------------------------------------------------------------

func TestParseJournal(t *testing.T) {
	out := `-- No entries --
1798249455.446444 aibox lemond[1294]: 2026-12-26 01:44:15.446 [Info] (Process) 4465.22.194.759 I slot print_timing: id  0 | n_gen = 20021
1798249475.460777 aibox lemond[1294]: 2026-12-26 01:44:35.460 [Warn] (HttpClient) Stream ended with: Failed writing
1798249475.641141 aibox lemond[1294]: 2026-12-26 01:44:35.641 [Info] (Process) 4465.42.389.350 W srv          stop: cancel task
1798249476.000000 aibox lemond[1294]: 2026-12-26 01:44:36.000 [Error] (Server) backend crashed
1798249477.000000 aibox systemd[1]: Started lemond.service - Lemonade.
`
	l := parseJournal(out)
	if len(l) != 5 {
		t.Fatalf("want 5 lines, got %d: %+v", len(l), l)
	}
	if l[0].Level != lvInfo || l[0].Text != "(Process) slot print_timing: id  0 | n_gen = 20021" {
		t.Errorf("info: %+v", l[0])
	}
	if l[0].T.Unix() != 1798249455 {
		t.Errorf("time: %v", l[0].T)
	}
	if l[1].Level != lvWarn || !strings.HasPrefix(l[1].Text, "[Warn] (HttpClient)") {
		t.Errorf("warn: %+v", l[1])
	}
	if l[2].Level != lvWarn || l[2].Text != "(Process) srv          stop: cancel task" {
		t.Errorf("llama W: %+v", l[2])
	}
	if l[3].Level != lvError {
		t.Errorf("error: %+v", l[3])
	}
	if l[4].Text != "Started lemond.service - Lemonade." {
		t.Errorf("systemd line: %+v", l[4])
	}
}

func TestParseProgress(t *testing.T) {
	alive := func(pid string) bool { return pid == "42" }
	if s := parseProgress("42\nbench unsloth-gpt-oss-20b: rocm\n", alive); s != "bench unsloth-gpt-oss-20b: rocm" {
		t.Errorf("got %q", s)
	}
	if s := parseProgress("43\neval x\n", alive); s != "" {
		t.Errorf("a file of a finished process must be ignored, got %q", s)
	}
	if s := parseProgress("42\n", alive); s != "running (pid 42)" {
		t.Errorf("got %q", s)
	}
}

// ---- history, hints and the frame -----------------------------------------------------------------------------

func TestHistoryRates(t *testing.T) {
	h := newHistory()
	t0 := time.Unix(1000, 0)
	snap := func(at time.Time, task, dec, proc int, busy float64) *snapshot {
		return &snapshot{At: at, GPUs: []GPU{{PCI: "g", Busy: some(busy)}}, Models: []modelView{{
			loaded: loaded{Name: "m"}, SlotsAt: at,
			Slots: []slot{{ID: 0, Processing: true, Task: task, NProcessed: proc, Next: []struct {
				NDecoded int `json:"n_decoded"`
			}{{dec}}}}}}}
	}
	h.add(snap(t0, 1, 100, 0, 50))
	if r := h.rates["m"]; r.gen.ok {
		t.Errorf("first sample has no rate: %+v", r)
	}
	h.add(snap(t0.Add(2*time.Second), 1, 130, 0, 60))
	if r := h.rates["m"]; !r.gen.ok || r.gen.v != 15 {
		t.Errorf("rate = %+v, want 15 t/s", r)
	}
	h.add(snap(t0.Add(4*time.Second), 2, 10, 0, 70)) // a new request: unknown, not a negative rate
	if r := h.rates["m"]; r.gen.ok {
		t.Errorf("new task: %+v", r)
	}
	if len(h.busy["g"]) != 3 || len(h.gen["m"]) != 1 {
		t.Errorf("history: busy %v gen %v", h.busy["g"], h.gen["m"])
	}
	h.add(&snapshot{At: t0.Add(6 * time.Second)}) // the model was unloaded
	if len(h.gen) != 0 || len(h.marks) != 0 {
		t.Errorf("unloaded model kept: %v %v", h.gen, h.marks)
	}
}

// testSnapshot is a box with the main model on the iGPU and the pinned helper on the eGPU.
func testSnapshot() *snapshot {
	h, _ := parseHealth([]byte(healthJSON))
	gpus := []GPU{
		{Card: "card0", PCI: "0000:68:00.0", Device: "7550", Name: "RX 9070 XT", Busy: some(3), VRAMUsed: some(5.3 * (1 << 30)),
			VRAMTotal: some(15.9 * (1 << 30)), GTTUsed: some(1 << 20), GTTTotal: some(120 << 30), SclkMHz: some(41), PowerW: some(11)},
		{Card: "card1", PCI: "0000:69:00.0", Device: "1586", Name: "Radeon 8060S", Integrated: true, Busy: some(98),
			VRAMUsed: some(0.94 * (1 << 30)), VRAMTotal: some(1 << 30), GTTUsed: some(72 << 30), GTTTotal: some(120 << 30),
			SclkMHz: some(2900), MclkMHz: some(1000), PowerW: some(73), TempC: some(67)},
	}
	at := time.Unix(1798249500, 0)
	s := &snapshot{At: at, Host: "aibox", Uptime: some(268000), Version: h.Version, GPUs: gpus, LemondAge: some(3600),
		Units:  [][2]string{{"lemond", "active"}, {"llm-helper", "active"}},
		Routes: routes{Default: "user.unsloth-qwen4-35b-a3b-ud-q8_k_xl", Helper: "user.unsloth-qwen35-4b-helper"},
		Machine: host{CPUTempC: some(53.25), Load: [3]num{some(1.07), some(0.84), some(0.5)},
			RAMTotal: some(124.5 * (1 << 30)), RAMAvail: some(48 * (1 << 30))},
		Catalog: []catModel{
			{ID: "unsloth-qwen4-35b-a3b-ud-q8_k_xl", Recipe: "llamacpp", Labels: []string{"chat", "vision", "mtp"}, Downloaded: true},
			{ID: "unsloth-qwen35-4b-helper", Recipe: "llamacpp", Labels: []string{"chat", "mtp"}, Downloaded: true},
			{ID: "unsloth-gpt-oss-20b", Recipe: "llamacpp", Labels: []string{"chat"}, Downloaded: true},
			{ID: "unsloth-gemma4-31b", Recipe: "llamacpp", Labels: []string{"chat", "vision"}, Downloaded: true},
			{ID: "kokoro-v1", Recipe: "kokoro", Labels: []string{"tts"}, Downloaded: true},
			{ID: "user.Default", Recipe: "collection.router", Labels: []string{"chat"}, Downloaded: true}},
		Log: []logLine{{T: at.Add(-5 * time.Minute), Level: lvError, Text: "[Error] old"},
			{T: at.Add(-10 * time.Second), Level: lvWarn, Text: "[Warn] (HttpClient) Stream ended"}}}
	main := modelView{loaded: h.Loaded[0], GPU: "0000:69:00.0", WantGPU: "0000:69:00.0", GPUMem: 71 << 30, MemOK: true, Llama: true,
		GPUMemBy: map[string]float64{"0000:69:00.0": 71 << 30, "0000:68:00.0": 20 << 20}, Weights: some(51.8 * (1 << 30)),
		Slots: []slot{{ID: 0, NCtx: 1048576, Processing: true, Task: 1, NPrompt: 388206, NProcessed: 2080, NCache: 366106,
			Next: []struct {
				NDecoded int `json:"n_decoded"`
			}{{20017}}, Speculative: true,
			Params: &slotParams{Temp: 0.7, TopP: 0.8, TopK: 20, Repeat: 1, MaxTokens: 3000, SpecTypes: "draft-mtp"}}},
		Metrics: map[string]float64{"prompt_tokens_total": 1953080, "prompt_tokens_cached_total": 568020000,
			"prompt_seconds_total": 3120, "tokens_predicted_total": 161100, "tokens_predicted_seconds_total": 2418.9,
			"n_tokens_max": 388206, "requests_processing": 1,
			"spec_decode_num_draft_tokens_total": 163200, "spec_decode_num_accepted_tokens_total": 130000,
			"spec_decode_num_drafts_total": 81600},
		PerPos: map[int]float64{0: 70000, 1: 60000},
		Props: &props{Slots: 1, Modalities: struct {
			Vision bool `json:"vision"`
		}{true}}}
	main.Launch = append(main.Launch, "--spec-type", "draft-mtp", "--spec-draft-n-max", "2", "-ctk", "q8_0", "-ctv", "q8_0")
	helper := modelView{loaded: h.Loaded[1], GPU: "0000:68:00.0", WantGPU: "0000:68:00.0", GPUMem: 5.1 * (1 << 30), MemOK: true,
		GPUMemBy: map[string]float64{"0000:68:00.0": 5.1 * (1 << 30)}, Weights: some(2.9 * (1 << 30)),
		Llama: true, Slots: []slot{{ID: 0, NCtx: 32768}}, Metrics: map[string]float64{}}
	tts := modelView{loaded: h.Loaded[2], RSS: some(1.8 * (1 << 30))}
	s.Models = []modelView{main, helper, tts}
	return s
}

func checkWidth(t *testing.T, f frame, w, h int) {
	t.Helper()
	lines := strings.Split(f.text, "\n")
	if len(lines) != h {
		t.Errorf("w=%d: %d lines, want %d", w, len(lines), h)
	}
	for i, l := range lines {
		if lipgloss.Width(l) > w {
			t.Errorf("w=%d: line %d is %d wide: %q", w, i, lipgloss.Width(l), l)
		}
	}
}

func TestRenderFrame(t *testing.T) {
	s := testSnapshot()
	hs := newHistory()
	hs.add(s)
	for _, w := range []int{60, 100, 160, 220} {
		checkWidth(t, render(s, hs, w, 50, viewState{}), w, 50)
	}
	for _, w := range []int{100, 160} {
		f := render(s, hs, w, 300, viewState{}) // tall: every panel shows
		for _, want := range []string{"aibox", "Lemonade 2026.50.10", "lemond active", "Radeon 8060S", "RX 9070 XT",
			"Models (3 loaded)", "Slots - unsloth-qwen4-35b-a3b-ud-q8_k_xl", "Throughput - unsloth-qwen4-35b-a3b-ud-q8_k_xl",
			"Speculative decoding - unsloth-qwen4-35b-a3b-ud-q8_k_xl", "Slots - unsloth-qwen35-4b-helper", "Hardware", "Hints", "Log (",
			"72.0 / 120.0 GiB", "◀ user.Default", "◀ user.Helper", "pinned", "ROCm0 · Radeon 8060S", "Vulkan1 · RX 9070 XT",
			"1/1 busy", "0/1 busy", "spec mtp 80%", "VISION", "○ unloaded: unsloth-gpt-oss-20b, unsloth-gemma4-31b",
			"BUSY", "gen", "388,206 / 1,048,576", "cache 99% of this prompt", "– / 32,768",
			"slot 0 sampling: temp 0.70  top_p 0.80  top_k 20  min_p 0.00  repeat 1.00  max 3000  spec on", "1 running, 0 queued",
			"1,953,080 tok", "626 tok/s avg", "99.7% of prompt tokens served from cache", "66.6 tok/s avg", "388,206 tok",
			"accepted   79.7%", "130,000/163,200 draft tokens", "(81,600 steps)", "1.59 accepted tokens per draft round",
			"a draft of 2 can yield at most 3", "K q8_0 / V q8_0", "pos0  85.8%", "pos1  73.5%", "12 points below the first",
			"its GGUF has MTP heads", "kokoro gives no token data", "mem 1000 MHz", "split 51.8 GiB weights · 19.2 GiB KV + buffers",
			"48.0 GiB free", "53 °C", "load 1.07", "76.5 / 124.5 GiB", "no warnings", "[Warn] (HttpClient)", "q quit", "m focus", "r reset",
			"g/G"} {
			if !strings.Contains(ansi.Strip(f.text), want) {
				t.Errorf("w=%d: frame lacks %q", w, want)
			}
		}
		if strings.Contains(f.text, "0 °C") && !strings.Contains(f.text, "67 °C") {
			t.Error("a missing sensor must not show as 0")
		}
	}
}

func TestRenderScroll(t *testing.T) {
	s := testSnapshot()
	f := render(s, newHistory(), 120, 15, viewState{})
	if f.bodyLen <= f.bodyH || !strings.Contains(f.text, "lines 1-") {
		t.Fatalf("a short terminal must scroll: len %d h %d", f.bodyLen, f.bodyH)
	}
	top := strings.Split(f.text, "\n")
	f2 := render(s, newHistory(), 120, 15, viewState{scroll: 1000, paused: true}) // past the end: clamped
	l2 := strings.Split(f2.text, "\n")
	if top[0] != l2[0] || top[len(top)-1] == "" {
		t.Error("header and footer must stay pinned")
	}
	if !strings.Contains(f2.text, "PAUSED") || !strings.Contains(f2.text, "of "+strconv.Itoa(f2.bodyLen)) {
		t.Errorf("footer: %q", l2[len(l2)-1])
	}
	if !strings.Contains(f2.text, "[Warn] (HttpClient)") {
		t.Error("scrolled to the end, the last log line must show")
	}
	f3 := render(s, newHistory(), 60, 15, viewState{scroll: 3})
	if !strings.Contains(f3.text, "4-"+strconv.Itoa(3+f3.bodyH)+"/"+strconv.Itoa(f3.bodyLen)) {
		t.Errorf("a narrow footer keeps the position:\n%s", f3.text)
	}
	big := render(s, newHistory(), 120, 60, viewState{})
	if !strings.Contains(strings.Join(strings.Split(big.text, "\n")[:4], "\n"), "Models (3 loaded)") {
		t.Error("with room the Models panel is pinned under the header")
	}
}

func TestHints(t *testing.T) {
	s := testSnapshot()
	if h := hints(s, nil); len(h) != 0 {
		t.Fatalf("healthy box has hints: %+v", h)
	}
	s.GPUs[1].GTTUsed = some(110 << 30)                                  // 92 % of the 120 GiB GTT limit
	s.Models[0].Slots[0].NPrompt = 950000                                // 90 % of 1M context
	s.Models[0].Metrics["requests_deferred"] = 2                         // queued
	s.Models[1].GPU = "0000:69:00.0"                                     // the helper's memory is on the iGPU ...
	s.Units[1][1] = "failed"                                             // ... and llm-helper failed
	s.GPUs[1].VRAMUsed, s.GPUs[1].VRAMTotal = some(1<<30), some(1<<30)   // the iGPU carve-out full: no hint
	s.Models[0].Metrics["spec_decode_num_accepted_tokens_total"] = 80000 // 49 % acceptance
	s.Machine.RAMAvail = some(5 << 30)
	var txt []string
	for _, h := range hints(s, nil) {
		txt = append(txt, h.text)
	}
	all := strings.Join(txt, "\n")
	for _, want := range []string{"llm-helper is failed", "Radeon 8060S GTT nearly full", "slot 0 is near its context limit",
		"2 requests queued", "parallel_requests",
		"draft acceptance 49% is near the ~55% break-even; try --spec-draft-n-max 1", "RAM nearly full",
		"helper unsloth-qwen35-4b-helper runs on the Radeon 8060S, but its device Vulkan1 is the RX 9070 XT"} {
		if !strings.Contains(all, want) {
			t.Errorf("hints lack %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "VRAM") {
		t.Errorf("the iGPU VRAM carve-out must not warn:\n%s", all)
	}
}

func TestSmallHelpers(t *testing.T) {
	if kTok(950) != "950" || kTok(388206) != "388k" || kTok(1048576) != "1.0M" {
		t.Error("kTok")
	}
	if s := spark([]float64{0, 50, 100}, 5, 100); s != "  ▁▅█" {
		t.Errorf("spark = %q", s)
	}
	if upStr(268000) != "3d 02:26" || upStr(3700) != "01:01" {
		t.Errorf("upStr %q %q", upStr(268000), upStr(3700))
	}
	if !parseNum(" 42\n").ok || parseNum("").ok {
		t.Error("parseNum")
	}
}
