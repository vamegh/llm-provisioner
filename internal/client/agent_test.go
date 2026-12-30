package client

import "testing"

// When the server lists user.Agent, the helper, explore and general subagents and the session summaries use it;
// only the titles stay on user.Helper. Without it everything goes to user.Helper (older servers).
func TestAgentsUseAgentHelper(t *testing.T) {
	list := []apiModel{
		{ID: "user.Main", Downloaded: true, Recipe: "llamacpp", ContextLength: 131072},
		{ID: "user.Helper", Recipe: "collection.router"},
		{ID: "user.Agent", Recipe: "collection.router"},
	}
	m := toModels(list)
	for _, x := range m {
		if x.ID == "user.Agent" && (!x.Agent || x.Helper || x.Vision) {
			t.Errorf("user.Agent: %+v", x)
		}
	}
	if helperID(m) != "user.Helper" || agentID(m) != "user.Agent" {
		t.Fatalf("helper %q agent %q", helperID(m), agentID(m))
	}
	a := agents(m)
	model := func(k string) any { return a[k].(map[string]any)["model"] }
	if model("helper") != "lemonade/user.Agent" || model("explore") != "lemonade/user.Agent" ||
		model("general") != "lemonade/user.Agent" || model("summary") != "lemonade/user.Agent" ||
		model("title") != "lemonade/user.Helper" || a["compaction"] != nil {
		t.Fatalf("agents %+v", a)
	}
	a = agents(toModels(list[:2]))
	if a["helper"].(map[string]any)["model"] != "lemonade/user.Helper" || a["explore"].(map[string]any)["model"] != "lemonade/user.Helper" {
		t.Fatalf("without user.Agent: %+v", a)
	}
}
