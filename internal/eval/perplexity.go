package eval

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

// gpuOrderEnv is the GPU order lemond runs with (written at boot by llm-provision gpu-order). Without it, device
// numbers differ: with the dock, Vulkan0 would be the external GPU instead of the iGPU.
func gpuOrderEnv() []string {
	var l []string
	for _, x := range strings.Split(sys.ReadFile(paths.GPUOrderEnv), "\n") {
		if k, _, ok := strings.Cut(strings.TrimSpace(x), "="); ok && k != "" && !strings.HasPrefix(k, "#") {
			l = append(l, strings.TrimSpace(x))
		}
	}
	return l
}

// `llm-provision perplexity`: llama.cpp's llama-perplexity tool, HellaSwag and WinoGrande, 400 tasks each, on the model's GGUF file
// directly (Lemonade's models are unloaded first, so the memory is free). Information only, not in the rank.
const (
	PerplexityTasks = 400
	hellaswagURL    = "https://raw.githubusercontent.com/klosax/hellaswag_text_data/main/hellaswag_val_full.txt"
	winograndeURL   = "https://huggingface.co/datasets/ikawrakow/winogrande-eval-for-llama.cpp/resolve/main/winogrande-debiased-eval.csv"
)

var (
	hellaRe = regexp.MustCompile(`(?m)^\s*(\d+)\s+([0-9.]+)%?`)
	winoRe  = regexp.MustCompile(`Final Winogrande score\(\d+ tasks\):\s*([0-9.]+)`)
)

// ParseHellaSwag reads the accuracy (percent) of the last progress line llama-perplexity prints for --hellaswag.
func ParseHellaSwag(out string) (float64, bool) {
	m := hellaRe.FindAllStringSubmatch(out, -1)
	if len(m) == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(m[len(m)-1][2], 64)
	return v, err == nil
}

// ParseWinoGrande reads the final WinoGrande score (percent).
func ParseWinoGrande(out string) (float64, bool) {
	m := winoRe.FindStringSubmatch(out)
	if m == nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(m[1], 64)
	return v, err == nil
}

// dataFile downloads a data file once into dir.
func dataFile(dir, url string) (string, error) {
	f := filepath.Join(dir, filepath.Base(url))
	if sys.FileExists(f) {
		return f, nil
	}
	if _, err := sys.Download(url, f, nil); err != nil {
		return "", err
	}
	return f, nil
}

// perplexity runs one llama-perplexity measure ("hellaswag" or "winogrande") and returns the score.
func perplexity(bin, gguf, device, extra, data, kind string) (float64, string, error) {
	args := []string{"-m", gguf, "-f", data, "--" + kind, "--" + kind + "-tasks", strconv.Itoa(PerplexityTasks), "-ngl", "999"}
	if device != "" {
		args = append(args, "--device", strings.Split(device, ",")[0])
	}
	try := func(a []string) (string, error) {
		c := exec.Command(bin, a...)
		c.Env = append(os.Environ(), gpuOrderEnv()...)
		out, err := c.CombinedOutput()
		return string(out), err
	}
	out, err := try(append(args, strings.Fields(extra)...))
	if err != nil && extra != "" { // the model's extra Lemonade arguments may not apply to llama-perplexity
		out, err = try(args)
	}
	if err != nil {
		return 0, out, fmt.Errorf("llama-perplexity --%s failed: %v", kind, err)
	}
	parse := ParseHellaSwag
	if kind == "winogrande" {
		parse = ParseWinoGrande
	}
	v, ok := parse(out)
	if !ok {
		return 0, out, fmt.Errorf("no %s score in the llama-perplexity output", kind)
	}
	return v, out, nil
}

// PerplexityKinds are the llama-perplexity tests a --test value runs ("" or "both" = both).
func PerplexityKinds(test string) []string {
	switch test {
	case "hellaswag", "winogrande":
		return []string{test}
	}
	return []string{"hellaswag", "winogrande"}
}

