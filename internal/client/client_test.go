package client

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"llm-provisioner/internal/sys"
)

func TestAPIBase(t *testing.T) {
	for in, want := range map[string]string{
		"http://192.168.1.50:13305":  "http://192.168.1.50:13305/api/v1",
		"http://192.168.1.50:13305/": "http://192.168.1.50:13305/api/v1",
		"http://h:13305/api/v1":      "http://h:13305/api/v1",
		" http://h:13305/api/v1/ ":   "http://h:13305/api/v1",
	} {
		if got := apiBase(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestToModels(t *testing.T) {
	var l []apiModel
	l = append(l, apiModel{ID: "user.B-ABLITERATED", Downloaded: true, ContextLength: 262144})
	l = append(l, apiModel{ID: "user.A", Downloaded: true, Labels: []string{"vision"}})
	l[1].RecipeOptions.CtxSize = 65536
	l = append(l, apiModel{ID: "C", Downloaded: false})
	m := toModels(l)
	if len(m) != 2 || m[0].ID != "user.A" || m[0].Context != 65536 || m[0].Output != 16384 || !m[0].Vision || m[0].Name != "A" {
		t.Fatalf("%+v", m)
	}
	if !m[1].Uncensored || m[1].Context != 262144 || m[1].Output != 32768 {
		t.Fatalf("%+v", m[1])
	}
}

// The fixed helper name user.Helper gets the subagent and the title / summary agents, vision routers accept images,
// speech models are left out, and Lemonade's MCP server is added with the key header.
func TestHelperRouterMCP(t *testing.T) {
	l := []apiModel{
		{ID: "user.Main", Downloaded: true, Recipe: "llamacpp"},
		{ID: "user.Main-Vision", Recipe: "collection.router"},
		{ID: "user.Qwen3.5-4B-MTP-Helper", Downloaded: true, Recipe: "llamacpp", Labels: []string{"vision"}},
		{ID: "user.Helper", Recipe: "collection.router"},
		{ID: "lemonade-kokoro-v1", Downloaded: true, Recipe: "kokoro"},
	}
	m := toModels(l)
	if len(m) != 4 {
		t.Fatalf("want 4 chat models, got %+v", m)
	}
	for _, x := range m {
		if x.ID == "user.Main-Vision" && (!x.Router || !x.Vision) {
			t.Errorf("router: %+v", x)
		}
		if x.ID == "user.Main" && x.Vision {
			t.Errorf("main has no vision: %+v", x)
		}
		if x.ID == "user.Helper" && (!x.Helper || x.Vision) {
			t.Errorf("user.Helper: %+v", x)
		}
		if x.ID == "user.Qwen3.5-4B-MTP-Helper" && x.Helper {
			t.Errorf("a model named -Helper is not the helper any more: %+v", x)
		}
	}
	if helperID(m) != "user.Helper" {
		t.Fatalf("helper: %q", helperID(m))
	}
	a := agents(m)
	if a["helper"].(map[string]any)["mode"] != "subagent" || a["title"].(map[string]any)["model"] != "lemonade/user.Helper" ||
		a["explore"].(map[string]any)["model"] != "lemonade/user.Helper" {
		t.Fatalf("agents: %+v", a)
	}
	var noHelper []ManModel
	for _, x := range m {
		if !x.Helper {
			noHelper = append(noHelper, x)
		}
	}
	if agents(noHelper) != nil {
		t.Fatal("agents without a helper")
	}
	s := mcpServer("http://h:13305/api/v1", "K")
	if s["url"] != "http://h:13305/mcp" || s["oauth"] != false || s["headers"].(map[string]any)["Authorization"] != "Bearer K" {
		t.Fatalf("mcp: %+v", s)
	}
	img := imagesServer("http://h:13305/api/v1", "K", 13307)
	if img["url"] != "http://h:13307/mcp" || img["headers"].(map[string]any)["Authorization"] != "Bearer K" {
		t.Fatalf("images mcp: %+v", img)
	}
	if u := imagesURL("http://[fd00::1]:13305", 14000); u != "http://[fd00::1]:14000/mcp" {
		t.Fatalf("IPv6: %s", u)
	}
	if u := imagesURL("https://box.lan/api/v1", 13307); u != "https://box.lan:13307/mcp" {
		t.Fatalf("no port: %s", u)
	}
}

// llm-client keeps the newest 5 of its own backups of a file; copies made by hand stay.
func TestTrimBackups(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "opencode.jsonc")
	for i := 0; i < 7; i++ {
		_ = os.WriteFile(f+".bak-20261201-00000"+string(rune('0'+i)), nil, 0644)
	}
	_ = os.WriteFile(f+".bak-mine", nil, 0644)
	trimBackups(f)
	l, _ := filepath.Glob(f + ".bak-*")
	if len(l) != 6 || !sys.FileExists(f+".bak-mine") || sys.FileExists(f+".bak-20261201-000001") || !sys.FileExists(f+".bak-20261201-000006") {
		t.Fatalf("%v", l)
	}
}

// The server's default is user.Default, whether its model is loaded or not; it takes the context and vision of the
// model it points at (with an image rule: images).
func TestServerDefault(t *testing.T) {
	var list []apiModel
	if err := json.Unmarshal([]byte(`[{"id":"big","downloaded":true,"recipe":"llamacpp","recipe_options":{"ctx_size":262144}},
		{"id":"user.vis","downloaded":true,"recipe":"llamacpp","labels":["vision"]},
		{"id":"user.Default","recipe":"collection.router","components":["user.big","user.vis"],"routing":{"default_model":"user.big"}},
		{"id":"user.big-Vision","recipe":"collection.router","components":["user.big","user.vis"],"routing":{"default_model":"user.big"}},
		{"id":"user.huihui-ai-abl-27b","downloaded":true,"recipe":"llamacpp"}]`), &list); err != nil {
		t.Fatal(err)
	}
	mods := toModels(list)
	if d := serverDefault(mods); d != "user.Default" {
		t.Fatalf("default %q", d)
	}
	for _, m := range mods {
		switch m.ID {
		case "user.Default":
			if m.Context != 262144 || !m.Vision {
				t.Errorf("user.Default %+v", m)
			}
		case "user.big-Vision":
			if m.Context != 262144 || !m.Vision {
				t.Errorf("vision router %+v", m)
			}
		case "user.huihui-ai-abl-27b":
			if !m.Uncensored {
				t.Errorf("abl id not marked: %+v", m)
			}
		}
	}
	var rest []ManModel
	for _, m := range mods {
		if m.ID != "user.Default" {
			rest = append(rest, m)
		}
	}
	if serverDefault(rest) != "" {
		t.Error("no user.Default: no server default")
	}
}

// Hermes' config.yaml: llm-client sets the model endpoint and the helper's auxiliary tasks and keeps the user's
// other keys and comments; a second run changes nothing.
func TestHermesConfig(t *testing.T) {
	old := []byte(`# my Hermes settings
_config_version: 61

model:
  default: "anthropic/claude-opus-4.6"  # was OpenRouter
  provider: "openrouter"
  base_url: "https://openrouter.ai/api/v1"
  key_env: OPENROUTER_API_KEY
  context_length: 131072
auxiliary:
  vision:
    provider: "openrouter"
  title_generation:
    enabled: false
    provider: "openrouter"
    base_url: "https://openrouter.ai/api/v1"
    timeout: 30
terminal:
  backend: local
`)
	b, err := hermesConfig(old, "http://h:13305/api/v1", "user.Default", "user.Helper", true)
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]any
	if err := yaml.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	m := c["model"].(map[string]any)
	if m["provider"] != "custom" || m["base_url"] != "http://h:13305/api/v1" || m["default"] != "user.Default" ||
		m["api_key"] != "${LEMONADE_API_KEY}" || m["api_mode"] != "chat_completions" || m["key_env"] != nil || m["context_length"] != 131072 {
		t.Fatalf("model: %+v", m)
	}
	aux := c["auxiliary"].(map[string]any)
	tg := aux["title_generation"].(map[string]any)
	if tg["provider"] != "main" || tg["model"] != "user.Helper" || tg["base_url"] != nil || tg["enabled"] != false || tg["timeout"] != 30 {
		t.Fatalf("title_generation: %+v", tg)
	}
	if cp := aux["compression"].(map[string]any); cp["provider"] != "main" || cp["model"] != "user.Helper" {
		t.Fatalf("compression: %+v", cp)
	}
	if aux["vision"].(map[string]any)["provider"] != "openrouter" || c["terminal"].(map[string]any)["backend"] != "local" || c["_config_version"] != 61 {
		t.Fatalf("user keys lost: %s", b)
	}
	// Only our lines change (the old model and OpenRouter route lines); the user's lines (blank ones, comments,
	// spacing) stay as they were.
	for _, l := range strings.Split(string(old), "\n") {
		if !strings.Contains(l, "openrouter") && !strings.Contains(l, "OPENROUTER") && !strings.Contains(l, "claude") && !strings.Contains(string(b), l+"\n") {
			t.Errorf("line %q lost:\n%s", l, b)
		}
	}
	if !strings.Contains(string(b), `  default: "user.Default"  # was OpenRouter`+"\n") || !strings.Contains(string(b), "61\n\nmodel:\n") {
		t.Fatalf("value not replaced in place: %s", b)
	}
	// A flow-style mapping is written again from the parsed tree.
	b2, err := hermesConfig([]byte("# keep\nmodel: {default: x, context_length: 8192}\n"), "u", "user.Default", "", true)
	if err != nil || !strings.Contains(string(b2), "# keep") || !strings.Contains(string(b2), "context_length: 8192") ||
		!strings.Contains(string(b2), "default: user.Default") {
		t.Fatalf("flow style: %v %s", err, b2)
	}
	if again, _ := hermesConfig(b2, "u", "user.Default", "", true); string(again) != string(b2) {
		t.Fatalf("second run changed the file: %s", again)
	}
	again, err := hermesConfig(b, "http://h:13305/api/v1", "user.Default", "user.Helper", true)
	if err != nil || string(again) != string(b) {
		t.Fatalf("second run changed the file: %v\n%s", err, again)
	}
	// No key: no api_key; no helper: auxiliary untouched; a missing file and model: "name" become mappings.
	b, err = hermesConfig([]byte("model: some-model\n"), "http://h:13305/api/v1", "user.Default", "", false)
	if err != nil {
		t.Fatal(err)
	}
	c = nil
	_ = yaml.Unmarshal(b, &c)
	if m := c["model"].(map[string]any); m["default"] != "user.Default" || m["api_key"] != nil || c["auxiliary"] != nil {
		t.Fatalf("%s", b)
	}
	if b, err = hermesConfig(nil, "u", "d", "h", true); err != nil || !strings.Contains(string(b), "provider: custom") {
		t.Fatalf("%v %s", err, b)
	}
	if _, err := hermesConfig([]byte("- a\n- b\n"), "u", "d", "", true); err == nil {
		t.Fatal("a list at the top level must be refused")
	}
	if _, err := hermesConfig([]byte("model: [\n"), "u", "d", "", true); err == nil {
		t.Fatal("broken YAML must be refused")
	}
}

// Hermes' .env: our key line is set or replaced (also an export line, duplicates dropped), other lines stay.
func TestHermesEnv(t *testing.T) {
	old := "# keys\nOPENROUTER_API_KEY=sk-or\nexport LEMONADE_API_KEY=old\nLEMONADE_API_KEY = older\nTELEGRAM_TOKEN=t"
	got := hermesEnv(old, "LEMONADE_API_KEY", "new")
	if want := "# keys\nOPENROUTER_API_KEY=sk-or\nLEMONADE_API_KEY=new\nTELEGRAM_TOKEN=t\n"; got != want {
		t.Fatalf("%q", got)
	}
	if got := hermesEnv("", "LEMONADE_API_KEY", `a b"c`); got != "LEMONADE_API_KEY=\"a b\\\"c\"\n" {
		t.Fatalf("%q", got)
	}
}

// With Hermes installed, writeHermes writes config.yaml and a private .env (backing up the old files) and
// keeps the user's settings; without it, nothing is written.
func TestWriteHermes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", "")
	t.Setenv("PATH", t.TempDir()) // no hermes command
	o := &Options{}
	if f := writeHermes(o, home, "http://h:13305/api/v1", "K", "user.Default", "user.Helper"); f != nil || sys.FileExists(filepath.Join(home, ".hermes")) {
		t.Fatalf("not installed: %v", f)
	}
	dir := filepath.Join(home, ".hermes")
	_ = os.MkdirAll(dir, 0700)
	_ = os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("memory:\n  memory_enabled: true\n"), 0644)
	_ = os.WriteFile(filepath.Join(dir, ".env"), []byte("OTHER=1\n"), 0644)
	if f := writeHermes(o, home, "http://h:13305/api/v1", "K", "user.Default", "user.Helper"); len(f) != 2 {
		t.Fatalf("files: %v", f)
	}
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	fi, _ := os.Stat(filepath.Join(dir, ".env"))
	if string(env) != "OTHER=1\nLEMONADE_API_KEY=K\n" || fi.Mode().Perm() != 0600 {
		t.Fatalf(".env %q %o", env, fi.Mode().Perm())
	}
	conf, _ := os.ReadFile(filepath.Join(dir, "config.yaml"))
	if !strings.Contains(string(conf), "memory_enabled: true") || !strings.Contains(string(conf), "default: user.Default") || strings.Contains(string(conf), "K\n") {
		t.Fatalf("config.yaml: %s", conf)
	}
	if l, _ := filepath.Glob(filepath.Join(dir, "*.bak-*")); len(l) != 2 {
		t.Fatalf("backups: %v", l)
	}
}
