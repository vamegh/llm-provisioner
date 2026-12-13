package client

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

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
	if a["helper"].(map[string]any)["mode"] != "subagent" || a["title"].(map[string]any)["model"] != "lemonade/user.Helper" {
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
