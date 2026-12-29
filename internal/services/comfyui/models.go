package comfyui

// Image and video models ComfyUI runs: their model folders on the system and data disk, the built-in API
// workflows (written per installed model into api-workflows/ with the model's files filled in), and the small
// client of ComfyUI's HTTP API the bench and llm-helper use (queue a workflow, wait for it, free the GPU).

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/storage"
	"llm-provisioner/internal/sys"
)

//go:embed workflows/*.json
var workflowFS embed.FS

// Folders below a models root that ComfyUI reads (extra_model_paths.yaml lists each).
var Folders = strings.Fields(comfyModelSD + " latent_upscale_models model_patches")

// API is ComfyUI's address; WorkflowDir and OutputDir the folders the workflows and the results are in (variables
// so tests can point them elsewhere).
var (
	API         = fmt.Sprintf("http://127.0.0.1:%d", comfyPort)
	WorkflowDir = comfyBase + "/api-workflows"
	OutputDir   = comfyBase + "/output"
)

// ModelsRoot is the ComfyUI models folder of a disk: system = /var/cache/models/comfyui, data = <data disk models
// folder>/comfyui.
func ModelsRoot(e *env.Env, disk string) (string, error) {
	switch disk {
	case "", "system":
		return comfyModels, nil
	case "data":
		if e.O.DataDisk == "none" || e.O.DataDisk == "ask" || e.O.DataDisk == "" {
			return "", fmt.Errorf("disk: data, but no second disk is set up (data_disk is none)")
		}
		return storage.ModelsDir(e) + "/comfyui", nil
	}
	return "", fmt.Errorf("disk must be system or data (got %q)", disk)
}

// extraPaths is extra_model_paths.yaml: the system disk's folders, and the data disk's when there is one.
func extraPaths(e *env.Env) string {
	var y strings.Builder
	y.WriteString("# Managed by llm-provision: shared model folders for ComfyUI.\n")
	for _, d := range []string{"system", "data"} {
		r, err := ModelsRoot(e, d)
		if err != nil {
			continue
		}
		fmt.Fprintf(&y, "llm_provisioner_%s:\n  base_path: %s\n", d, r)
		for _, sd := range Folders {
			fmt.Fprintf(&y, "  %s: %s/\n", sd, sd)
		}
	}
	return y.String()
}

// Workflows are the names of the built-in workflows.
func Workflows() []string {
	l, _ := workflowFS.ReadDir("workflows")
	var out []string
	for _, f := range l {
		out = append(out, strings.TrimSuffix(f.Name(), ".json"))
	}
	return out
}

var fileTok = regexp.MustCompile(`"\{\{file:([a-z_]+)(?:#(\d+))?\}\}"`)

// Render is a built-in workflow with the model's files filled in: "{{file:<folder>}}" is the first file of the
// model in that ComfyUI folder, "{{file:<folder>#2}}" the second (paths relative to the folder, as ComfyUI's
// loaders list them). The request placeholders ({{prompt}}, {{seed}} ...) stay for Fill.
func Render(name string, files map[string][]string) ([]byte, error) {
	b, err := workflowFS.ReadFile("workflows/" + name + ".json")
	if err != nil {
		return nil, fmt.Errorf("no built-in workflow %q (there are: %s)", name, strings.Join(Workflows(), ", "))
	}
	var bad error
	out := fileTok.ReplaceAllFunc(b, func(m []byte) []byte {
		g := fileTok.FindSubmatch(m)
		dir, n := string(g[1]), 1
		if len(g[2]) > 0 {
			n, _ = strconv.Atoi(string(g[2]))
		}
		l := files[dir]
		if n < 1 || n > len(l) {
			bad = fmt.Errorf("workflow %s needs file %d in %s/, the model has %d there", name, n, dir, len(l))
			return m
		}
		q, _ := json.Marshal(l[n-1])
		return q
	})
	return out, bad
}

// Fill puts a request's values into a rendered workflow: a number value replaces "{{key}}" with its quotes, a text
// value is written as a JSON string. Keys without a value stay as they are (Missing lists them).
func Fill(w []byte, vals map[string]any) []byte {
	for k, v := range vals {
		var rep []byte
		switch x := v.(type) {
		case string:
			rep, _ = json.Marshal(x)
		default:
			rep, _ = json.Marshal(x)
		}
		w = bytes.ReplaceAll(w, []byte(`"{{`+k+`}}"`), rep)
	}
	return w
}

