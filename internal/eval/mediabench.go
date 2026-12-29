package eval

// The image and video bench (llm-provision bench <id> with an image or video model): seconds per image or clip,
// the first one (load and compile) apart, and ComfyUI's GPU memory. ComfyUI models run on each GPU in turn
// (ComfyUI is moved there and back), and so do Lemonade's sd-cpp and TheNoise models on every GPU they fit
// (TheNoise has one build at a time: models.TheNoiseUse switches it for each run, see mediaPlaces). The images and clips
// are kept (Files) so the quality can be judged: the bench measures speed only.

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/services/comfyui"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/services/models"
	"llm-provisioner/internal/sys"
)

// BenchMediaDir keeps the bench's images and clips, one folder per model.
var BenchMediaDir = paths.StateDir + "/bench/media"

// mediaPrompts are the fixed prompts: a portrait, text in the image, a scene, hands (what image models get
// wrong most often). Image i of a run uses prompt i, seed 1000+i, so runs compare like for like.
var mediaPrompts = []string{
	"A close-up portrait photo of an elderly fisherman with a weathered face and a grey beard, soft morning light, shallow depth of field",
	"A street sign on a brick wall that reads \"LEMONADE 13305\" in bold white letters, photo, daylight",
	"A small red cabin by a lake in autumn, mountains behind it, mist on the water, wide landscape photo",
	"Two hands holding a steaming cup of coffee on a wooden table, top view, natural light, detailed fingers",
}

var videoPrompt = "A paper boat floats down a narrow stream in a forest, sunlight through the leaves, the camera follows the boat slowly"

// splitMedia separates the image and video models among the ids (installed ones) from the rest.
func splitMedia(e *env.Env, ids []string) (media []config.Model, rest []string) {
	if len(ids) > 0 && len(e.O.Catalog) == 0 {
		config.LoadCatalog(e.O)
	}
	for _, id := range ids {
		m, ok := findModel(e, id)
		if ok && m.Media() {
			if !m.Install {
				sys.Die("%s is not installed (sudo llm-provision models)", id)
			}
			media = append(media, m)
			continue
		}
		rest = append(rest, id)
	}
	return media, rest
}

func findModel(e *env.Env, id string) (config.Model, bool) {
	for _, m := range e.O.Catalog {
		if m.ID == id {
			return m, true
		}
	}
	return config.Model{}, false
}

