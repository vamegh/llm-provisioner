// Package client sets up OpenCode (and Hermes Agent, when installed) on a client machine for an llm-provision
// server.
package client

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"llm-provisioner/internal/sys"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

//go:embed AGENTS.md
var agentsMD string

// ManModel is one model written into the OpenCode configuration.
type ManModel struct {
	ID         string
	Name       string
	Context    int
	Output     int
	Vision     bool
	Uncensored bool
	Helper     bool // user.Helper, the server's fixed name for the main helper of the loaded model: session titles (everything else without user.Agent)
	Agent      bool // user.Agent, the server's fixed name for the agent helper of the loaded model: the helper, explore and general subagents, session summaries
	Router     bool // a Lemonade vision router (collection.router): images go to a vision model
}

// Options are the llm-client settings (command-line flags).
type Options struct {
	URL       string // Lemonade address, http://host:13305 (or with /api/v1)
	Default   string // default model id (default: user.Default, the server's router to its default model; else the first installed model that is not uncensored)
	APIKey    string // Lemonade API key ("" = ask, "none" = no key)
	NoInstall bool   // only write the configuration
	ImagePort int    // port of the server's image MCP server (ComfyUI models; the server's image_mcp_port); 0 = not added
	DryRun    bool
}

// apiModel is one entry of GET /api/v1/models.
type apiModel struct {
	ID            string   `json:"id"`
	Downloaded    bool     `json:"downloaded"`
	Labels        []string `json:"labels"`
	ContextLength int      `json:"context_length"`
	Recipe        string   `json:"recipe"`
	RecipeOptions struct {
		CtxSize int `json:"ctx_size"`
	} `json:"recipe_options"`
	Components []string `json:"components"` // routers: their models
	Routing    struct {
		Default string `json:"default_model"`
	} `json:"routing"`
}

// apiBase returns the API address: http://host:13305 becomes http://host:13305/api/v1.
func apiBase(u string) string {
	u = strings.TrimRight(strings.TrimSpace(u), "/")
	if !strings.Contains(u, "/api/") {
		u += "/api/v1"
	}
	return u
}