var anyTok = regexp.MustCompile(`"\{\{([a-z_:#0-9]+)\}\}"`)

// Missing are the placeholders a workflow still has.
func Missing(w []byte) []string {
	var l []string
	for _, m := range anyTok.FindAllSubmatch(w, -1) {
		l = append(l, string(m[1]))
	}
	return l
}

// IndexEntry is one installed ComfyUI model in api-workflows/index.json (read by the image MCP server).
type IndexEntry struct {
	ID          string  `json:"id"`
	Type        string  `json:"type"` // image | video
	Default     bool    `json:"default"`
	Description string  `json:"description,omitempty"`
	Width       int     `json:"width,omitempty"`
	Height      int     `json:"height,omitempty"`
	Steps       int     `json:"steps,omitempty"`
	CFG         float64 `json:"cfg,omitempty"`
	Frames      int     `json:"frames,omitempty"`
	FPS         int     `json:"fps,omitempty"`
	Negative    string  `json:"negative,omitempty"`
	GPU         string  `json:"gpu,omitempty"` // igpu | egpu: ComfyUI moves there for this model (UseGPU); "" = where it runs
}

// WriteWorkflow writes one model's rendered workflow (api-workflows/<id>.json).
func WriteWorkflow(e *env.Env, id string, w []byte) {
	if e.O.DryRun {
		sys.Dry("write %s/%s.json", WorkflowDir, id)
		return
	}
	sys.EnsureDir(0755, comfyUser+":"+comfyUser, WorkflowDir)
	sys.WriteFile(filepath.Join(WorkflowDir, id+".json"), string(w), 0644, "")
}

// RemoveWorkflow deletes a model's workflow.
func RemoveWorkflow(e *env.Env, id string) {
	if !e.O.DryRun {
		_ = os.Remove(filepath.Join(WorkflowDir, id+".json"))
	}
}

// WriteIndex writes api-workflows/index.json: the installed models (the first image model is the default when none
// is marked).
func WriteIndex(e *env.Env, l []IndexEntry) {
	sort.SliceStable(l, func(i, j int) bool { return l[i].Type < l[j].Type })
	hasDef := map[string]bool{}
	for _, x := range l {
		if x.Default {
			hasDef[x.Type] = true
		}
	}
	for i := range l {
		if !hasDef[l[i].Type] {
			l[i].Default, hasDef[l[i].Type] = true, true
		}
	}
	b, _ := json.MarshalIndent(l, "", " ")
	if e.O.DryRun {
		sys.Dry("write %s/index.json (%d models)", WorkflowDir, len(l))
		return
	}
	sys.EnsureDir(0755, comfyUser+":"+comfyUser, WorkflowDir)
	sys.WriteFile(filepath.Join(WorkflowDir, "index.json"), string(b)+"\n", 0644, "")
}

// ---- ComfyUI's API --------------------------------------------------------------------------------------------

var httpc = &http.Client{Timeout: 60 * time.Second}

func post(path string, body any) ([]byte, error) {
	b, _ := json.Marshal(body)
	r, err := httpc.Post(API+path, "application/json", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r.Body)
	if r.StatusCode >= 300 {
		return buf.Bytes(), fmt.Errorf("ComfyUI %s: HTTP %d: %s", path, r.StatusCode, sys.FirstLines(buf.String(), 3))
	}
	return buf.Bytes(), nil
}

func get(path string) ([]byte, error) {
	r, err := httpc.Get(API + path)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r.Body)
	if r.StatusCode >= 300 {
		return nil, fmt.Errorf("ComfyUI %s: HTTP %d", path, r.StatusCode)
	}
	return buf.Bytes(), nil
}

// Up: ComfyUI answers.
func Up() bool { _, err := get("/system_stats"); return err == nil }

// Queue sends a filled workflow to ComfyUI and returns its prompt id.
func Queue(w []byte) (string, error) {
	var wf map[string]any
	if err := json.Unmarshal(w, &wf); err != nil {
		return "", fmt.Errorf("workflow: %v", err)
	}
	b, err := post("/prompt", map[string]any{"prompt": wf, "client_id": "llm-provision-" + strconv.Itoa(rand.Int())})
	if err != nil {
		return "", err
	}
	var r struct {
		ID string `json:"prompt_id"`
	}
	if json.Unmarshal(b, &r) != nil || r.ID == "" {
		return "", fmt.Errorf("ComfyUI did not queue the workflow: %s", sys.FirstLines(string(b), 3))
	}
	return r.ID, nil
}

