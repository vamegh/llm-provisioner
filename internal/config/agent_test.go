package config

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The agent helper role: set and read like main, saved as helpers.agent, self allowed, and LoadCatalog checks
// it takes a chat model of the catalog.
func TestHelperSetAgent(t *testing.T) {
	h := SetRole(nil, "agent", "unsloth-qwen35-4b-helper")
	if h.Role("agent") != "unsloth-qwen35-4b-helper" || h.Agent != "unsloth-qwen35-4b-helper" || h.Role("main") != "" || HelperRoleType["agent"] != "chat" {
		t.Fatalf("%+v", h)
	}
	if SetRole(h, "agent", "") != nil {
		t.Fatal("an empty set is nil")
	}
	for _, v := range []string{"unsloth-qwen35-4b-helper", "self", "none"} { // valid values
		o := agentConfig(t, v)
		LoadCatalog(o)
		for _, m := range o.Catalog {
			if m.ID == "unsloth-qwen38-27b" && (m.Helpers == nil || m.Helpers.Agent != v) {
				t.Fatalf("%s after save: %+v", v, m.Helpers)
			}
		}
	}
	// invalid values stop LoadCatalog (sys.Die): run in a child process
	if v := os.Getenv("AGENT_HELPER_VALUE"); v != "" {
		LoadCatalog(agentConfig(t, v))
		os.Exit(0)
	}
	for _, c := range []struct{ v, want string }{
		{"lemonade-kokoro-v1", "it takes a chat model"},
		{"no-such-model", "not in model_catalog (use a model id, none or self)"},
		{"unsloth-qwen38-27b", "names the model itself"},
	} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperSetAgent$")
		cmd.Env = append(os.Environ(), "AGENT_HELPER_VALUE="+c.v)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "helpers.agent") || !strings.Contains(string(out), c.want) {
			t.Errorf("agent %s: err %v, output:\n%s", c.v, err, out)
		}
	}
}

// agentConfig is a saved config whose unsloth-qwen38-27b has helpers.agent = v, loaded again.
func agentConfig(t *testing.T, v string) *Options {
	o := Defaults()
	o.ConfigFile = t.TempDir() + "/c.yaml"
	Load(o, o.ConfigFile)
	for i := range o.ModelCatalog {
		if o.ModelCatalog[i].ID == "unsloth-qwen38-27b" {
			o.ModelCatalog[i].Helpers = SetRole(nil, "agent", v)
		}
	}
	SaveQuiet(o)
	if b, err := os.ReadFile(o.ConfigFile); err != nil || !strings.Contains(string(b), "agent: "+v) {
		t.Fatalf("saved as helpers.agent: %v", err)
	}
	n := Defaults()
	n.ConfigFile = o.ConfigFile
	Load(n, n.ConfigFile)
	return n
}
