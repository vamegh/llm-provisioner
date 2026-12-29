package models

import (
	"strings"
	"testing"

	"llm-provisioner/internal/config"
)

// agentRows: a 40 GiB main model without vision, the recommended 4B helper (vision) and a stronger 8 GiB agent model
// without vision.
func agentRows(t *testing.T) (small, agent, h config.Model, rows []config.Model) {
	h = catalogModel(t, "unsloth-qwen35-4b-helper")
	h.Install = true
	small = config.Model{ID: "small", Type: "chat", Source: "o/r:Q", RAMGiB: 40, Install: true, Options: config.ModelOptions{Ctx: 32768}}
	agent = config.Model{ID: "agent", Type: "chat", Source: "o/r:Q", RAMGiB: 8, Install: true, Options: config.ModelOptions{Ctx: 32768}}
	return small, agent, h, []config.Model{small, agent, h}
}

// The agent helper's default is the main helper: the same pick, no extra memory, nothing more loaded.
func TestAgentHelperDefault(t *testing.T) {
	e := menuEnv(t, false)
	e.HW.GTT = 120
	small, _, h, rows := agentRows(t)
	p := resolveHelpers(e, rows, small)
	if len(p) != 5 || p[0].Role != roleMain || p[1].Role != roleAgent || p[2].Role != roleVision || p[3].Role != roleVoice || p[4].Role != roleSTT {
		t.Fatalf("roles order: %+v", p)
	}
	if !p[1].Self || p[1].Chosen || !strings.Contains(p[1].Why, "main helper") {
		t.Fatalf("default agent helper with the model as its own main helper: %+v", p[1])
	}
	small.Helpers = &config.HelperSet{Main: h.ID}
	rows[0] = small
	p = resolveHelpers(e, rows, small)
	if p[1].Model.ID != h.ID || p[1].Self || p[1].Chosen || p[1].Place != p[0].Place || !p[1].Fits {
		t.Fatalf("default agent helper = the main helper: %+v / %+v", p[0], p[1])
	}
	if n, _ := loadedAtOnce(e, rows); n != 2 {
		t.Errorf("the default agent helper loads nothing more: %d", n)
	}
	// none is not a choice: the default
	small.Helpers = &config.HelperSet{Main: h.ID, Agent: "none"}
	rows[0] = small
	if p = resolveHelpers(e, rows, small); p[1].Model.ID != h.ID || p[1].Chosen {
		t.Fatalf("agent none = the default: %+v", p[1])
	}
	e.O.Catalog = rows
	if tg, img := agentRoute(e, small); tg != lemonadeID(h) || img != "" {
		t.Fatalf("user.Agent follows the main helper: %q %q", tg, img)
	}
}

// A chosen agent helper takes memory next to the main model and its main helper, is loaded pinned like it, and
// user.Agent sends images to the vision helper when it has no vision.
func TestAgentHelperChosen(t *testing.T) {
	e := menuEnv(t, false)
	e.HW.GTT = 120
	small, agent, h, rows := agentRows(t)
	small.Helpers = &config.HelperSet{Main: h.ID, Agent: agent.ID}
	rows[0] = small
	p := resolveHelpers(e, rows, small)
	if p[1].Model.ID != agent.ID || !p[1].Chosen || !p[1].Fits || p[1].Place != placeIGPU {
		t.Fatalf("chosen agent helper: %+v", p[1])
	}
	if p[2].Model.ID != h.ID || !strings.Contains(p[2].Why, "main helper has vision") {
		t.Fatalf("vision from the main helper: %+v", p[2])
	}
	if n, why := loadedAtOnce(e, rows); n != 3 || !strings.Contains(why, agent.ID) {
		t.Errorf("main model + main helper + agent helper: %d (%s)", n, why)
	}
	e.O.Catalog = rows
	if tg, img := agentRoute(e, small); tg != lemonadeID(agent) || img != lemonadeID(h) {
		t.Fatalf("user.Agent: %q images %q", tg, img)
	}
	if tg, img := helperRoute(e, small); tg != lemonadeID(h) || img != "" {
		t.Fatalf("user.Helper stays on the main helper: %q %q", tg, img)
	}
	ids, _ := helpersOnEGPU(e, small)
	if !strings.Contains(strings.Join(ids, ","), lemonadeID(agent)) {
		t.Errorf("the agent helper is unloaded for ComfyUI like the main one: %v", ids)
	}
	// the agent helper does not count as the main model
	l := []loadedModel{{Name: lemonadeID(agent)}, {Name: lemonadeID(small)}}
	if m, ok := loadedMain(e, rows, l); !ok || m.ID != small.ID {
		t.Fatalf("loaded main: %v %v", m.ID, ok)
	}
	// self: the model does its own subagent work
	small.Helpers = &config.HelperSet{Main: h.ID, Agent: "self"}
	rows[0] = small
	if p = resolveHelpers(e, rows, small); !p[1].Self || !p[1].Chosen {
		t.Fatalf("agent self: %+v", p[1])
	}
	if tg, _ := agentRoute(e, small); tg != lemonadeID(small) {
		t.Fatalf("agent self routes to the main model: %q", tg)
	}
}