// runMediaBench measures each model and saves its bench: block.
func runMediaBench(e *env.Env, list []config.Model) {
	sys.Step("Benchmark of image and video models: the first %s (load and compile), then %d more with fixed prompts and seeds", "image or clip", config.BenchImages)
	if e.O.DryRun {
		for _, m := range list {
			fmt.Printf("  %-34s %s\n", m.ID, strings.Join(mediaPlaces(e, m), ", "))
		}
		sys.Dry("write the bench: block of each model in %s; images in %s/<id>/", e.O.ConfigFile, BenchMediaDir)
		return
	}
	sys.NeedRoot("bench")
	if p := models.EvalRunning(); p != "" {
		sys.Die("eval, perplexity or bench is already running (%s)", p)
	}
	if models.ApplyRunning() {
		sys.Die("models --apply is running (%s): run bench when it is done", paths.ApplyMark)
	}
	defer func() { // TheNoise's build, ComfyUI back on the GPU it starts on (comfyui_gpu), the helpers loaded again
		if theNoiseMoved {
			_, _ = lemonade.Post(e, "/api/v1/unload", map[string]any{})
			if _, err := models.TheNoiseUse(e, models.TheNoiseGPU(e)); err != nil {
				sys.Warn("TheNoise not set back to the %s: %v", models.TheNoiseGPU(e), err)
			}
		}
		if _, err := comfyui.UseGPU(e, e.O.ComfyUIGPU); err != nil {
			sys.Warn("ComfyUI not moved back: %v", err)
		}
		if err := models.PinHelper(e); err != nil {
			sys.Warn("helper not pinned again: %v", err)
		}
	}()
	for i, m := range list {
		_ = os.WriteFile(paths.EvalProgress, []byte(fmt.Sprintf("%d\n%d of %d: %s, image bench (since %s)\n", os.Getpid(), i+1, len(list), m.ID, time.Now().Format("15:04"))), 0644)
		models.WaitHelperIdle() // llm-helper may be loading models right now
		t0 := time.Now()
		r := config.BenchResult{Date: time.Now().Format("2006-01-02"), Method: "media"}
		_, _ = lemonade.Post(e, "/api/v1/unload", map[string]any{}) // the helpers leave the GPU too
		for _, where := range mediaPlaces(e, m) {
			var res config.MediaBench
			var err error
			if m.Comfy() {
				res, err = benchComfy(e, m, where)
			} else {
				res, err = benchLemonade(e, m, where)
			}
			if err != nil {
				sys.Warn("[%s] %s: %v", m.ID, where, err)
				res.Notes = strings.TrimPrefix(res.Notes+"; "+err.Error(), "; ")
			}
			res.Where = where
			r.Media = append(r.Media, res)
			if res.Seconds > 0 {
				st := ""
				if res.Steps > 0 {
					st = fmt.Sprintf(", %d steps", res.Steps)
				}
				fmt.Printf("    %-9s first %6.1f s, then %6.1f s each (%s%s)%s; files: %s\n", where, res.FirstS, res.Seconds, res.Size, st,
					map[bool]string{true: fmt.Sprintf(", GPU memory %.1f GiB", res.VRAMGiB), false: ""}[res.VRAMGiB > 0], res.Files)
			}
		}
		os.Remove(paths.EvalProgress)
		r.Minutes = int(time.Since(t0).Minutes() + 0.5)
		ok := false
		for _, x := range r.Media {
			ok = ok || x.Seconds > 0
		}
		if !ok {
			sys.Warn("[%s] no result (not saved)", m.ID)
			continue
		}
		config.SaveBench(e.O, m.ID, r)
		sys.OK("[%s] measured (%d min)", m.ID, r.Minutes)
	}
}

// mediaPlaces are where a model is measured: each GPU for a ComfyUI model, its engine for a Lemonade one.
func mediaPlaces(e *env.Env, m config.Model) []string {
	if !e.HW.HaveDGPU {
		return []string{"igpu"}
	}
	switch {
	case m.Recipe == "thenoise": // one build at a time: the bench switches it for each run (TheNoiseUse)
		if models.LimitGPU(e, m) == "igpu" {
			return []string{"igpu"}
		}
		return []string{"egpu", "igpu"}
	case m.Comfy(), m.Recipe == "sd-cpp":
		return []string{"egpu", "igpu"}
	}
	return []string{m.Recipe}
}

// genDefaults are a model's size, steps, guidance and video length (catalog generation:, else safe defaults).
func genDefaults(m config.Model) config.Generation {
	g := config.Generation{Width: 1024, Height: 1024, Steps: 8, CFG: 1, Frames: 33, FPS: 24}
	if x := m.Generation; x != nil {
		if x.Width > 0 {
			g.Width, g.Height = x.Width, x.Height
		}
		if x.Steps > 0 {
			g.Steps = x.Steps
		}
		if x.CFG > 0 {
			g.CFG = x.CFG
		}
		if x.Frames > 0 {
			g.Frames = x.Frames
		}
		if x.FPS > 0 {
			g.FPS = x.FPS
		}
		g.Negative = x.Negative
	}
	return g
}

