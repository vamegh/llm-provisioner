// Package lemonade configures the Lemonade server and talks to its API.
package lemonade

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/hw"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/services/comfyui"
	"llm-provisioner/internal/sys"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

func Active() bool { return sys.Quiet("systemctl", "is-active", "--quiet", "lemond") }

func Stop() {
	if Active() {
		_ = sys.Run("systemctl", "stop", "lemond")
	}
}

func lemonadeStart() {
	_ = sys.Run("systemctl", "daemon-reload")
	_ = sys.Run("systemctl", "enable", "lemond")
	_ = sys.Run("systemctl", "restart", "lemond")
}

func APIKey() string {
	k := ""
	for _, l := range strings.Split(sys.ReadFile(paths.LemonadeEnv), "\n") {
		if strings.HasPrefix(l, "LEMONADE_API_KEY=") {
			k = strings.TrimPrefix(l, "LEMONADE_API_KEY=")
		}
	}
	return strings.Trim(k, `"'`)
}

// lemonadeAPI calls the local Lemonade API with the key.
func lemonadeAPI(e *env.Env, path string) ([]byte, error) {
	h := map[string]string{}
	if k := APIKey(); k != "" {
		h["Authorization"] = "Bearer " + k
	}
	c := &http.Client{Timeout: 20 * time.Second}
	req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d%s", e.O.Port, path), nil)
	for k, v := range h {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var b []byte
	b, err = readAll(resp)
	if resp.StatusCode >= 300 {
		return b, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return b, err
}

func readAll(r *http.Response) ([]byte, error) { return io.ReadAll(r.Body) }

type Model struct {
	ID         string   `json:"id"`
	Checkpoint string   `json:"checkpoint"`
	Downloaded bool     `json:"downloaded"`
	Labels     []string `json:"labels"`
}

func Models(e *env.Env) ([]Model, error) { return models(e, "/api/v1/models") }

// AllModels lists every model Lemonade knows, also the ones that are not downloaded (show_all).
func AllModels(e *env.Env) ([]Model, error) { return models(e, "/api/v1/models?show_all=true") }

func models(e *env.Env, path string) ([]Model, error) {
	b, err := lemonadeAPI(e, path)
	if err != nil {
		return nil, err
	}
	var r struct {
		Data []Model `json:"data"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	return r.Data, nil
}

// BackendInstalled reports whether a Lemonade backend ("recipe:backend", e.g. vllm:rocm) is installed, from
// GET /api/v1/system-info (recipes.<recipe>.backends.<backend>.state).
func BackendInstalled(e *env.Env, name string) bool {
	recipe, backend, _ := strings.Cut(name, ":")
	b, err := lemonadeAPI(e, "/api/v1/system-info")
	if err != nil {
		return false
	}
	var r struct {
		Recipes map[string]struct {
			Backends map[string]struct {
				State string `json:"state"`
			} `json:"backends"`
		} `json:"recipes"`
	}
	if json.Unmarshal(b, &r) != nil {
		return false
	}
	switch r.Recipes[recipe].Backends[backend].State {
	case "installed", "update_required", "update_available":
		return true
	}
	return false
}

func WaitReady(e *env.Env) bool {
	if e.O.DryRun {
		return true
	}
	for t := 0; t < 90; t += 2 {
		if _, err := lemonadeAPI(e, "/api/v1/models"); err == nil {
			return true
		}
		time.Sleep(2 * time.Second)
	}
	return false
}

func CLI(args ...string) error {
	cmd := exec.Command("lemonade", args...)
	cmd.Env = append(os.Environ(), "LEMONADE_API_KEY="+APIKey())
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// LiveConfigSet is `lemonade config set key=value` on the running server, tried again (up to 3 times, after Lemonade answers again) when
// Lemonade is busy: models --apply once set thenoise.rocm_bin while lemond was still registering models and got "Lemonade server closed the connection or stopped responding".
func LiveConfigSet(e *env.Env, kv string) error {
	var err error
	for i := 0; i < 3; i++ {
		if i > 0 {
			time.Sleep(5 * time.Second)
			WaitReady(e)
		}
		if err = CLI("config", "set", kv); err == nil {
			return nil
		}
	}
	return err
}

// ReadJSONMap reads a JSON object file ({} when missing).
func ReadJSONMap(path string) map[string]any {
	m := map[string]any{}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &m); err != nil {
			sys.Die("cannot parse %s: %v", path, err)
		}
	}
	return m
}

func writeJSONMap(e *env.Env, path string, m map[string]any, owner string) {
	b, _ := json.MarshalIndent(m, "", "  ")
	if e.O.DryRun {
		sys.Dry("write %s", path)
		return
	}
	if old, err := os.ReadFile(path); err == nil && string(old) == string(b)+"\n" {
		return // unchanged: no backup, nothing written
	} else if err == nil {
		sys.Backup(path) // a copy for llm-provision rollback
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0644); err != nil {
		sys.Die("cannot write %s: %v", path, err)
	}
	if fi, err := os.Stat(path); err == nil {
		_ = os.Chmod(tmp, fi.Mode().Perm())
	}
	if err := os.Rename(tmp, path); err != nil {
		sys.Die("cannot write %s: %v", path, err)
	}
	sys.ChownName(path, owner)
}

func autoType(v string) any {
	if v == "true" || v == "false" {
		return v == "true"
	}
	if n, err := strconv.Atoi(v); err == nil {
		return n
	}
	return v
}

// ConfigSet edits config.json (dotted keys). Service should be stopped.
func ConfigSet(e *env.Env, pairs ...string) {
	if e.O.DryRun {
		sys.Dry("%s: set %s", paths.LemonadeConfig, strings.Join(pairs, " "))
		return
	}
	if sys.Quiet("id", "lemonade") {
		sys.EnsureDir(0750, "lemonade:lemonade", paths.LemonadeState)
	} else {
		sys.EnsureDir(0750, "", paths.LemonadeState)
	}
	d := ReadJSONMap(paths.LemonadeConfig)
	if len(d) == 0 {
		d["config_version"] = 2
	}
	for _, p := range pairs {
		kv := strings.SplitN(p, "=", 2)
		parts := strings.Split(kv[0], ".")
		cur := d
		for _, part := range parts[:len(parts)-1] {
			nx, ok := cur[part].(map[string]any)
			if !ok {
				nx = map[string]any{}
				cur[part] = nx
			}
			cur = nx
		}
		cur[parts[len(parts)-1]] = autoType(kv[1])
	}
	writeJSONMap(e, paths.LemonadeConfig, d, "lemonade:lemonade")
}

// RecipeOptionsPrune removes the options of user.* models Lemonade does not know (known: the names it lists, with
// or without "user."; service should be stopped). It returns the removed keys.
func RecipeOptionsPrune(e *env.Env, known map[string]bool) []string {
	d := ReadJSONMap(paths.LemonadeRecipes)
	gone := staleOptionKeys(d, known)
	if len(gone) == 0 || e.O.DryRun {
		return gone
	}
	for _, k := range gone {
		delete(d, k)
	}
	writeJSONMap(e, paths.LemonadeRecipes, d, "lemonade:lemonade")
	return gone
}

// staleOptionKeys are the user.* keys of d whose model is not in known (sorted); other keys (registry models) stay.
func staleOptionKeys(d map[string]any, known map[string]bool) []string {
	var gone []string
	for k := range d {
		if strings.HasPrefix(k, "user.") && !known[k] && !known[strings.TrimPrefix(k, "user.")] {
			gone = append(gone, k)
		}
	}
	sort.Strings(gone)
	return gone
}

// RecipeOptionsDelete removes a model's options from recipe_options.json (service should be stopped).
func RecipeOptionsDelete(e *env.Env, key string) {
	if e.O.DryRun {
		sys.Dry("recipe options %s removed", key)
		return
	}
	d := ReadJSONMap(paths.LemonadeRecipes)
	if _, ok := d[key]; !ok {
		return
	}
	delete(d, key)
	writeJSONMap(e, paths.LemonadeRecipes, d, "lemonade:lemonade")
}

// RecipeOptionsSet merges per-model options into recipe_options.json (service should be stopped).
func RecipeOptionsSet(e *env.Env, key string, val map[string]any) {
	if e.O.DryRun {
		b, _ := json.Marshal(val)
		sys.Dry("recipe options %s = %s", key, b)
		return
	}
	d := ReadJSONMap(paths.LemonadeRecipes)
	d[key] = val
	writeJSONMap(e, paths.LemonadeRecipes, d, "lemonade:lemonade")
}

func ensureUserGroups() {
	if !sys.Quiet("id", "lemonade") {
		sys.Warn("user 'lemonade' does not exist yet (package not installed?)")
		return
	}
	groups := " " + sys.Out("id", "-nG", "lemonade") + " "
	for _, g := range []string{"render", "video"} {
		if sys.Quiet("getent", "group", g) && !strings.Contains(groups, " "+g+" ") {
			_ = sys.Run("usermod", "-aG", g, "lemonade")
		}
	}
}

func setupAPIKey(e *env.Env) {
	var key string
	switch e.O.APIKey {
	case "none":
		if e.O.Listen == "lan" {
			sys.Warn("Lemonade listens on the LAN without an API key. Anyone on the network can use it.")
		}
		return
	case "auto":
		if APIKey() != "" {
			sys.OK("API key already set")
			return
		}
		if e.O.Listen == "localhost" {
			sys.Info("listening on localhost only: no API key generated (listen: lan in setup generates one)")
			return
		}
		b := make([]byte, 24)
		_, _ = rand.Read(b)
		key = hex.EncodeToString(b)
	default:
		key = e.O.APIKey
	}
	if e.O.DryRun {
		sys.Dry("set LEMONADE_API_KEY in %s (not shown)", paths.LemonadeEnv)
		return
	}
	var keep []string
	for _, l := range strings.Split(sys.ReadFile(paths.LemonadeEnv), "\n") {
		if l != "" && !strings.HasPrefix(l, "LEMONADE_API_KEY=") {
			keep = append(keep, l)
		}
	}
	keep = append(keep, "LEMONADE_API_KEY="+key)
	if err := os.WriteFile(paths.LemonadeEnv, []byte(strings.Join(keep, "\n")+"\n"), 0640); err != nil {
		sys.Die("cannot write %s: %v", paths.LemonadeEnv, err)
	}
	sys.ChownName(paths.LemonadeEnv, "root:lemonade")
	_ = os.Chmod(paths.LemonadeEnv, 0640)
	sys.OK("API key written to %s (root:lemonade, mode 640). Read it with: sudo sed -n 's/^LEMONADE_API_KEY=//p' %s", paths.LemonadeEnv, paths.LemonadeEnv)
}

// installGPUOrderService: the binary itself is the boot helper (`llm-provision gpu-order`).
// Lemonade's own ROCm runtime. Without ROCM_PATH, Lemonade 2026.50.7 downloads a ROCm runtime for ONE GPU arch
// (for example the external GPU's) into its cache and puts it on LD_LIBRARY_PATH of every ROCm
// llama-server; on the iGPU (gfx1151) its rocBLAS fails ("Cannot read TensileLibrary.dat ... for GPU arch gfx1151")
// and llama-server dies. Our llama.cpp is built against the system ROCm (both archs), so lemond
// gets ROCM_PATH: Lemonade then takes the system ROCm as explicitly chosen and downloads nothing (Lemonade docs,
// guide/configuration/llamacpp.md "Reusing a System-Installed ROCm").
const (
	systemROCm   = "/opt/rocm"
	lemonadeROCm = "/var/cache/lemonade/bin" // therock-wheels/<arch>-<version>, therock/<arch>-<version>
)

// haveSystemROCm: the system ROCm that llama.cpp is built against is installed (Lemonade checks the same file).
func haveSystemROCm() bool { return sys.FileExists(systemROCm + "/lib/libamdhip64.so") }

// lemonadeROCmDirs are the ROCm runtimes Lemonade downloaded itself.
func lemonadeROCmDirs() []string {
	var l []string
	for _, d := range []string{"therock-wheels", "therock"} {
		if sys.IsDir(lemonadeROCm + "/" + d) {
			l = append(l, lemonadeROCm+"/"+d)
		}
	}
	return l
}

// VerifyROCm checks that the ROCm models use the system ROCm, not a runtime Lemonade downloaded.
func VerifyROCm(v *sys.Checker) {
	if !haveSystemROCm() {
		return
	}
	if l := lemonadeROCmDirs(); len(l) > 0 {
		v.Fail("Lemonade has its own ROCm runtime (%s); ROCm models on the iGPU fail with it (sudo llm-provision setup removes it)", strings.Join(l, ", "))
	} else {
		v.Pass("Lemonade uses the system ROCm (%s)", systemROCm)
	}
}

func installGPUOrderService(npu bool) {
	sys.WriteFile("/etc/systemd/system/llm-gpu-order.service", fmt.Sprintf(`[Unit]
Description=Order GPUs for Lemonade (gpu_first in the config file)
Before=lemond.service
After=systemd-modules-load.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=%s gpu-order

[Install]
WantedBy=multi-user.target
`, paths.BinPath), 0644, "")
	rocm := ""
	if haveSystemROCm() {
		rocm = "Environment=ROCM_PATH=" + systemROCm + "\n"
	}
	if npu { // FastFlowLM (NPU) keeps the model's weights in locked memory
		rocm += "LimitMEMLOCK=infinity\n"
	}
	sys.WriteFile("/etc/systemd/system/lemond.service.d/10-llm-provisioner.conf", `[Unit]
Wants=llm-gpu-order.service
After=llm-gpu-order.service

[Service]
EnvironmentFile=-`+paths.GPUOrderEnv+`
`+rocm, 0644, "")
	_ = sys.Run("systemctl", "daemon-reload")
	_ = sys.Run("systemctl", "enable", "llm-gpu-order.service")
	_ = sys.Run("systemctl", "restart", "llm-gpu-order.service") // write the order again; lemond is stopped here and reads it when setup starts it
}

// CmdGPUOrder writes the env file so the iGPU is device 0 for Vulkan and ROCm. Empty with one GPU.
func CmdGPUOrder(e *env.Env, outPath string) {
	if !e.O.DryRun {
		waitKFD(kfdWait, 250*time.Millisecond, amdGPUs, kfdGPUs)
	}
	lines := gpuOrderLines(e)
	if e.O.DryRun {
		sys.Dry("write %s:\n%s", outPath, strings.Join(lines, "\n"))
		return
	}
	sys.EnsureDirQuiet(filepath.Dir(outPath), 0755)
	content := ""
	if len(lines) > 0 {
		content = strings.Join(lines, "\n") + "\n"
	}
	if err := os.WriteFile(outPath, []byte(content), 0644); err != nil {
		sys.Die("cannot write %s: %v", outPath, err)
	}
	fmt.Print(content)
	cl := comfyui.EnvLines(e)
	cc := ""
	if len(cl) > 0 {
		cc = strings.Join(cl, "\n") + "\n"
	}
	_ = os.WriteFile(filepath.Join(filepath.Dir(outPath), "comfyui.env"), []byte(cc), 0644)
	if cc != "" {
		fmt.Print("comfyui: " + cc)
	}
}

// kfdWait is how long gpu-order waits at boot for every AMD GPU to appear to ROCm (KFD). amdgpu adds the GPUs to KFD
// a few seconds after the module loads; an order written before that has no ROCm line.
const kfdWait = 10 * time.Second

// amdGPUs counts the AMD GPUs on the PCI bus.
func amdGPUs() int {
	n := 0
	for _, g := range hw.ListGPUs() {
		if g.Vendor == "1002" {
			n++
		}
	}
	return n
}

// kfdGPUs counts the GPU nodes in the KFD topology (the CPU node has gfx_target_version 0).
func kfdGPUs() int {
	nodes, _ := filepath.Glob("/sys/class/kfd/kfd/topology/nodes/*")
	n := 0
	for _, d := range nodes {
		for _, x := range strings.Split(sys.ReadFile(d+"/properties"), "\n") {
			if f := strings.Fields(x); len(f) == 2 && f[0] == "gfx_target_version" && sys.Atoi(f[1]) != 0 {
				n++
			}
		}
	}
	return n
}

// waitKFD waits until KFD has as many GPUs as the PCI bus has AMD GPUs, at most limit. Only with two or more GPUs
// (one GPU needs no order). It returns false and warns when the limit ran out.
func waitKFD(limit, step time.Duration, pci, kfd func() int) bool {
	want := pci()
	if want < 2 {
		return true
	}
	for end := time.Now().Add(limit); ; time.Sleep(step) {
		got := kfd()
		if got >= want {
			return true
		}
		if time.Now().After(end) {
			sys.Warn("only %d of %d AMD GPUs visible to ROCm after %s: the ROCm order may be missing", got, want, limit)
			return false
		}
	}
}

func gpuOrderLines(e *env.Env) []string {
	gpus := hw.ListGPUs()
	igpu := ""
	for _, g := range gpus {
		if g.Vendor == "1002" {
			for _, id := range strings.Fields(e.O.IGPUIDs) {
				if g.Device == id {
					igpu = id
				}
			}
		}
	}
	if igpu == "" || len(gpus) < 2 {
		return nil
	}
	first := igpu // gpu_first: igpu (default) or egpu
	if e.O.GPUFirst == "egpu" {
		for _, g := range gpus {
			if g.Vendor == "1002" && g.Device != igpu {
				first = g.Device
				break
			}
		}
	}
	l := []string{"MESA_VK_DEVICE_SELECT=1002:" + first}
	// ROCm/HIP: indices follow the KFD GPU node order; put the chosen GPU first
	want, _ := strconv.ParseInt(first, 16, 64)
	nodes, _ := filepath.Glob("/sys/class/kfd/kfd/topology/nodes/*")
	sort.Slice(nodes, func(i, j int) bool { return sys.Atoi(filepath.Base(nodes[i])) < sys.Atoi(filepath.Base(nodes[j])) })
	idx, firstIdx := 0, -1
	var rest []string
	for _, n := range nodes {
		p := map[string]string{}
		for _, x := range strings.Split(sys.ReadFile(n+"/properties"), "\n") {
			if f := strings.Fields(x); len(f) == 2 {
				p[f[0]] = f[1]
			}
		}
		if sys.Atoi(p["gfx_target_version"]) == 0 {
			continue
		}
		if int64(sys.Atoi(p["device_id"])) == want && firstIdx < 0 {
			firstIdx = idx
		} else {
			rest = append(rest, strconv.Itoa(idx))
		}
		idx++
	}
	if firstIdx >= 0 {
		l = append(l, "HIP_VISIBLE_DEVICES="+strings.Join(append([]string{strconv.Itoa(firstIdx)}, rest...), ","))
	}
	return l
}

func setupEarlyOOMZram(e *env.Env) {
	if e.O.EarlyOOM {
		e.OS.PkgInstall("earlyoom")
		// -r 3600: report memory every hour only; the default 1 s report floods the journal.
		sys.WriteFile("/etc/default/earlyoom", "EARLYOOM_ARGS=\"-r 3600\"\n", 0644, "")
		_ = sys.Run("systemctl", "enable", "--now", "earlyoom")
	}
	if e.O.Zram {
		e.OS.ZramSetup()
	}
}

func Configure(e *env.Env) {
	sys.Step("Lemonade configuration")
	ensureUserGroups()
	setupAPIKey(e)
	Stop()
	setLoomGPU(e, e.HW.HaveDGPU)
	host := "localhost"
	if e.O.Listen == "lan" {
		host = "0.0.0.0"
	}
	pairs := []string{"host=" + host, "port=" + strconv.Itoa(e.O.Port), "global_timeout=14400", "max_loaded_models=" + MaxLoaded(), "broadcast=false", "extra_models_dir="}
	bin := e.LlamaBin
	if bin == "" {
		bin = paths.LlamaLink + "/llama-server"
	}
	if e.O.LlamaCpp != "none" && (sys.FileExists(bin) || e.O.DryRun) {
		pairs = append(pairs, "llamacpp.rocm_bin="+bin, "llamacpp.vulkan_bin="+bin)
	}
	ConfigSet(e, pairs...)
	installGPUOrderService(e.O.NPU)
	if haveSystemROCm() { // lemond is stopped: remove the ROCm runtimes it downloaded (a cache; see systemROCm)
		for _, d := range lemonadeROCmDirs() {
			sys.Info("removing Lemonade's own ROCm runtime %s (Lemonade uses the system ROCm)", d)
			_ = sys.Run("rm", "-rf", d)
		}
	}
	setupEarlyOOMZram(e)
	lemonadeStart()
	if WaitReady(e) {
		sys.OK("Lemonade is answering on port %d", e.O.Port)
	} else {
		sys.Warn("Lemonade did not answer within 90 s (journalctl -u lemond)")
	}
}

// MaxLoaded is the number of chat models Lemonade keeps loaded: 2 when the models run placed the helper next to the
// main model (state max_loaded_models), else 1.
func MaxLoaded() string {
	if n := sys.StateGet("max_loaded_models"); n == "2" {
		return n
	}
	return "1"
}

// ConfiguredLlamaBin returns the llama-server Lemonade uses (config.json llamacpp.rocm_bin), or "".
func ConfiguredLlamaBin() string {
	m := ReadJSONMap(paths.LemonadeConfig)
	if l, ok := m["llamacpp"].(map[string]any); ok {
		if s, ok := l["rocm_bin"].(string); ok && s != "" && s != "builtin" {
			return s
		}
		if s, ok := l["vulkan_bin"].(string); ok && s != "" && s != "builtin" {
			return s
		}
	}
	return ""
}

func LoadedModel(e *env.Env) string {
	b, err := lemonadeAPI(e, "/api/v1/health")
	if err != nil {
		return ""
	}
	var h struct {
		ModelLoaded string `json:"model_loaded"`
	}
	_ = json.Unmarshal(b, &h)
	return h.ModelLoaded
}

// Get reads a path of the local Lemonade API (with the API key).
func Get(e *env.Env, path string) ([]byte, error) { return lemonadeAPI(e, path) }

// oneShot: POSTs to Lemonade do not reuse a kept-alive connection. Lemonade closes the connection after a streamed
// answer; the next request sent on it in the same few milliseconds (the bench sends its next prompt at once) got
// "EOF" or "write: broken pipe" without reaching Lemonade (22 runs of one bench: 4096-token, cached and 32k
// prompts; lemond logged no request). Go retries such a request only when it is idempotent, never a POST.

// Post sends a JSON body to the local Lemonade API and returns the answer.
func Post(e *env.Env, path string, body any) ([]byte, error) {
	return PostWait(e, path, body, 60*time.Second)
}

// PostWait is Post with a longer wait for the answer (chat requests of llm-provision eval).
func PostWait(e *env.Env, path string, body any, wait time.Duration) ([]byte, error) {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d%s", e.O.Port, path), bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if k := APIKey(); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	req.Close = true // a new connection each time: see oneShot
	resp, err := (&http.Client{Timeout: wait}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out, err := readAll(resp)
	if resp.StatusCode >= 300 {
		return out, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return out, err
}

// PostStream sends a JSON body and calls line for every line of the streamed answer (server-sent events) as it
// arrives, so the caller can time it. An HTTP error returns the start of the body.
func PostStream(e *env.Env, path string, body any, wait time.Duration, line func(string)) error {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d%s", e.O.Port, path), bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if k := APIKey(); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	req.Close = true // oneShot
	resp, err := (&http.Client{Timeout: wait}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		out, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, sys.FirstLines(string(out), 3))
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line(sc.Text())
	}
	return sc.Err()
}

// MinRegisterVersion is the oldest Lemonade that can register model files by path (source local_path).
const MinRegisterVersion = "2026.50.2"

var versionRe = regexp.MustCompile(`\d+(\.\d+)+`)

// InstalledVersion returns the version of the lemonade command ("" when it is not installed or unreadable).
func InstalledVersion() string {
	if !sys.Have("lemonade") {
		return ""
	}
	return versionRe.FindString(sys.Out("lemonade", "--version"))
}

// CheckRegisterSupport returns an error when the installed Lemonade is known to be too old to register model
// files by path. An unreadable version is not an error (the register call reports it then).
func CheckRegisterSupport() error {
	v := InstalledVersion()
	if v != "" && sys.VersionLess(v, MinRegisterVersion) {
		return fmt.Errorf("Lemonade %s cannot register model files by path (needs %s or newer); update it first: sudo llm-provision setup, Update", v, MinRegisterVersion)
	}
	return nil
}
