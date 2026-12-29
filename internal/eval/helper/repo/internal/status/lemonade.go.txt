package status

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// loaded is one entry of all_models_loaded in GET /api/v1/health (Lemonade 2026.50).
type loaded struct {
	Name       string   `json:"model_name"`
	Recipe     string   `json:"recipe"` // llamacpp, flm, kokoro, whispercpp, ...
	Type       string   `json:"type"`   // llm, tts, transcription, ...
	Device     string   `json:"device"` // gpu, cpu, npu
	BackendURL string   `json:"backend_url"`
	Alive      bool     `json:"backend_alive"`
	Health     string   `json:"backend_health"` // ready, busy
	Busy       bool     `json:"is_busy"`
	Streaming  bool     `json:"is_streaming"`
	Pinned     bool     `json:"pinned"`
	PID        int      `json:"pid"`
	MaxCtx     int      `json:"max_context_window"`
	Launch     []string `json:"launch_command"`
	Opts       struct {
		Ctx     int    `json:"ctx_size"`
		Backend string `json:"llamacpp_backend"` // rocm, vulkan
		Device  string `json:"llamacpp_device"`  // ROCm0, Vulkan1
	} `json:"recipe_options"`
}

type health struct {
	Version     string   `json:"version"`
	ModelLoaded string   `json:"model_loaded"`
	Loaded      []loaded `json:"all_models_loaded"`
}

func parseHealth(b []byte) (health, error) {
	var h health
	err := json.Unmarshal(b, &h)
	return h, err
}

// ctx is the context size the model was started with: recipe_options.ctx_size, else --ctx-size of its command.
func (l loaded) ctx() int {
	if l.Opts.Ctx > 0 {
		return l.Opts.Ctx
	}
	n, _ := strconv.Atoi(launchArg(l.Launch, "--ctx-size", "-c"))
	return n
}

// gpuDevice is the llama.cpp device the model was started on (--device of its command, else the recipe option).
func (l loaded) gpuDevice() string {
	if d := launchArg(l.Launch, "--device", "-dev"); d != "" && !strings.HasPrefix(d, "/") { // podman's --device /dev/dri is no llama.cpp device
		return d
	}
	return l.Opts.Device
}

func (l loaded) engine() string {
	if l.Opts.Backend != "" {
		return l.Recipe + " " + l.Opts.Backend
	}
	return l.Recipe
}

// llamaBase is the address of the model's own llama-server ("" = not llama.cpp or not on this machine). Only a
// loopback address is used: /slots and /metrics are read there directly, and they only describe the one model
// that server already holds (naming a model to Lemonade could load it).
func (l loaded) llamaBase() string {
	if l.Recipe != "llamacpp" {
		return ""
	}
	if u, err := url.Parse(l.BackendURL); err == nil && u.Host != "" {
		if h := u.Hostname(); h == "127.0.0.1" || h == "localhost" || h == "::1" {
			return u.Scheme + "://" + u.Host
		}
		return ""
	}
	if p := launchArg(l.Launch, "--port"); p != "" {
		return "http://127.0.0.1:" + p
	}
	return ""
}

// launchArg returns the value after the first of names in a command line.
func launchArg(args []string, names ...string) string {
	for i := 0; i+1 < len(args); i++ {
		for _, n := range names {
			if args[i] == n {
				return args[i+1]
			}
		}
	}
	return ""
}

// routes are the models the two fixed routers of llm-provision send text to ("" = not registered).
type routes struct{ Default, Helper string }

const (
	defaultRouter = "user.Default" // the server's default model (internal/services/models DefaultRouter)
	helperRouter  = "user.Helper"  // the main helper of the loaded model (HelperRouter)
)

