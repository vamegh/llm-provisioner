package config

import (
	"encoding/json"
	"fmt"
	"sort"

	"llm-provisioner/internal/sys"
)

// Changes lists what differs between the settings of the last successful run (old) and now (new):
// one line per changed top-level setting, and per model (by id) one line per changed field.
func Changes(old, new Settings) []string {
	om, nm := flat(old), flat(new)
	keys := map[string]bool{}
	for k := range om {
		keys[k] = true
	}
	for k := range nm {
		keys[k] = true
	}
	var ks []string
	for k := range keys {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	var out []string
	for _, k := range ks {
		a, aok := om[k]
		b, bok := nm[k]
		switch {
		case !aok:
			out = append(out, fmt.Sprintf("%s: added (%s)", k, b))
		case !bok:
			out = append(out, fmt.Sprintf("%s: removed (was %s)", k, a))
		case a != b:
			out = append(out, fmt.Sprintf("%s: %s -> %s", k, a, b))
		}
	}
	return out
}

// flat turns settings into "key" -> value text; models become "model <id> <field>".
func flat(s Settings) map[string]string {
	m := map[string]string{}
	cat := s.ModelCatalog
	s.ModelCatalog = nil
	var top map[string]any
	b, _ := json.Marshal(s)
	_ = json.Unmarshal(b, &top)
	for k, v := range top {
		m[k] = text(v)
	}
	for _, mo := range cat {
		var f map[string]any
		b, _ := json.Marshal(mo)
		_ = json.Unmarshal(b, &f)
		for k, v := range f {
			if k == "id" {
				continue
			}
			m["model "+mo.ID+" "+k] = text(v)
		}
	}
	return m
}

func text(v any) string {
	switch x := v.(type) {
	case string:
		return fmt.Sprintf("%q", x)
	case map[string]any, []any:
		b, _ := json.Marshal(x)
		return string(b)
	}
	return fmt.Sprint(v)
}

// ShowChanges prints what changed since the last successful run (nothing on the first run).
func ShowChanges(o *Options) {
	raw := sys.StateApplied()
	if raw == nil {
		sys.Info("no earlier run recorded in %s: everything is applied as new", sys.StatePath)
		return
	}
	var old Settings
	if err := json.Unmarshal(raw, &old); err != nil {
		sys.Warn("cannot read the last applied settings in %s: %v", sys.StatePath, err)
		return
	}
	ch := Changes(old, o.Settings)
	if len(ch) == 0 {
		sys.Info("no setting changed since the last run")
		return
	}
	sys.Info("changes since the last run (%d):", len(ch))
	for _, c := range ch {
		fmt.Println("    " + c)
	}
}

// RecordApplied saves the settings of this run as the last applied ones.
func RecordApplied(o *Options) {
	b, err := json.Marshal(o.Settings)
	if err != nil {
		sys.Warn("cannot record the applied settings: %v", err)
		return
	}
	sys.SetStateApplied(b)
}