// Output is one file a workflow made (below OutputDir).
type Output struct{ Name, Subfolder, Path string }

// Wait waits for a queued prompt and returns its files (ComfyUI's error when it failed).
func Wait(id string, timeout time.Duration) ([]Output, error) {
	end := time.Now().Add(timeout)
	for time.Now().Before(end) {
		b, err := get("/history/" + id)
		if err == nil {
			var h map[string]struct {
				Status struct {
					Status    string  `json:"status_str"`
					Completed bool    `json:"completed"`
					Messages  [][]any `json:"messages"`
				} `json:"status"`
				Outputs map[string]map[string]any `json:"outputs"`
			}
			if json.Unmarshal(b, &h) == nil {
				if x, ok := h[id]; ok {
					if x.Status.Status == "error" {
						return nil, fmt.Errorf("ComfyUI: %s", errText(x.Status.Messages))
					}
					if x.Status.Completed {
						return outputs(x.Outputs), nil
					}
				}
			}
		}
		time.Sleep(time.Second)
	}
	return nil, fmt.Errorf("no result after %s", timeout)
}

// errText is the execution_error message of a history entry.
func errText(msgs [][]any) string {
	for _, m := range msgs {
		if len(m) == 2 && m[0] == "execution_error" {
			if d, ok := m[1].(map[string]any); ok {
				return fmt.Sprintf("%v in %v: %v", d["exception_type"], d["node_type"], d["exception_message"])
			}
		}
	}
	return "the workflow failed"
}

func outputs(o map[string]map[string]any) []Output {
	var l []Output
	for _, node := range o {
		for _, key := range []string{"images", "gifs", "videos", "video"} {
			arr, _ := node[key].([]any)
			for _, it := range arr {
				f, _ := it.(map[string]any)
				name, _ := f["filename"].(string)
				sub, _ := f["subfolder"].(string)
				if t, _ := f["type"].(string); name == "" || (t != "" && t != "output") {
					continue
				}
				l = append(l, Output{name, sub, filepath.Join(OutputDir, sub, name)})
			}
		}
	}
	sort.Slice(l, func(i, j int) bool { return l[i].Path < l[j].Path })
	return l
}

// Busy: ComfyUI has a workflow running or waiting.
func Busy() bool {
	b, err := get("/queue")
	if err != nil {
		return false
	}
	var q struct {
		Running []any `json:"queue_running"`
		Pending []any `json:"queue_pending"`
	}
	return json.Unmarshal(b, &q) == nil && len(q.Running)+len(q.Pending) > 0
}

// Free unloads ComfyUI's models and frees the GPU memory it holds.
func Free() error {
	_, err := post("/free", map[string]any{"unload_models": true, "free_memory": true})
	return err
}

// VRAMUsedGiB is the GPU memory ComfyUI's device uses now (system_stats: total - free), 0 when unknown.
func VRAMUsedGiB() float64 {
	b, err := get("/system_stats")
	if err != nil {
		return 0
	}
	var s struct {
		Devices []struct {
			Total float64 `json:"vram_total"`
			Free  float64 `json:"vram_free"`
		} `json:"devices"`
	}
	if json.Unmarshal(b, &s) != nil || len(s.Devices) == 0 {
		return 0
	}
	return (s.Devices[0].Total - s.Devices[0].Free) / (1 << 30)
}

// GPUChoices are the values of comfyui_gpu.
var GPUChoices = []string{"auto", "igpu", "egpu"}