// parseRoutes reads the targets of user.Default and user.Helper from GET /api/v1/models: Lemonade "collection.router"
// models whose routing.default_model is the model they send text to.
func parseRoutes(b []byte) (routes, error) {
	var r struct {
		Data []struct {
			ID      string `json:"id"`
			Recipe  string `json:"recipe"`
			Routing struct {
				Default string `json:"default_model"`
			} `json:"routing"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return routes{}, err
	}
	var out routes
	for _, m := range r.Data {
		if m.Recipe != "collection.router" {
			continue
		}
		switch m.ID {
		case defaultRouter:
			out.Default = m.Routing.Default
		case helperRouter:
			out.Helper = m.Routing.Default
		}
	}
	return out, nil
}

// sameID compares Lemonade ids with and without "user." (Lemonade lists path-registered models without it).
func sameID(a, b string) bool {
	return a != "" && b != "" && strings.TrimPrefix(a, "user.") == strings.TrimPrefix(b, "user.")
}

// catModel is one model registered in Lemonade (GET /api/v1/models).
type catModel struct {
	ID         string   `json:"id"`
	Recipe     string   `json:"recipe"`
	Labels     []string `json:"labels"`
	Downloaded bool     `json:"downloaded"`
}

func (m catModel) has(label string) bool {
	for _, l := range m.Labels {
		if l == label {
			return true
		}
	}
	return false
}

// parseCatalog reads the registered models (routers included) from GET /api/v1/models.
func parseCatalog(b []byte) ([]catModel, error) {
	var r struct {
		Data []catModel `json:"data"`
	}
	err := json.Unmarshal(b, &r)
	return r.Data, err
}

// unloadedChat are the registered, downloaded chat models that are not loaded now, in catalogue order. Routers
// (collection.router) are no models of their own and are left out.
func unloadedChat(cat []catModel, ms []modelView) []string {
	var out []string
	for _, c := range cat {
		if c.Recipe == "collection.router" || !c.has("chat") || !c.Downloaded {
			continue
		}
		in := false
		for _, m := range ms {
			if sameID(m.Name, c.ID) {
				in = true
				break
			}
		}
		if !in {
			out = append(out, c.ID)
		}
	}
	return out
}

// hasLabel tells whether the catalogue gives model id the label (mtp: its GGUF has MTP heads).
func hasLabel(cat []catModel, id, label string) bool {
	for _, c := range cat {
		if sameID(c.ID, id) {
			return c.has(label)
		}
	}
	return false
}

// specType is the speculative decoding the model was started with: --spec-type of its command, "default" for
// --spec-default, else what llama-server's /props reports, else none (llama-server's default).
func (l loaded) specType(propsType string) string {
	if t := launchArg(l.Launch, "--spec-type"); t != "" {
		return t
	}
	for _, a := range l.Launch {
		if a == "--spec-default" {
			return "default"
		}
	}
	if propsType != "" {
		return propsType
	}
	return "none"
}

// draftMax is --spec-draft-n-max; ok = false when the command does not set it (llama-server's default applies).
func (l loaded) draftMax() (int, bool) {
	n, err := strconv.Atoi(launchArg(l.Launch, "--spec-draft-n-max"))
	return n, err == nil && n > 0
}

// cacheTypes is the KV cache type of K and V (-ctk / -ctv); f16 is llama-server's default.
func (l loaded) cacheTypes() (k, v string, set bool) {
	k, v = launchArg(l.Launch, "--cache-type-k", "-ctk"), launchArg(l.Launch, "--cache-type-v", "-ctv")
	set = k != "" || v != ""
	if k == "" {
		k = "f16"
	}
	if v == "" {
		v = "f16"
	}
	return k, v, set
}

// weightFiles are the GGUF files the model's llama-server loaded: the model (every shard of a split GGUF), its
// projector (--mmproj) and a draft model.
func (l loaded) weightFiles() []string {
	var out []string
	if m := launchArg(l.Launch, "-m", "--model"); m != "" {
		out = append(out, shardFiles(m)...)
	}
	for _, f := range []string{launchArg(l.Launch, "--mmproj", "-mm"), launchArg(l.Launch, "--spec-draft-model", "-md", "--model-draft")} {
		if f != "" {
			out = append(out, shardFiles(f)...)
		}
	}
	return out
}

var shardRe = regexp.MustCompile(`^(.*)-(\d{5})-of-(\d{5})\.gguf$`)

// shardFiles expands "x-00001-of-00003.gguf" to its three files; any other name is itself.
func shardFiles(p string) []string {
	m := shardRe.FindStringSubmatch(p)
	if m == nil {
		return []string{p}
	}
	n, _ := strconv.Atoi(m[3])
	var out []string
	for i := 1; i <= n && i <= 999; i++ {
		out = append(out, fmt.Sprintf("%s-%05d-of-%05d.gguf", m[1], i, n))
	}
	return out
}
