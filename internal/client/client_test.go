package client

import (
	"net/http"
	"net/http/httptest"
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

// The server's default is the chat model loaded without a pin (the helper is pinned).
func TestServerDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"all_models_loaded":[{"model_name":"user.Small-Helper","pinned":true},{"model_name":"lemonade-kokoro-v1","pinned":false},{"model_name":"user.Big","pinned":false}]}`))
	}))
	defer srv.Close()
	mods := []ManModel{{ID: "user.Big"}, {ID: "user.Small-Helper", Helper: true}}
	if d := serverDefault(srv.URL, "", mods); d != "user.Big" {
		t.Fatalf("default %q", d)
	}
}
