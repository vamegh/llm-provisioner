package models

import (
	"testing"

	"llm-provisioner/internal/config"
)

// TestEngineModels: Lemonade's registry models of the installed engines, chat only, fitting the iGPU; user
// registrations and models of engines that are not installed are left out; a publisher filter keeps one engine.
func TestEngineModels(t *testing.T) {
	mn := withDock(t) // 120 GiB iGPU
	list := []registryModel{
		{ID: "Qwen3.6-27B-Loom", Recipe: "loom", Checkpoint: "loom-fun/ggml-org-Qwen3.6-27B-loom", Labels: []string{"chat", "vision", "tool-calling"}, Size: 21.1},
		{ID: "Qwen4-35B-A3B-Halogen", Recipe: "halogen", Checkpoint: "peonist-ai/halogen-qwen4:q.hgn", Labels: []string{"chat"}, Size: 37.5, ContextLength: 65536},
		{ID: "GLM-5.3-Flash-Q2-DS4", Recipe: "ds4", Labels: []string{"chat"}, Size: 96.5},
		{ID: "Huge-Loom", Recipe: "loom", Labels: []string{"chat"}, Size: 200},
		{ID: "Embed-Loom", Recipe: "loom", Labels: []string{"embeddings"}, Size: 1},
		{ID: "gufo@x", Recipe: "gufo", Labels: []string{"chat"}, Size: 30, UserRegistered: true},
		{ID: "Llama-3", Recipe: "llamacpp", Labels: []string{"chat"}, Size: 5},
	}
	installed := map[string]bool{"loom": true, "halogen": true, "gufo": true}
	got := engineModels(mn.e, list, installed, nil)
	var ids []string
	for _, x := range got {
		ids = append(ids, x.ID)
	}
	if len(ids) != 2 || ids[0] != "Qwen4-35B-A3B-Halogen" || ids[1] != "Qwen3.6-27B-Loom" {
		t.Fatalf("models: %v", ids)
	}
	if got[1].Author != "loom" || got[1].Checkpoint == "" {
		t.Errorf("loom model: %+v", got[1])
	}
	if l := engineModels(mn.e, list, installed, []string{"loom"}); len(l) != 1 || l[0].ID != "Qwen3.6-27B-Loom" {
		t.Errorf("one engine: %+v", l)
	}
}

// TestEngineEntry: a ticked engine model becomes a lemonade-* entry Lemonade pulls, and the Update menu then
// shows it as in the models menu ([+]).
func TestEngineEntry(t *testing.T) {
	x := hubModel{ID: "Qwen3.6-27B-Loom", Author: "loom", Recipe: "loom", Checkpoint: "loom-fun/ggml-org-Qwen3.6-27B-loom",
		Labels: []string{"chat", "vision", "tool-calling"}, SizeGB: 21.1}
	taken := map[string]bool{"lemonade-qwen3.6-27b-loom": true}
	m := engineEntry(x, taken)
	if m.ID != "lemonade-qwen3.6-27b-loom-new" || m.Pull != "Qwen3.6-27B-Loom" || m.Recipe != "loom" || m.Type != "chat" ||
		m.SizeGB != 22 || m.RAMGiB != 24 || m.Family != "Qwen" || m.Install {
		t.Errorf("entry: %+v", m)
	}
	if !config.Model.Has(m, "vision") || !config.Model.Has(m, "tools") {
		t.Errorf("abilities: %v", m.Abilities)
	}
	h := engineEntry(hubModel{ID: "Qwen4-35B-A3B-Halogen", Recipe: "halogen", SizeGB: 37.5, Ctx: 262144}, map[string]bool{})
	if h.NativeCtx != 262144 || h.Options.Ctx != 65536 {
		t.Errorf("halogen context: %d / %d", h.NativeCtx, h.Options.Ctx)
	}
	mn := withDock(t)
	mn.rows = append(mn.rows, m)
	if mn.addedID("Qwen3.6-27B-Loom", "Qwen3.6-27B-Loom") != m.ID {
		t.Errorf("not shown as added: %v", mn.added("Qwen3.6-27B-Loom"))
	}
	if checkpointRepo("antirez/glm-5.3-flash-gguf:GLM-5.3-Flash-Q2.gguf") != "antirez/glm-5.3-flash-gguf" || checkpointRepo("/var/lib/x.gguf") != "" {
		t.Error("checkpointRepo")
	}
}