// RunPerplexity is `llm-provision perplexity [--test=hellaswag|winogrande|both] [model id ...]`: every installed
// chat model when no id is given. A run of one test keeps the model's last score of the other.
func RunPerplexity(e *env.Env, ids []string, test string) {
	kinds := PerplexityKinds(test)
	sys.Step("llama-perplexity (llama.cpp): %s, information only (not in the rank)", strings.Join(kinds, " + "))
	var list []config.Model
	for _, m := range pickModels(e, ids) {
		if m.IsRow() { // the same files as its base: the base's scores are its scores
			sys.Info("[%s] skipped: it runs the files of %s (perplexity measures the files)", m.ID, m.Base)
			continue
		}
		list = append(list, m)
	}
	if len(list) == 0 {
		sys.Die("no model to measure (engine rows have the scores of their base)")
	}
	bin := paths.LlamaLink + "/llama-perplexity"
	fmt.Printf("  Models: %s\n  %s, %d tasks each test.\n", strings.Join(idsOf(list), ", "), bin, PerplexityTasks)
	if e.O.DryRun {
		for _, m := range list {
			fmt.Printf("  %-22s GGUF %s\n", m.ID, sys.OrStr(models.MainFile(m), "(unknown)"))
		}
		sys.Dry("write the perplexity: block of each model in %s", e.O.ConfigFile)
		return
	}
	sys.NeedRoot("perplexity")
	if !sys.FileExists(bin) {
		sys.Die("%s is missing (sudo llm-provision setup builds llama.cpp)", bin)
	}
	sys.EnsureDirQuiet(Dir, 0755)
	if p := models.EvalRunning(); p != "" {
		sys.Die("llm-provision eval or perplexity is already running (%s)", p)
	}
	defer os.Remove(paths.EvalProgress)
	defer func() { // the unload dropped the pinned helper too
		if err := models.PinHelper(e); err != nil {
			sys.Warn("helper not pinned again: %v", err)
		}
	}()
	for i, m := range list {
		_ = os.WriteFile(paths.EvalProgress, []byte(fmt.Sprintf("%d\n%d of %d: %s, llama-perplexity (since %s)\n", os.Getpid(), i+1, len(list), m.ID, time.Now().Format("15:04"))), 0644)
		models.WaitHelperIdle() // llm-helper may be loading models right now
		gguf := models.MainFile(m)
		if gguf == "" {
			sys.Warn("[%s] model file unknown: skipped", m.ID)
			continue
		}
		if arch := models.Arch(gguf); arch == "qwen4exp" { // known to abort: skip it up front, with the reason
			why := "the " + arch + " architecture (PLE n-gram embeddings) does not support the tasks' shared tokens: llama-perplexity aborts (ggml-org/llama.cpp#27780, closed without a fix)"
			sys.Warn("[%s] skipped: %s", m.ID, why)
			config.SavePerplexity(e.O, m.ID, config.PerplexityResult{Date: time.Now().Format("2006-01-02"), Notes: "hellaswag: " + why + "\nwinogrande: " + why})
			continue
		}
		o := models.Opts(e, m)
		sys.Info("[%s] llama-perplexity (Lemonade's models are unloaded first)", m.ID)
		_, _ = lemonade.Post(e, "/api/v1/unload", map[string]any{})
		t0 := time.Now()
		r := config.PerplexityResult{Date: time.Now().Format("2006-01-02")}
		var notes []string
		if old := m.Perplexity; old != nil && len(kinds) == 1 { // keep the score (or failure) of the test not run now
			r.HellaSwag, r.WinoGrande = old.HellaSwag, old.WinoGrande
			for _, k := range []string{"hellaswag", "winogrande"} {
				if n := old.Note(k); n != "" && !sys.ContainsStr(kinds, k) {
					notes = append(notes, k+": "+n)
				}
			}
		}
		ran := false
		for _, k := range []struct{ kind, url string }{{"hellaswag", hellaswagURL}, {"winogrande", winograndeURL}} {
			if !sys.ContainsStr(kinds, k.kind) {
				continue
			}
			ran = true
			data, err := dataFile(filepath.Join(Dir, "data"), k.url)
			if err != nil {
				sys.Warn("[%s] %s data: %v", m.ID, k.kind, err)
				notes = append(notes, k.kind+": data file: "+oneLine(err.Error()))
				continue
			}
			v, out, err := perplexity(bin, gguf, o.Device, o.Args, data, k.kind)
			if err != nil {
				sys.Warn("[%s] %v: %s", m.ID, err, errorLines(out))
				notes = append(notes, k.kind+": "+failReason(out, err))
				continue
			}
			if k.kind == "hellaswag" {
				r.HellaSwag = v
			} else {
				r.WinoGrande = v
			}
			fmt.Printf("    %-14s %.2f\n", k.kind, v)
		}
		r.Minutes = int(time.Since(t0).Minutes() + 0.5)
		r.Notes = strings.Join(notes, "\n")
		if !ran {
			continue
		}
		config.SavePerplexity(e.O, m.ID, r)
		if r.Failed() {
			sys.Warn("[%s] no llama-perplexity score; the reason is saved in the config file (perplexity: notes)", m.ID)
		} else {
			sys.OK("[%s] HellaSwag %.1f, WinoGrande %.1f (%d min)", m.ID, r.HellaSwag, r.WinoGrande, r.Minutes)
		}
	}
}

// buildDirRe is the temporary llama.cpp build folder in source paths of assert messages.
var buildDirRe = regexp.MustCompile(`\S*/llama\.cpp/`)

// failReason is a one-line reason for a failed llama-perplexity run: its first error or assert line (without the
// build folder), else the exit error.
func failReason(out string, err error) string {
	for _, x := range strings.Split(out, "\n") {
		if errLineRe.MatchString(x) && !strings.HasPrefix(strings.TrimSpace(x), "#") {
			return oneLine(buildDirRe.ReplaceAllString(strings.TrimSpace(x), ""))
		}
	}
	return oneLine(err.Error())
}

// oneLine keeps a note short: the first line, at most 300 characters.
func oneLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}
