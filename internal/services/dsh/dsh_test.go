package dsh

import (
	"encoding/json"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"llm-provisioner/internal/services/models"
)

func TestSatisfies(t *testing.T) {
	alpha4 := "^24.22.3 || >=26.13.1"
	for v, want := range map[string]bool{
		"v24.23.0": true, "v24.22.3": true, "v24.22.2": false, "v25.1.0": false, "v26.13.1": true, "v27.0.0": true,
		"v24.9.0": false, "v22.22.2": false,
	} {
		if got := satisfies(v, alpha4); got != want {
			t.Errorf("%s in %q: %v, want %v", v, alpha4, got, want)
		}
	}
	if !satisfies("v24.9.0", ">=24.9.0") || satisfies("v20.19.2", ">=24.9.0") || !satisfies("v1.0.0", "") {
		t.Error(">= / empty range")
	}
	if !satisfies("v24.1.0", "24.x") || satisfies("v25.0.0", "24") || !satisfies("v24.2.9", "~24.2.1") || satisfies("v24.3.0", "~24.2.1") {
		t.Error("major-only / tilde")
	}
}

func TestPickNode(t *testing.T) {
	var list []nodeRelease
	_ = json.Unmarshal([]byte(`[{"version":"v26.13.1","lts":false},{"version":"v25.9.0","lts":false},
		{"version":"v24.23.0","lts":"Krypton"},{"version":"v24.22.3","lts":"Krypton"},{"version":"v22.22.2","lts":"Jod"}]`), &list)
	if v, err := pickNode(list, "^24.22.3 || >=26.13.1"); err != nil || v != "v24.23.0" {
		t.Errorf("Node 24 is preferred: %s %v", v, err)
	}
	if v, err := pickNode(list, ">=26.0.0"); err != nil || v != "v26.13.1" {
		// no Node 24 meets it and v26 is not LTS: an error is also acceptable, but not another version
		if err == nil {
			t.Errorf("got %s", v)
		}
	}
	if v, err := pickNode(list, ">=22.0.0 <23.0.0"); err != nil || v != "v22.22.2" {
		t.Errorf("an LTS release when no Node 24 fits: %s %v", v, err)
	}
	if _, err := pickNode(list, ">=99.0.0"); err == nil {
		t.Error("no release meets it, no error")
	}
}

// The profile keeps what the user set in dsh and replaces only the Lemonade provider and the MCP row.
func TestProfileText(t *testing.T) {
	cur := `- id: llm-pi-ai
  config:
    providers:
      other:
        api: openai-completions
        baseURL: https://gw.example/v1
      lemonade:
        baseURL: http://old
- id: some-plugin
  config:
    x: 1
- insert:
    - id: mcp-server-lemonade
      name: '@deepseek-ai/dsh-mcp-manager/server'
      config: {serverName: lemonade}
    - id: mine
      name: other-row
`
	list := []models.AgentModel{{ID: "user.Main", Ctx: 131072}, {ID: "user.Main-Vision", Vision: true, Ctx: 131072}, {ID: "user.H-Helper", Vision: true, Ctx: 32768, Helper: true}}
	text, err := profileText(cur, 13305, 0, list, "KEY")
	if err != nil {
		t.Fatal(err)
	}
	var doc []map[string]any
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatalf("not YAML: %v\n%s", err, text)
	}
	if strings.Count(text, "mcp-server-lemonade") != 1 || !strings.Contains(text, "id: mine") || !strings.Contains(text, "some-plugin") || !strings.Contains(text, "gw.example") {
		t.Fatalf("user rows lost or MCP row doubled:\n%s", text)
	}
	if strings.Contains(text, "http://old") || !strings.Contains(text, "http://127.0.0.1:13305/api/v1") || !strings.Contains(text, "http://127.0.0.1:13305/mcp") || !strings.Contains(text, "Bearer KEY") {
		t.Fatalf("provider or MCP not written:\n%s", text)
	}
	again, _ := profileText(text, 13305, 0, list, "KEY")
	if again != text {
		t.Fatalf("not stable on a second run:\n%s\n---\n%s", text, again)
	}
	empty, err := profileText("", 13305, 0, list[:1], "")
	if err != nil || !strings.Contains(empty, "llm-pi-ai") || strings.Contains(empty, "Authorization") || !strings.Contains(empty, "- text") {
		t.Fatalf("new profile: %v\n%s", err, empty)
	}
	if mcpPart(text) == "" || mcpPart(text) != mcpPart(again) || mcpPart(cur) == mcpPart(text) {
		t.Fatalf("MCP part: old %q new %q", mcpPart(cur), mcpPart(text))
	}
	if other, _ := profileText(text, 13305, 0, list[:1], "KEY"); mcpPart(other) != mcpPart(text) {
		t.Fatal("a change of the model list must not count as an MCP change (no restart)")
	}
	if !strings.Contains(text, "user.Main-Vision") || !strings.Contains(text, "- image") {
		t.Fatalf("router / vision input missing:\n%s", text)
	}
}

// With ComfyUI on, the image MCP server gets its own row next to Lemonade's; it counts as an MCP change (restart),
// and turning ComfyUI off removes the row.
func TestProfileImagesRow(t *testing.T) {
	list := []models.AgentModel{{ID: "user.Main", Ctx: 131072}}
	plain, _ := profileText("", 13305, 0, list, "KEY")
	img, err := profileText(plain, 13305, 13307, list, "KEY")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(img, "mcp-server-images") != 1 || !strings.Contains(img, "http://127.0.0.1:13307/mcp") || strings.Count(img, "Bearer KEY") != 2 {
		t.Fatalf("images row:\n%s", img)
	}
	if again, _ := profileText(img, 13305, 13307, list, "KEY"); again != img {
		t.Fatalf("not stable:\n%s\n---\n%s", img, again)
	}
	if mcpPart(img) == mcpPart(plain) {
		t.Fatal("adding the images row must count as an MCP change")
	}
	if off, _ := profileText(img, 13305, 0, list, "KEY"); strings.Contains(off, "mcp-server-images") {
		t.Fatalf("images row kept with ComfyUI off:\n%s", off)
	}
}

// With user.Default on the server, dsh's default-model row (written by its model picker) is set to it, once.
func TestProfileDefaultRow(t *testing.T) {
	cur := `- config:
    model: user.Old-Name
    provider: lemonade
  id: agent-default-model
  name: '@deepseek-ai/dsh-agent-default-model'
`
	list := []models.AgentModel{{ID: "user.a", Ctx: 1000}, {ID: models.DefaultRouter, Ctx: 1000, Default: true}}
	text, err := profileText(cur, 13305, 0, list, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "user.Old-Name") || strings.Count(text, "id: agent-default-model") != 1 || !strings.Contains(text, "model: user.Default") {
		t.Fatalf("default row:\n%s", text)
	}
	if fresh, _ := profileText("", 13305, 0, list, ""); !strings.Contains(fresh, "model: user.Default") {
		t.Fatalf("new profile without the default row:\n%s", fresh)
	}
	if none, _ := profileText(cur, 13305, 0, list[:1], ""); !strings.Contains(none, "user.Old-Name") {
		t.Fatal("without user.Default the user's row must stay")
	}
}