// SwitchGPU moves ComfyUI to another GPU: the setting (saved in the config file), the boot-time GPU choice
// (gpu-order writes comfyui.env) and a restart of comfyui (ComfyUI keeps no state that matters: the queue is
// lost, models load again on the next request). It returns the GPU ComfyUI now uses.
func SwitchGPU(e *env.Env, want string) (string, error) {
	if !sys.ContainsStr(GPUChoices, want) {
		return "", fmt.Errorf("the GPU is one of %s (got %q)", strings.Join(GPUChoices, ", "), want)
	}
	if !sys.FileExists(comfyUnit) {
		return "", fmt.Errorf("ComfyUI is not installed (sudo llm-provision setup, Optional)")
	}
	e.O.ComfyUIGPU = want
	_, which := HIPIndex(e)
	if e.O.DryRun {
		sys.Dry("comfyui_gpu: %s in %s; gpu-order; systemctl restart comfyui (GPU: %s)", want, e.O.ConfigFile, which)
		return which, nil
	}
	config.SaveQuiet(e.O) // gpu-order reads the GPU choice from the config file
	if err := sys.Run(paths.BinPath, "gpu-order"); err != nil {
		return which, fmt.Errorf("gpu-order: %v", err)
	}
	if err := sys.Run("systemctl", "restart", "comfyui.service"); err != nil {
		return which, fmt.Errorf("restart comfyui: %v", err)
	}
	return which, nil
}

// GPUNow is the GPU ComfyUI runs on now (else the one it is set to use), for the menus ("external GPU (gfx1201)").
func GPUNow(e *env.Env) string {
	want := CurrentGPU()
	if want == "" {
		want = e.O.ComfyUIGPU
	}
	_, which := HIPIndexFor(e, want)
	return strings.Replace(strings.Replace(which, "egpu", "external GPU", 1), "igpu", "iGPU", 1)
}

// GPUFile names the GPU ComfyUI runs on now (igpu | egpu), next to comfyui.env: written by gpu-order at boot (the
// comfyui_gpu setting) and by UseGPU when a model asks for the other GPU (the image MCP server, the bench).
const GPUFile = "/run/llm-provisioner/comfyui.gpu"

// Resolve is igpu or egpu for a GPU choice: auto (or "") = the external GPU when there is one, else the iGPU.
func Resolve(e *env.Env, want string) string {
	if want == "igpu" || want == "egpu" {
		if want == "egpu" && !e.HW.HaveDGPU {
			return "igpu"
		}
		return want
	}
	if e.HW.HaveDGPU {
		return "egpu"
	}
	return "igpu"
}

// CurrentGPU is the GPU ComfyUI runs on now ("" = not known: GPUFile missing).
func CurrentGPU() string { return strings.TrimSpace(sys.ReadFile(GPUFile)) }

// writeGPU writes comfyui.env and GPUFile for a resolved GPU; it returns the HIP index.
func writeGPU(e *env.Env, gpu string) (string, error) {
	idx, _ := HIPIndexFor(e, gpu)
	if idx == "" {
		return "", fmt.Errorf("the %s is not found in KFD", gpu)
	}
	sys.EnsureDirQuiet(filepath.Dir(comfyEnv), 0755)
	if err := os.WriteFile(comfyEnv, []byte("HIP_VISIBLE_DEVICES="+idx+"\n"), 0644); err != nil {
		return "", err
	}
	return idx, os.WriteFile(GPUFile, []byte(gpu+"\n"), 0644)
}

// UseGPU moves ComfyUI to a GPU for now (restart on demand; the comfyui_gpu setting stays as it is): it waits until
// ComfyUI has no job, writes comfyui.env, restarts comfyui and waits until it answers. Nothing happens when ComfyUI
// already runs there. Root only (`llm-provision comfyui use`; the image MCP server calls it through sudo).
func UseGPU(e *env.Env, want string) (string, error) {
	gpu := Resolve(e, want)
	if CurrentGPU() == gpu && Up() {
		return gpu, nil
	}
	if e.O.DryRun {
		sys.Dry("comfyui.env for the %s; systemctl restart comfyui", gpu)
		return gpu, nil
	}
	for end := time.Now().Add(30 * time.Minute); Busy() && time.Now().Before(end); { // never under a running job
		time.Sleep(2 * time.Second)
	}
	if _, err := writeGPU(e, gpu); err != nil {
		return gpu, err
	}
	if err := sys.Run("systemctl", "restart", "comfyui.service"); err != nil {
		return gpu, fmt.Errorf("restart comfyui: %v", err)
	}
	for i := 0; i < 120 && !Up(); i++ {
		time.Sleep(time.Second)
	}
	if !Up() {
		return gpu, fmt.Errorf("ComfyUI does not answer after the restart on the %s", gpu)
	}
	return gpu, nil
}