// toModels turns the API list into the models of the configuration: installed models only, sorted by id.
// A router (user.Default, the vision routers) gets the context and vision of the model it sends text to (with an
// image rule it takes images); user.Helper and user.Agent follow the loaded model and keep the defaults.
func toModels(list []apiModel) []ManModel {
	byID := map[string]apiModel{}
	for _, m := range list {
		byID[m.ID] = m
		byID["user."+strings.TrimPrefix(m.ID, "user.")] = m // Lemonade lists path-registered models without user.
	}
	for i, m := range list {
		if t, ok := byID[m.Routing.Default]; ok && m.Recipe == "collection.router" && m.ID != helperName && m.ID != agentName {
			if list[i].RecipeOptions.CtxSize = t.RecipeOptions.CtxSize; list[i].RecipeOptions.CtxSize == 0 {
				list[i].RecipeOptions.CtxSize = t.ContextLength
			}
			list[i].Labels = append(append([]string(nil), t.Labels...), m.Labels...)
			if len(m.Components) > 1 {
				list[i].Labels = append(list[i].Labels, "vision")
			}
		}
	}
	var out []ManModel
	for _, m := range list {
		router := m.Recipe == "collection.router"
		if !m.Downloaded && !router {
			continue
		}
		if m.Recipe != "" && !chatRecipes[m.Recipe] && !router { // speech, image and other non-chat models
			continue
		}
		ctx := m.RecipeOptions.CtxSize
		if ctx == 0 {
			ctx = m.ContextLength
		}
		if ctx == 0 {
			ctx = 32768
		}
		outTok := 32768
		if ctx < 131072 {
			outTok = max(ctx/4, 4096)
		}
		up := strings.ToUpper(m.ID)
		unc := strings.Contains(up, "ABLITERATED") || strings.Contains(up, "UNCENSORED") || strings.Contains(up, ".ABL-") || strings.Contains(up, "-ABL-") // ids: huihui-ai-abl-...
		helper, agent := m.ID == helperName, m.ID == agentName
		vision := router && !helper && !agent && m.ID != defaultName // a vision router; user.Helper and user.Agent follow the loaded model, user.Default its target
		for _, l := range m.Labels {
			if l == "vision" {
				vision = true
			}
		}
		out = append(out, ManModel{ID: m.ID, Name: strings.TrimPrefix(m.ID, "user."), Context: ctx, Output: outTok, Vision: vision, Uncensored: unc,
			Helper: helper, Agent: agent, Router: router})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// fetchModels asks the Lemonade server for its model list.
func fetchModels(base, key string) ([]apiModel, error) {
	h := map[string]string{}
	if key != "" {
		h["Authorization"] = "Bearer " + key
	}
	b, err := sys.HTTPGet(base+"/models", h)
	if err != nil {
		return nil, err
	}
	var r struct {
		Data []apiModel `json:"data"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("the answer is not a Lemonade model list: %v", err)
	}
	return r.Data, nil
}

// defaultName is the server's fixed name for its default model: llm-provision's router user.Default, which points
// at the model set as default there (whether it is loaded or not).
const defaultName = "user.Default"

// serverDefault is user.Default when the server has it ("" = an older server without it).
func serverDefault(mods []ManModel) string {
	for _, m := range mods {
		if m.ID == defaultName {
			return m.ID
		}
	}
	return ""
}

// Run installs OpenCode (unless NoInstall) and writes its configuration for the server, and Hermes Agent's when
// Hermes is installed.
func Run(o *Options) {
	if os.Geteuid() == 0 {
		sys.Die("run llm-client as your normal user, not root (OpenCode is configured per user)")
	}
	if o.URL == "" {
		sys.Die("give the server address: llm-client --url http://HOST:13305")
	}
	home, _ := os.UserHomeDir()
	confDir := filepath.Join(home, ".config", "opencode")
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		confDir = filepath.Join(x, "opencode")
	}
	conf := filepath.Join(confDir, "opencode.jsonc")

	if !o.NoInstall {
		installOpenCode(o, home)
	}
	key := o.APIKey
	if key == "none" {
		key = ""
	} else if key == "" {
		if !sys.IsTerminal(os.Stdin) {
			sys.Die("no --api-key given and no terminal to ask (use --api-key none for a server without a key)")
		}
		fmt.Println("The server's Lemonade API key is needed. On the server, run:  sudo llm-provision key")
		fmt.Println("(it is also shown in setup and in the models menu). Paste it here, or give it with --api-key KEY.")
		key = sys.ReadSecret("Lemonade API key: ")
		if key == "" {
			sys.Die("empty API key")
		}
	}
	url := apiBase(o.URL)
	sys.Info("reading the model list from %s/models", url)
	list, err := fetchModels(url, key)
	if err != nil {
		sys.Die("could not read the model list: %v", err)
	}
	mods := toModels(list)
	if len(mods) == 0 {
		sys.Die("the server has no installed models (run: sudo llm-provision models)")
	}
	def := o.Default
	if def == "" {
		if def = serverDefault(mods); def != "" {
			sys.Info("default model: %s (the server's default model, whether it is loaded or not)", def)
		}
	}
	if def == "" {
		for _, m := range mods {
			if !m.Uncensored && !m.Helper && !m.Agent { // the helper routers follow the loaded model: not a default
				def = m.ID
				break
			}
		}
		if def == "" {
			def = mods[0].ID
		}
	}
	var ids []string
	models := map[string]any{}
	for _, m := range mods {
		ids = append(ids, m.ID)
	}
	if !sys.ContainsStr(ids, def) {
		sys.Die("default model %q is not installed on the server; installed: %s", def, strings.Join(ids, ", "))
	}
	for _, m := range mods {
		name := m.Name
		if m.Uncensored {
			name = "\u26a0 " + name
		}
		if m.ID == def {
			name += " (default)"
		}
		in := []string{"text"}
		if m.Vision {
			in = append(in, "image")
		}
		models[m.ID] = map[string]any{"name": name,
			"capabilities": map[string]any{"tools": true, "input": in, "output": []string{"text"}},
			"limit":        map[string]any{"context": m.Context, "output": m.Output}}
	}
	settings := map[string]any{"baseURL": url}
	if key != "" {
		settings["apiKey"] = key
	}
	host := strings.TrimPrefix(strings.TrimPrefix(url, "http://"), "https://")
	host = strings.SplitN(host, "/", 2)[0]
	cfg := map[string]any{
		"$schema": "https://opencode.ai/config.json",
		"model":   "lemonade/" + def,
		"providers": map[string]any{"lemonade": map[string]any{
			"name":     "Lemonade (" + host + ")",
			"package":  "@opencode/ai/providers/openai-compatible",
			"settings": settings,
			"models":   models,
		}},
	}
	if a := agents(mods); a != nil {
		cfg["agents"] = a
	}
	servers := map[string]any{"lemonade": mcpServer(url, key)}
	images := ""
	if o.ImagePort > 0 { // only when it answers: it runs only on a server with ComfyUI
		u := imagesURL(url, o.ImagePort)
		switch code := probeMCP(u, key); code {
		case http.StatusOK:
			servers["images"] = imagesServer(url, key, o.ImagePort)
			images = u
		case 0:
			sys.Info("no image MCP server at %s (the server has no ComfyUI, or another image_mcp_port: --image-mcp-port); not added", u)
		default:
			sys.Warn("the image MCP server at %s answered HTTP %d (wrong API key?); not added", u, code)
		}
	}
	cfg["mcp"] = map[string]any{"servers": servers}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	text := fmt.Sprintf("// Written by llm-client from the model list of %s (%s).\n// Contains the Lemonade API key: keep this file private (mode 600). Re-run llm-client after models change.\n%s\n", host, time.Now().Format(time.RFC3339), b)
	if o.DryRun {
		shown := text
		if key != "" {
			shown = strings.ReplaceAll(text, key, "<hidden>")
		}
		sys.Dry("%s would contain:\n%s", conf, sys.Indent(shown, "    "))
		for _, m := range mods {
			fmt.Printf("    %-50s context %7d  output %6d%s\n", m.ID, m.Context, m.Output, map[bool]string{true: "  vision", false: ""}[m.Vision])
		}
	}
	clientWrite(o, conf, text, 0600)
	if sys.FileExists(filepath.Join(confDir, "opencode.json")) {
		sys.Warn("%s also exists; OpenCode merges both files. Check it does not override the provider.", filepath.Join(confDir, "opencode.json"))
	}
	clientWrite(o, filepath.Join(confDir, "AGENTS.md"), agentsMD, 0644)
	hermes := writeHermes(o, home, url, key, def, helperID(mods))
	fmt.Printf("\nDone: %d models, default lemonade/%s.\n", len(mods), def)
	if h := helperID(mods); h != "" {
		if a := agentID(mods); a != "" {
			fmt.Printf("Agent helper: lemonade/%s (subagents \"helper\", \"explore\" and \"general\", session summaries); helper: lemonade/%s (session titles).\n", a, h)
		} else {
			fmt.Printf("Helper: lemonade/%s (subagents \"helper\", \"explore\" and \"general\", session summaries and titles).\n", h)
		}
	}
	fmt.Printf("Lemonade MCP server: %s (voice, speech to text, Lemonade's image models).\n", mcpURL(url))
	if images != "" {
		fmt.Printf("Image MCP server: %s (ComfyUI models: generate_image, generate_video, list_models).\n", images)
	}
	fmt.Printf("OpenCode: %s, %s. Restart OpenCode to load the new configuration.\n", conf, filepath.Join(confDir, "AGENTS.md"))
	if hermes != nil {
		fmt.Printf("Hermes Agent: %s (model %s on this server", strings.Join(hermes, ", "), def)
		if h := helperID(mods); h != "" {
			fmt.Printf(", titles and compression on %s", h)
		}
		fmt.Println("). Restart Hermes to load it.")
	}
	if sys.FileExists(filepath.Join(home, ".opencode/bin/opencode")) && !sys.Have("opencode") {
		fmt.Println("Open a new shell (or: export PATH=$HOME/.opencode/bin:$PATH) so 'opencode' is on PATH.")
	}
	if sys.Have("nvim") {
		fmt.Print("\n" + nvimNote)
	}
}

// clientWrite writes a per-user file with a backup of the old one; unchanged files are left alone.
func clientWrite(o *Options, path, content string, mode os.FileMode) {
	if old, err := os.ReadFile(path); err == nil && string(old) == content {
		sys.Info("%s unchanged", path)
		return
	}
	if o.DryRun {
		sys.Dry("write %s (mode %o)%s", path, mode, map[bool]string{true: ", old file backed up", false: ""}[sys.FileExists(path)])
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		sys.Die("cannot create %s: %v", filepath.Dir(path), err)
	}
	if sys.FileExists(path) {
		bk := path + ".bak-" + sys.NowStamp()
		if err := sys.CopyFile(path, bk); err != nil {
			sys.Die("cannot back up %s: %v", path, err)
		}
		sys.Info("backup: %s", bk)
		trimBackups(path)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		sys.Die("cannot write %s: %v", path, err)
	}
	_ = os.Chmod(path, mode)
	sys.OK("wrote %s", path)
}

// clientBackupRe matches the names of the backups llm-client makes (<file>.bak-YYYYMMDD-HHMMSS), not copies made
// by hand.
var clientBackupRe = regexp.MustCompile(`\.bak-\d{8}-\d{6}$`)

// trimBackups deletes the older backups llm-client made of a file beyond sys.KeepBackups (the newest are kept).
func trimBackups(path string) {
	l, _ := filepath.Glob(path + ".bak-*")
	var ours []string
	for _, f := range l {
		if clientBackupRe.MatchString(strings.TrimPrefix(f, path)) {
			ours = append(ours, f)
		}
	}
	sort.Strings(ours)
	for len(ours) > sys.KeepBackups {
		if err := os.Remove(ours[0]); err != nil {
			sys.Warn("cannot delete the old backup %s: %v", ours[0], err)
			return
		}
		ours = ours[1:]
	}
}

func installOpenCode(o *Options, home string) {
	if p, err := exec.LookPath("opencode"); err == nil {
		sys.Info("OpenCode already installed: %s %s", p, sys.FirstLines(sys.Out(p, "--version"), 1))
		return
	}
	if p := filepath.Join(home, ".opencode/bin/opencode"); sys.FileExists(p) {
		sys.Info("OpenCode already installed: %s %s", p, sys.FirstLines(sys.Out(p, "--version"), 1))
		return
	}
	switch runtime.GOOS {
	case "darwin":
		if !sys.Have("brew") {
			sys.Die("Homebrew is needed on macOS (https://brew.sh)")
		}
		sys.Must("brew", "install", "opencode")
	case "linux":
		r := sys.OSRelease()
		if r["ID"] == "arch" || r["ID"] == "cachyos" || strings.Contains(" "+r["ID_LIKE"]+" ", " arch ") {
			sys.Must("sudo", "pacman", "-S", "--needed", "--noconfirm", "opencode")
			return
		}
		sys.Info("installing OpenCode with the official installer into ~/.opencode/bin (it adds that folder to PATH in your shell rc file)")
		if o.DryRun {
			sys.Dry("download https://opencode.ai/v2/install and run it with bash")
			return
		}
		b, err := sys.HTTPGet("https://opencode.ai/v2/install", nil)
		if err != nil {
			sys.Die("could not download the OpenCode installer: %v", err)
		}
		c := exec.Command("bash")
		c.Stdin = strings.NewReader(string(b))
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			sys.Die("the OpenCode installer failed: %v", err)
		}
	default:
		sys.Die("unsupported system: %s", runtime.GOOS)
	}
}

// chatRecipes are Lemonade's recipes that serve chat models: llama.cpp, vLLM, the NPU, and the optional engines
// (gufo, halogen, ds4, rocmfpx, loom, strata; the llama.cpp forks nathanw / halobox run under the llamacpp recipe).
var chatRecipes = map[string]bool{"llamacpp": true, "vllm": true, "flm": true, "gufo": true, "halogen": true, "ds4": true, "rocmfpx": true, "loom": true, "strata": true}

// helperName is the server's fixed name for the main helper (llm-provision's llm-helper points it at the helper
// of the model Lemonade has loaded).
const helperName = "user.Helper"

// helperID is the helper's id ("" when the server has none).
func helperID(mods []ManModel) string {
	for _, m := range mods {
		if m.Helper {
			return m.ID
		}
	}
	return ""
}

// agentName is the server's fixed name for the agent helper (subagent and explore work; llm-helper points it at the
// agent helper of the loaded model, by default the main helper).
const agentName = "user.Agent"

// agentID is the agent helper's id ("" when the server has none).
func agentID(mods []ManModel) string {
	for _, m := range mods {
		if m.Agent {
			return m.ID
		}
	}
	return ""
}

// agents puts the subagent work on the agent helper (user.Agent; the main helper when the server has none): the
// "helper" subagent, OpenCode's explore and general subagents and its hidden summary agent. Only the session title,
// a few words, stays on the main helper (user.Helper). Compaction stays on the chat model: it reads the whole
// session, which is longer than a helper's context. nil without a helper.
func agents(mods []ManModel) map[string]any {
	h := helperID(mods)
	if h == "" {
		return nil
	}
	ref, sub := "lemonade/"+h, "lemonade/"+h
	if a := agentID(mods); a != "" {
		sub = "lemonade/" + a
	}
	return map[string]any{
		"helper": map[string]any{
			"description": "The server's helper for the model in use. Delegate high-volume, low-reasoning work here: searching and reading files, exploring directories, grepping code, summarizing files or logs, formatting, boilerplate, simple single-file edits, quick lookups. Keep complex reasoning, planning, and multi-step refactors for the main model.",
			"mode":        "subagent",
			"model":       sub,
		},
		"explore": map[string]any{"model": sub},
		"general": map[string]any{"model": sub},
		"summary": map[string]any{"model": sub},
		"title":   map[string]any{"model": ref},
	}
}

// mcpURL is Lemonade's MCP endpoint for an API address (http://host:13305/api/v1 -> http://host:13305/mcp).
func mcpURL(api string) string {
	if i := strings.Index(api, "/api/"); i >= 0 {
		api = api[:i]
	}
	return api + "/mcp"
}

// mcpServer is OpenCode's remote MCP entry for Lemonade (API key header, no OAuth).
func mcpServer(api, key string) map[string]any {
	s := map[string]any{"type": "remote", "url": mcpURL(api), "oauth": false}
	if key != "" {
		s["headers"] = map[string]any{"Authorization": "Bearer " + key}
	}
	return s
}

// DefaultImagePort is the server's default image_mcp_port (llm-client cannot read the server's config).
const DefaultImagePort = 13307

// imagesURL is the image MCP endpoint on the Lemonade host (http://host:13305/api/v1 -> http://host:13307/mcp).
func imagesURL(api string, port int) string {
	u := strings.TrimSuffix(mcpURL(api), "/mcp")
	if i := strings.LastIndex(u, ":"); i > strings.Index(u, "://")+2 && !strings.Contains(u[i:], "]") {
		u = u[:i] // drop the Lemonade port (an IPv6 host keeps its brackets)
	}
	return fmt.Sprintf("%s:%d/mcp", u, port)
}

// imagesServer is OpenCode's remote MCP entry for the image MCP server (same key as Lemonade).
func imagesServer(api, key string, port int) map[string]any {
	s := mcpServer(api, key)
	s["url"] = imagesURL(api, port)
	return s
}

// probeMCP sends an MCP ping and returns the HTTP status (0 = no answer).
func probeMCP(u, key string) int {
	req, _ := http.NewRequest("POST", u, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}