// benchComfy runs a ComfyUI model on one GPU: ComfyUI is moved there, then the first job and BenchImages more.
func benchComfy(e *env.Env, m config.Model, where string) (r config.MediaBench, err error) {
	if !e.O.ComfyUI {
		return r, fmt.Errorf("ComfyUI is off (setup, Optional)")
	}
	if _, err = comfyui.UseGPU(e, where); err != nil { // restart on demand, as for the image MCP server
		return r, err
	}
	var w []byte
	w, err = os.ReadFile(filepath.Join(comfyui.WorkflowDir, m.ID+".json"))
	if err != nil {
		return r, fmt.Errorf("no workflow (run sudo llm-provision models --apply): %v", err)
	}
	g := genDefaults(m)
	r.Steps, r.Size = g.Steps, fmt.Sprintf("%dx%d", g.Width, g.Height)
	if m.Type == "video" {
		r.Size += fmt.Sprintf("x%d", g.Frames)
	}
	dir := filepath.Join(BenchMediaDir, m.ID)
	sys.EnsureDir(0755, "", dir)
	r.Files = dir
	stop := make(chan struct{})
	peak := 0.0
	go func() { // ComfyUI's GPU memory while it works
		for {
			select {
			case <-stop:
				return
			case <-time.After(500 * time.Millisecond):
				if v := comfyui.VRAMUsedGiB(); v > peak {
					peak = v
				}
			}
		}
	}()
	defer func() { close(stop); r.VRAMGiB = round1(peak) }() // r is the named result: the peak goes into it
	timeout := 15 * time.Minute
	if m.Type == "video" {
		timeout = time.Hour
	}
	n := config.BenchImages + 1
	if m.Type == "video" {
		n = 2 // a clip takes minutes: the first and one more
	}
	var total float64
	for i := 0; i < n; i++ {
		prompt := mediaPrompts[i%len(mediaPrompts)]
		if m.Type == "video" {
			prompt = videoPrompt
		}
		job := comfyui.Fill(w, map[string]any{"prompt": prompt, "negative": g.Negative, "seed": 1000 + i, "width": g.Width,
			"height": g.Height, "steps": g.Steps, "cfg": g.CFG, "frames": g.Frames, "fps": g.FPS,
			"prefix": fmt.Sprintf("llm-bench/%s/%s-%d", m.ID, where, i)})
		if l := comfyui.Missing(job); len(l) > 0 {
			return r, fmt.Errorf("the workflow has unfilled values: %v", l)
		}
		t := time.Now()
		id, err := comfyui.Queue(job)
		if err != nil {
			return r, err
		}
		out, err := comfyui.Wait(id, timeout)
		if err != nil {
			return r, err
		}
		s := time.Since(t).Seconds()
		for _, o := range out {
			_ = sys.Run("cp", o.Path, filepath.Join(dir, o.Name)) // the name starts with the GPU (prefix)
		}
		if i == 0 {
			r.FirstS = round1(s)
			continue
		}
		total += s
		r.Seconds = round1(total / float64(i))
	}
	if err := comfyui.Free(); err != nil {
		r.Notes = "free: " + err.Error()
	}
	return r, nil
}

// theNoiseMoved: the bench switched TheNoise's build (set back at the end).
var theNoiseMoved bool

