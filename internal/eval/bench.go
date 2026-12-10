package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/services/models"
	"llm-provisioner/internal/sys"
)

// `llm-provision bench`: llama.cpp's llama-bench on the model's GGUF file, once on ROCm and once on Vulkan (one
// repetition of a BenchPrompt-token prompt and benchGen generated tokens; Lemonade's models are unloaded first).
// The fastest backend (least time for config.BenchPrompt prompt + config.BenchAnswer generated tokens) becomes the
// model's backend unless the user chose one in the models menu.
const benchGen = 128

// benchArgs are the parts of the model's Lemonade arguments llama-bench understands too (how the file is loaded).
func benchArgs(args string) []string {
	f := strings.Fields(args)
	var out []string
	for i := 0; i+1 < len(f); i++ {
		switch f[i] {
		case "-lm", "--load-mode", "-lzm", "--lazy-mode":
			out = append(out, f[i], f[i+1])
			i++
		}
	}
	return out
}

// ParseBench reads llama-bench's JSON output: prompt and generation speed (tokens/s).
func ParseBench(out string) (pp, tg float64, ok bool) {
	i := strings.Index(out, "[")
	if i < 0 {
		return 0, 0, false
	}
	var rows []struct {
		NPrompt int     `json:"n_prompt"`
		NGen    int     `json:"n_gen"`
		AvgTS   float64 `json:"avg_ts"`
	}
	if err := json.Unmarshal([]byte(out[i:strings.LastIndex(out, "]")+1]), &rows); err != nil {
		return 0, 0, false
	}
	for _, r := range rows {
		switch {
		case r.NPrompt > 0 && r.NGen == 0:
			pp = r.AvgTS
		case r.NGen > 0 && r.NPrompt == 0:
			tg = r.AvgTS
		}
	}
	return pp, tg, pp > 0 && tg > 0
}

// bench runs llama-bench once on one device.
func bench(bin, gguf, dev string, extra []string) (pp, tg float64, out string, err error) {
	args := append([]string{"-m", gguf, "-p", strconv.Itoa(config.BenchPrompt), "-n", strconv.Itoa(benchGen), "-r", "1",
		"-fa", "on", "-ngl", "999", "-dev", dev, "-o", "json"}, extra...)
	c := exec.Command(bin, args...)
	c.Env = append(os.Environ(), gpuOrderEnv()...)
	var stdout, stderr strings.Builder
	c.Stdout, c.Stderr = &stdout, &stderr
	err = c.Run()
	out = stdout.String() + "\n" + stderr.String()
	if err != nil {
		return 0, 0, out, fmt.Errorf("llama-bench on %s failed: %v", dev, err)
	}
	pp, tg, ok := ParseBench(stdout.String())
	if !ok {
		return 0, 0, out, fmt.Errorf("no result in the llama-bench output on %s", dev)
	}
	return pp, tg, out, nil
}

// RunBench is `llm-provision bench [model id ...]`: every installed llama.cpp chat model when no id is given.
func RunBench(e *env.Env, ids []string) {
	sys.Step("Benchmark (llama-bench, ROCm and Vulkan: %d-token prompt, %d generated tokens, one run each)", config.BenchPrompt, benchGen)
	var list []config.Model
	for _, m := range pickModels(e, ids) {
		if models.MainFile(m) == "" {
			if len(ids) > 0 {
				sys.Warn("[%s] not a llama.cpp model with a GGUF file on disk: skipped", m.ID)
			}
			continue
		}
		list = append(list, m)
	}
	bin := paths.LlamaLink + "/llama-bench"
	fmt.Printf("  Models: %s\n  %s. Fastest = least time for %d prompt + %d generated tokens.\n", strings.Join(idsOf(list), ", "), bin, config.BenchPrompt, config.BenchAnswer)
	if e.O.DryRun {
		for _, m := range list {
			r, v, why := models.BenchDevices(e, m)
			fmt.Printf("  %-22s ROCm %s, Vulkan %s %s\n", m.ID, sys.OrStr(r, "-"), v, why)
		}
		sys.Dry("write the bench: block of each model in %s; models whose fastest backend changes get new Lemonade options", e.O.ConfigFile)
		return
	}
	sys.NeedRoot("bench")
	if !sys.FileExists(bin) {
		sys.Die("%s is missing (sudo llm-provision setup builds llama.cpp)", bin)
	}
	if p := models.EvalRunning(); p != "" {
		sys.Die("eval, perplexity or bench is already running (%s)", p)
	}
	defer os.Remove(paths.EvalProgress)
	var changed []config.Model
	defer func() {
		models.RewriteOptions(e, changed) // restarts lemond and the helper
		if len(changed) == 0 {
			if err := models.PinHelper(e); err != nil { // the unload dropped the pinned helper too
				sys.Warn("helper not pinned again: %v", err)
			}
		}
	}()
	for i, m := range list {
		_ = os.WriteFile(paths.EvalProgress, []byte(fmt.Sprintf("%d\n%d of %d: %s, llama-bench (since %s)\n", os.Getpid(), i+1, len(list), m.ID, time.Now().Format("15:04"))), 0644)
		before := models.Opts(e, m).Backend
		rdev, vdev, why := models.BenchDevices(e, m)
		extra := benchArgs(models.Opts(e, m).Args)
		sys.Info("[%s] llama-bench (Lemonade's models are unloaded first)", m.ID)
		_, _ = lemonade.Post(e, "/api/v1/unload", map[string]any{})
		t0 := time.Now()
		r := config.BenchResult{Date: time.Now().Format("2006-01-02"), Device: vdev, Notes: why}
		for _, b := range []struct{ name, dev string }{{"rocm", rdev}, {"vulkan", vdev}} {
			if b.dev == "" {
				continue
			}
			pp, tg, out, err := bench(bin, models.MainFile(m), b.dev, extra)
			if err != nil {
				sys.Warn("[%s] %v: %s", m.ID, err, errorLines(out))
				r.Notes = strings.TrimPrefix(r.Notes+"; "+b.name+": "+err.Error(), "; ")
				continue
			}
			if b.name == "rocm" {
				r.ROCmPP, r.ROCmTG = pp, tg
			} else {
				r.VulkanPP, r.VulkanTG = pp, tg
			}
			fmt.Printf("    %-7s prompt %7.1f t/s, generation %6.1f t/s, %5.1f s for %d + %d tokens\n", b.name, pp, tg, r.Seconds(b.name), config.BenchPrompt, config.BenchAnswer)
		}
		r.Minutes = int(time.Since(t0).Minutes() + 0.5)
		if r.Fastest = r.PickFastest(); r.Fastest == "" {
			sys.Warn("[%s] no llama-bench result (not saved)", m.ID)
			continue
		}
		config.SaveBench(e.O, m.ID, r)
		m.Bench = &r
		now := models.Opts(e, m).Backend
		msg := fmt.Sprintf("[%s] fastest: %s (%d min)", m.ID, r.Fastest, r.Minutes)
		switch {
		case m.Backend != "":
			msg += "; kept your choice " + m.Backend
		case now != before:
			msg += "; Lemonade switches it from " + before + " to " + now
			changed = append(changed, m)
		}
		sys.OK("%s", msg)
	}
}