// The HELPER menu's agent list: "the main helper" (the default) first, then the model itself, then the chat models
// that run next to it; the choices are stored as "", "self" and the id.
func TestAgentHelperMenu(t *testing.T) {
	m := testMenu(t, false)
	h := m.goTo(t, "unsloth-qwen35-4b-helper")
	h.Install = true
	r := m.goTo(t, "unsloth-qwen38-27b")
	r.Install = true
	r.Helpers = &config.HelperSet{Main: h.ID}
	c := helperCandidates(m.e, m.rows, *r, roleAgent)
	if len(c) < 3 || !c[0].Default || c[0].name() != "the main helper" || !c[1].Self {
		t.Fatalf("agent candidates: %+v", c)
	}
	found := false
	for _, x := range c[2:] {
		if x.Model.ID == h.ID {
			found = true
		}
		if !servedChat(x.Model) {
			t.Errorf("not a chat model: %s", x.Model.ID)
		}
	}
	if !found {
		t.Fatalf("the main helper's model is a candidate too: %+v", c)
	}
	m.helperRole = roleAgent
	acts := m.helperActs(r)
	if !strings.Contains(acts[0].label, "the main helper ("+h.ID+")") || !acts[0].on {
		t.Fatalf("default entry: %+v", acts[0])
	}
	m.setHelper(r, roleAgent, c[1])
	if r.Helpers == nil || r.Helpers.Agent != "self" {
		t.Fatalf("self: %+v", r.Helpers)
	}
	m.setHelper(r, roleAgent, c[0])
	if r.Helpers == nil || r.Helpers.Agent != "" || r.Helpers.Main != h.ID {
		t.Fatalf("default: %+v", r.Helpers)
	}
	if s := m.helpHelper(*r); !strings.Contains(s, AgentRouter) || !strings.Contains(s, "Agent helper") {
		t.Fatalf("help:\n%s", s)
	}
}

// user.Agent has the policy of user.Helper under its own name, with and without the image rule.
func TestAgentRouterPolicy(t *testing.T) {
	p := agentRouterPolicy("user.a", "")
	rt := p["routing"].(map[string]any)
	rules := rt["rules"].([]any)
	if p["model_name"] != AgentRouter || rt["default_model"] != "user.a" || len(rules) != 1 || rules[0].(map[string]any)["id"] != "agent" {
		t.Fatalf("policy: %+v", p)
	}
	p = agentRouterPolicy("user.a", "user.v")
	rules = p["routing"].(map[string]any)["rules"].([]any)
	img := rules[0].(map[string]any)
	if len(rules) != 2 || img["route_to"] != "user.v" || img["match"].(map[string]any)["has_images"] != true ||
		!strings.Contains(img["outputs"].(map[string]any)["reason"].(string), "agent helper") || rules[1].(map[string]any)["route_to"] != "user.a" {
		t.Fatalf("image rule: %v", rules)
	}
	if c := p["components"].([]string); len(c) != 2 {
		t.Fatalf("components %v", c)
	}
	if len(agentRouterPolicy("user.v", "user.v")["routing"].(map[string]any)["rules"].([]any)) != 1 {
		t.Fatal("no image rule to itself")
	}
	if helperRouterPolicy("user.a", "")["model_name"] != HelperRouter {
		t.Fatal("user.Helper keeps its name")
	}
}

// A model chosen only as an agent helper is a helper model: plain eval --helper runs it and EVAL shows its helper
// score. A model naming itself, or "self", adds nothing.
func TestIsHelperModelAgent(t *testing.T) {
	small, agent, _, rows := agentRows(t)
	if IsHelperModel(rows, agent) {
		t.Fatalf("the agent model is no helper before it is chosen")
	}
	small.Helpers = &config.HelperSet{Agent: agent.ID}
	rows[0] = small
	if !IsHelperModel(rows, agent) {
		t.Errorf("a model chosen as the agent helper is a helper model")
	}
	agent.HelperEval = &config.HelperEvalResult{Score: 78}
	rows[1] = agent
	if c := helperEvalCell(rows, agent); c != "78h" {
		t.Errorf("EVAL cell of an agent helper: %q", c)
	}
	small.Helpers = &config.HelperSet{Agent: "self"}
	rows[0] = small
	agent.Helpers = &config.HelperSet{Agent: agent.ID}
	rows[1] = agent
	if IsHelperModel(rows, agent) || IsHelperModel(rows, small) {
		t.Errorf("self and a model naming itself are not helper models")
	}
}