// benchLemonade runs a model of Lemonade's image engines through Lemonade's API.
func benchLemonade(e *env.Env, m config.Model, where string) (config.MediaBench, error) {
	var r config.MediaBench
	if !lemonade.Active() {
		return r, fmt.Errorf("lemond is not running")
	}
	if m.Recipe == "thenoise" && e.HW.HaveDGPU { // TheNoise's build for this GPU, then the model loaded on it
		_, _ = lemonade.Post(e, "/api/v1/unload", map[string]any{})
		theNoiseMoved = true
		dev, err := models.TheNoiseUse(e, where)
		if err != nil {
			return r, err
		}
		if b, err := lemonade.PostWait(e, "/api/v1/load", map[string]any{"model_name": m.Pull, "thenoise_device": dev}, 15*time.Minute); err != nil {
			return r, fmt.Errorf("load on %s (%s): %v: %s", where, dev, err, sys.FirstLines(string(b), 2))
		}
	}
	if m.Recipe == "sd-cpp" && e.HW.HaveDGPU { // load it on this GPU (its own options file entry stays as it is)
		dev := models.SDCPPDevice(e, where)
		if b, err := lemonade.PostWait(e, "/api/v1/load", map[string]any{"model_name": m.Pull, "sd-cpp_device": dev}, 15*time.Minute); err != nil {
			return r, fmt.Errorf("load on %s (%s): %v: %s", where, dev, err, sys.FirstLines(string(b), 2))
		}
	}
	dir := filepath.Join(BenchMediaDir, m.ID)
	sys.EnsureDir(0755, "", dir)
	r.Files = dir
	g := genDefaults(m)
	n := config.BenchImages + 1
	if m.Type == "video" {
		n = 2
	}
	var total float64
	for i := 0; i < n; i++ {
		t := time.Now()
		var err error
		if m.Type == "video" {
			err = lemonadeVideo(e, m, videoPrompt, 1000+i, filepath.Join(dir, fmt.Sprintf("%s-%s-%d.mp4", m.Recipe, where, i)))
		} else {
			err = lemonadeImage(e, m, mediaPrompts[i%len(mediaPrompts)], 1000+i, filepath.Join(dir, fmt.Sprintf("%s-%s-%d.png", m.Recipe, where, i)))
		}
		if err != nil {
			return r, err
		}
		s := time.Since(t).Seconds()
		if i == 0 {
			r.FirstS = round1(s)
			continue
		}
		total += s
		r.Seconds = round1(total / float64(i))
	}
	r.Size = "model default"
	_ = g
	_, _ = lemonade.Post(e, "/api/v1/unload", map[string]any{"model_name": m.Pull})
	return r, nil
}

func lemonadeImage(e *env.Env, m config.Model, prompt string, seed int, file string) error {
	b, err := lemonade.PostWait(e, "/api/v1/images/generations", map[string]any{"model": m.Pull, "prompt": prompt, "seed": seed,
		"n": 1, "response_format": "b64_json"}, 20*time.Minute)
	if err != nil {
		return fmt.Errorf("images/generations: %v: %s", err, sys.FirstLines(string(b), 3))
	}
	var r struct {
		Data []struct {
			B64 string `json:"b64_json"`
		} `json:"data"`
	}
	if json.Unmarshal(b, &r) != nil || len(r.Data) == 0 {
		return fmt.Errorf("images/generations: no image in the answer: %s", sys.FirstLines(string(b), 3))
	}
	img, err := base64.StdEncoding.DecodeString(r.Data[0].B64)
	if err != nil {
		return fmt.Errorf("image: %v", err)
	}
	return os.WriteFile(file, img, 0644)
}

// lemonadeVideo runs one clip as Lemonade's asynchronous video job (POST /videos, GET /videos/<id> until it is
// done, GET /videos/<id>/content).
func lemonadeVideo(e *env.Env, m config.Model, prompt string, seed int, file string) error {
	b, err := lemonade.PostWait(e, "/api/v1/videos", map[string]any{"model": m.Pull, "prompt": prompt, "seed": seed}, 10*time.Minute)
	if err != nil {
		return fmt.Errorf("videos: %v: %s", err, sys.FirstLines(string(b), 3))
	}
	var job struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Error  any    `json:"error"`
	}
	if json.Unmarshal(b, &job) != nil || job.ID == "" {
		return fmt.Errorf("videos: no job id: %s", sys.FirstLines(string(b), 3))
	}
	for end := time.Now().Add(time.Hour); time.Now().Before(end); time.Sleep(3 * time.Second) {
		b, err = lemonade.Get(e, "/api/v1/videos/"+job.ID)
		if err != nil || json.Unmarshal(b, &job) != nil {
			continue
		}
		switch job.Status {
		case "completed", "succeeded":
			c, err := lemonade.Get(e, "/api/v1/videos/"+job.ID+"/content")
			if err != nil {
				return fmt.Errorf("video content: %v", err)
			}
			return os.WriteFile(file, c, 0644)
		case "failed", "error", "cancelled":
			return fmt.Errorf("video job %s: %v", job.Status, job.Error)
		}
	}
	return fmt.Errorf("video job: no result after an hour")
}

func round1(x float64) float64 { return float64(int(x*10+0.5)) / 10 }
