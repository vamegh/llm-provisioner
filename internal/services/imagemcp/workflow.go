package imagemcp

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Entry is one installed ComfyUI model in index.json (written by the models Apply; see the Build contract in
// docs/design-image-models-and-helper-bench.md).
type Entry struct {
	ID          string  `json:"id"`
	Type        string  `json:"type"` // image | video
	Default     bool    `json:"default"`
	Description string  `json:"description"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	Steps       int     `json:"steps"`
	CFG         float64 `json:"cfg"`
	Frames      int     `json:"frames"`
	FPS         int     `json:"fps"`
	Negative    string  `json:"negative,omitempty"` // optional: the catalog's generation.negative
	GPU         string  `json:"gpu,omitempty"`      // igpu | egpu: the GPU the model is set to ("" = where ComfyUI runs)
}

// readIndex reads the installed ComfyUI models.
func readIndex() ([]Entry, error) {
	b, err := os.ReadFile(filepath.Join(WorkflowDir, "index.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("no ComfyUI models are installed (no %s/index.json): install one with sudo llm-provision models", WorkflowDir)
		}
		return nil, err
	}
	var idx []Entry
	if err := json.Unmarshal(b, &idx); err != nil {
		return nil, fmt.Errorf("%s/index.json: %v", WorkflowDir, err)
	}
	return idx, nil
}

// pickModel is the named model of type typ, or (name empty) the default one of that type, else the first of that
// type.
func pickModel(idx []Entry, name, typ string) (Entry, error) {
	var first *Entry
	var ids []string
	for i, m := range idx {
		if m.Type != typ {
			continue
		}
		ids = append(ids, m.ID)
		if name != "" && m.ID == name {
			return m, nil
		}
		if name == "" && m.Default {
			return m, nil
		}
		if first == nil {
			first = &idx[i]
		}
	}
	if name != "" {
		for _, m := range idx {
			if m.ID == name {
				return Entry{}, fmt.Errorf("model %q is a %s model, not %s (use generate_%s)", name, m.Type, typ, m.Type)
			}
		}
		return Entry{}, fmt.Errorf("model %q is not installed; %s models: %s", name, typ, strings.Join(ids, ", "))
	}
	if first == nil {
		return Entry{}, fmt.Errorf("no ComfyUI %s model is installed (sudo llm-provision models)", typ)
	}
	return *first, nil
}

// params are the values of one job; zero values mean "the model's default".
type params struct {
	Prompt, Negative, Prefix          string
	Width, Height, Steps, Frames, FPS int
	Seed                              int64
	HasSeed                           bool
}

// values are the placeholder values: numbers as JSON numbers, text as JSON strings (cfg always the model's). A
// random seed when none is given.
func (p params) values(m Entry) map[string]string {
	pick := func(v, d int) int {
		if v > 0 {
			return v
		}
		return d
	}
	seed := p.Seed
	if !p.HasSeed || seed < 0 {
		seed = rand.Int64N(1 << 50) // well inside a JSON number's exact range; ComfyUI takes up to 2^64
	}
	neg := p.Negative
	if neg == "" {
		neg = m.Negative
	}
	str := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	return map[string]string{
		"seed":     strconv.FormatInt(seed, 10),
		"width":    strconv.Itoa(pick(p.Width, m.Width)),
		"height":   strconv.Itoa(pick(p.Height, m.Height)),
		"steps":    strconv.Itoa(pick(p.Steps, m.Steps)),
		"cfg":      strconv.FormatFloat(m.CFG, 'f', -1, 64),
		"frames":   strconv.Itoa(pick(p.Frames, m.Frames)),
		"fps":      strconv.Itoa(pick(p.FPS, m.FPS)),
		"prompt":   str(p.Prompt),
		"negative": str(neg),
		"prefix":   str(p.Prefix),
	}
}

// fill replaces each "{{name}}" placeholder (with its quotes) by its JSON value and checks that the result is JSON.
// The placeholders are whole JSON strings in the workflow and the replacement is one pass, so a prompt that
// contains "{{seed}}" stays text (it is inserted escaped and not scanned again).
func fill(workflow []byte, vals map[string]string) (json.RawMessage, error) {
	s := string(workflow)
	var pairs []string
	for _, k := range []string{"seed", "width", "height", "steps", "cfg", "frames", "fps", "prompt", "negative", "prefix"} {
		pairs = append(pairs, `"{{`+k+`}}"`, vals[k])
	}
	s = strings.NewReplacer(pairs...).Replace(s) // one pass: inserted values are not scanned again
	if !json.Valid([]byte(s)) {
		return nil, fmt.Errorf("the filled workflow is not valid JSON")
	}
	return json.RawMessage(s), nil
}
