package client

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"llm-provisioner/internal/sys"
)

// Hermes Agent (https://github.com/NousResearch/hermes-agent) keeps its settings in ~/.hermes/config.yaml and its
// secrets in ~/.hermes/.env. Its own "Custom endpoint" setup (hermes model) writes model.provider: custom,
// model.base_url, model.default and model.api_key: ${VAR} with the key in .env; llm-client writes the same.

// hermesKeyEnv is the .env variable that holds the Lemonade API key (config.yaml only references it).
const hermesKeyEnv = "LEMONADE_API_KEY"

// hermesAuxTasks are Hermes' auxiliary tasks that get the helper model: the same jobs OpenCode gives it
// (titles and summaries). Vision and the other tasks stay on Hermes' default, the main model.
var hermesAuxTasks = []string{"title_generation", "compression"}

// hermesHome is Hermes' folder: $HERMES_HOME, else ~/.hermes.
func hermesHome(home string) string {
	if h := strings.TrimSpace(os.Getenv("HERMES_HOME")); h != "" {
		return h
	}
	return filepath.Join(home, ".hermes")
}

// hstep is one key llm-client owns in config.yaml: path is the mapping that holds it, del removes the key.
type hstep struct {
	path     []string
	key, val string
	del      bool
}

// hermesSteps are the keys llm-client sets (and the ones it removes) in Hermes' config.yaml. withKey:
// model.api_key references the key in .env; helper "" leaves the auxiliary tasks alone.
func hermesSteps(url, model, helper string, withKey bool) []hstep {
	m := []string{"model"}
	s := []hstep{{path: m, key: "provider", val: "custom"}, {path: m, key: "base_url", val: url},
		{path: m, key: "default", val: model}, {path: m, key: "api_mode", val: "chat_completions"}}
	if withKey {
		s = append(s, hstep{path: m, key: "api_key", val: "${" + hermesKeyEnv + "}"})
	} else {
		s = append(s, hstep{path: m, key: "api_key", del: true}) // a key for another endpoint must not go to this one
	}
	// Hermes' setup drops these too: a key_env pointer outranks api_key, "api" is an old spelling of base_url.
	for _, k := range []string{"key_env", "api_key_env", "api"} {
		s = append(s, hstep{path: m, key: k, del: true})
	}
	if helper != "" {
		for _, t := range hermesAuxTasks {
			// provider "main" is the endpoint of model: above. Hermes takes a task's route keys together, so a
			// base_url or key left from another provider would send user.Helper there.
			p := []string{"auxiliary", t}
			s = append(s, hstep{path: p, key: "provider", val: "main"}, hstep{path: p, key: "model", val: helper})
			for _, k := range []string{"base_url", "api_key", "api_mode", "key_env", "api_key_env"} {
				s = append(s, hstep{path: p, key: k, del: true})
			}
		}
	}
	return s
}

// entry is the key and value nodes of key in a YAML mapping (nil, nil when missing or m is nil).
func entry(m *yaml.Node, key string) (*yaml.Node, *yaml.Node) {
	if m == nil {
		return nil, nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i], m.Content[i+1]
		}
	}
	return nil, nil
}

func strNode(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }

// desired is the mapping the steps give the path prefix (used when llm-client creates it).
func desired(steps []hstep, prefix []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, s := range steps {
		if s.del || len(s.path) < len(prefix) || !slices.Equal(s.path[:len(prefix)], prefix) {
			continue
		}
		if len(s.path) == len(prefix) {
			n.Content = append(n.Content, strNode(s.key), strNode(s.val))
		} else if sub := s.path[len(prefix)]; func() bool { k, _ := entry(n, sub); return k == nil }() {
			n.Content = append(n.Content, strNode(sub), desired(steps, s.path[:len(prefix)+1]))
		}
	}
	return n
}

// hermesConfig sets the keys llm-client owns in Hermes' config.yaml (old: its current text, empty when missing)
// and leaves everything else as it is. It edits only the lines of those keys, so the user's comments, blank lines
// and order stay; a file whose layout that cannot handle (flow style, multi-line values) is re-encoded from the
// parsed tree instead (comments kept, some spacing lost). It returns old when nothing needs to change, so the
// file is not rewritten.
func hermesConfig(old []byte, url, model, helper string, withKey bool) ([]byte, error) {
	steps := hermesSteps(url, model, helper, withKey)
	var doc yaml.Node
	if err := yaml.Unmarshal(old, &doc); err != nil {
		return nil, fmt.Errorf("it is not valid YAML: %v", err)
	}
	if len(doc.Content) > 0 && doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("its top level is not a mapping")
	}
	if holds(&doc, steps) {
		return old, nil
	}
	text := strings.TrimSuffix(string(old), "\n")
	lines := strings.Split(text, "\n")
	if text == "" {
		lines = nil
	}
	for range 4 * len(steps) { // each round fixes one step; a step never needs more than its path length + 1
		from, to, repl, done, ok := nextEdit(&doc, lines, steps)
		if done {
			return []byte(strings.Join(lines, "\n") + "\n"), nil
		}
		if !ok {
			break
		}
		lines = slices.Concat(lines[:from], repl, lines[to:])
		doc = yaml.Node{}
		if yaml.Unmarshal([]byte(strings.Join(lines, "\n")), &doc) != nil {
			break
		}
	}
	return hermesTree(old, steps)
}

// nextEdit finds the first step the file does not satisfy and gives its line edit: lines[from:to] become repl.
// done: every step holds; !ok: the file has a layout the line edit does not handle.
func nextEdit(doc *yaml.Node, lines []string, steps []hstep) (from, to int, repl []string, done, ok bool) {
	var root *yaml.Node
	if len(doc.Content) > 0 {
		root = doc.Content[0]
	}
	if root != nil && root.Style&yaml.FlowStyle != 0 {
		return 0, 0, nil, false, false
	}
	// insert puts new lines as the first entries of mapping node (the value of parentKey; the top level: at the end).
	insert := func(node, parentKey *yaml.Node, add func(indent int) []string) (int, int, []string, bool, bool) {
		if parentKey == nil {
			indent := 0
			if node != nil && len(node.Content) > 0 {
				indent = node.Content[0].Column - 1
			}
			return len(lines), len(lines), add(indent), false, true
		}
		return parentKey.Line, parentKey.Line, add(node.Content[0].Column - 1), false, true
	}
next:
	for _, s := range steps {
		node, parentKey := root, (*yaml.Node)(nil)
		for j, p := range s.path {
			k, v := entry(node, p)
			block := func(indent int) []string { return blockLines(p, desired(steps, s.path[:j+1]), indent) }
			switch {
			case k == nil && s.del:
				continue next
			case k == nil:
				return insert(node, parentKey, block)
			case v.Kind != yaml.MappingNode && s.del:
				continue next
			case v.Kind != yaml.MappingNode: // model: "name" or an empty auxiliary:
				if !oneLine(k, v, lines) {
					return 0, 0, nil, false, false
				}
				b := block(k.Column - 1)
				b[0] += commentTail(lines[k.Line-1], v.LineComment)
				return k.Line - 1, k.Line, b, false, true
			case v.Style&yaml.FlowStyle != 0:
				return 0, 0, nil, false, false
			}
			node, parentKey = v, k
		}
		k, v := entry(node, s.key)
		switch {
		case k == nil && s.del:
			continue
		case k == nil:
			return insert(node, parentKey, func(indent int) []string {
				return []string{strings.Repeat(" ", indent) + s.key + ": " + scalarText(s.val, 0)}
			})
		case !s.del && v.Kind == yaml.ScalarNode && v.Tag == "!!str" && v.Value == s.val:
			continue
		case !oneLine(k, v, lines):
			return 0, 0, nil, false, false
		case s.del:
			return k.Line - 1, k.Line, nil, false, true
		}
		line := []rune(lines[k.Line-1])
		return k.Line - 1, k.Line, []string{string(line[:v.Column-1]) + scalarText(s.val, v.Style) + commentTail(string(line), v.LineComment)}, false, true
	}
	return 0, 0, nil, true, true
}

// oneLine reports whether the scalar value v of key k is written whole on the key's line (so that line can be
// replaced or deleted alone).
func oneLine(k, v *yaml.Node, lines []string) bool {
	if v.Kind != yaml.ScalarNode || v.Line != k.Line || v.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 || k.Line > len(lines) {
		return false
	}
	line := []rune(lines[k.Line-1])
	if v.Column-1 > len(line) {
		return false
	}
	rest := string(line[v.Column-1:])
	if v.LineComment != "" {
		i := strings.LastIndex(rest, v.LineComment)
		if i < 0 {
			return false
		}
		rest = rest[:i]
	}
	rest = strings.TrimSpace(rest)
	switch {
	case v.Style&yaml.DoubleQuotedStyle != 0:
		return len(rest) >= 2 && rest[0] == '"' && rest[len(rest)-1] == '"'
	case v.Style&yaml.SingleQuotedStyle != 0:
		return len(rest) >= 2 && rest[0] == '\'' && rest[len(rest)-1] == '\''
	case v.Tag == "!!null":
		return rest == "" || rest == v.Value
	}
	return rest == v.Value
}

// commentTail is the line's comment with the spaces before it ("" without one).
func commentTail(line, comment string) string {
	if comment == "" {
		return ""
	}
	i := strings.LastIndex(line, comment)
	if i < 0 {
		return "  " + comment
	}
	j := i
	for j > 0 && (line[j-1] == ' ' || line[j-1] == '\t') {
		j--
	}
	return line[j:]
}

// scalarText is val written as a YAML string, in the user's quote style when it had one.
func scalarText(val string, style yaml.Style) string {
	b, _ := yaml.Marshal(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: val, Style: style & (yaml.DoubleQuotedStyle | yaml.SingleQuotedStyle)})
	return strings.TrimSuffix(string(b), "\n")
}

// blockLines is "key:" with the mapping val below it, indented by indent spaces (two more per level).
func blockLines(key string, val *yaml.Node, indent int) []string {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	_ = enc.Encode(&yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{strNode(key), val}})
	_ = enc.Close()
	l := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	for i := range l {
		l[i] = strings.Repeat(" ", indent) + l[i]
	}
	return l
}

// holds reports whether the parsed file already has every step.
func holds(doc *yaml.Node, steps []hstep) bool {
	for _, s := range steps {
		var m *yaml.Node
		if len(doc.Content) > 0 {
			m = doc.Content[0]
		}
		for _, p := range s.path {
			if _, m = entry(m, p); m != nil && m.Kind != yaml.MappingNode {
				m = nil
			}
		}
		k, v := entry(m, s.key)
		if s.del && k != nil || !s.del && (v == nil || v.Kind != yaml.ScalarNode || v.Tag != "!!str" || v.Value != s.val) {
			return false
		}
	}
	return true
}

// hermesTree applies the steps to the parsed tree and encodes it again: the fallback of hermesConfig.
func hermesTree(old []byte, steps []hstep) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(old, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode}
	}
	if len(doc.Content) == 0 {
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	for _, s := range steps {
		m := doc.Content[0]
		for _, p := range s.path {
			k, v := entry(m, p)
			if k == nil {
				v = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				m.Content = append(m.Content, strNode(p), v)
			} else if v.Kind != yaml.MappingNode {
				*v = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", HeadComment: v.HeadComment, LineComment: v.LineComment}
			}
			m = v
		}
		k, v := entry(m, s.key)
		switch {
		case s.del && k != nil:
			i := slices.Index(m.Content, k)
			m.Content = slices.Delete(m.Content, i, i+2)
		case s.del:
		case k == nil:
			m.Content = append(m.Content, strNode(s.key), strNode(s.val))
		default:
			*v = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s.val, Style: v.Style & (yaml.DoubleQuotedStyle | yaml.SingleQuotedStyle),
				HeadComment: v.HeadComment, LineComment: v.LineComment, FootComment: v.FootComment}
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	_ = enc.Close()
	return buf.Bytes(), nil
}

// envLineKey is the variable a .env line assigns ("" for comments and other lines); like Hermes it accepts
// "export KEY=value" and "KEY = value".
func envLineKey(line string) string {
	s := strings.TrimSpace(line)
	if strings.HasPrefix(s, "#") {
		return ""
	}
	s = strings.TrimSpace(strings.TrimPrefix(s, "export "))
	k, _, ok := strings.Cut(s, "=")
	if !ok {
		return ""
	}
	return strings.TrimSpace(k)
}

// envQuote quotes a .env value the way Hermes does: only when it has whitespace, # or quotes.
func envQuote(v string) string {
	if !strings.ContainsAny(v, "#\"' \t\r\n") {
		return v
	}
	return `"` + strings.ReplaceAll(strings.ReplaceAll(v, `\`, `\\`), `"`, `\"`) + `"`
}

// hermesEnv sets name=value in the text of Hermes' .env and keeps the other lines (a second assignment of name
// is dropped, else it would win).
func hermesEnv(old, name, value string) string {
	line := name + "=" + envQuote(value)
	var out []string
	done := false
	for _, l := range strings.SplitAfter(old, "\n") {
		if l == "" {
			continue
		}
		if envLineKey(l) == name {
			if !done {
				out = append(out, line+"\n")
				done = true
			}
			continue
		}
		if !strings.HasSuffix(l, "\n") {
			l += "\n"
		}
		out = append(out, l)
	}
	if !done {
		out = append(out, line+"\n")
	}
	return strings.Join(out, "")
}

// writeHermes writes Hermes Agent's settings for the server when Hermes is installed (its folder exists or the
// hermes command is on PATH). It returns the files written or checked, nil when Hermes is not set up.
func writeHermes(o *Options, home, url, key, model, helper string) []string {
	dir := hermesHome(home)
	if !sys.FileExists(dir) && !sys.Have("hermes") {
		fmt.Println("Hermes Agent is not installed; to use it with this server, install it (https://github.com/NousResearch/hermes-agent) and run llm-client again.")
		return nil
	}
	conf := filepath.Join(dir, "config.yaml")
	old, err := os.ReadFile(conf)
	if err != nil && !os.IsNotExist(err) {
		sys.Warn("Hermes Agent not configured: cannot read %s: %v", conf, err)
		return nil
	}
	text, err := hermesConfig(old, url, model, helper, key != "")
	if err != nil {
		sys.Warn("Hermes Agent not configured: %s: %v (fix or move the file and run llm-client again)", conf, err)
		return nil
	}
	if !sys.FileExists(dir) && !o.DryRun {
		_ = os.MkdirAll(dir, 0700) // as Hermes makes it: it holds secrets
	}
	var files []string
	if key != "" {
		env := filepath.Join(dir, ".env")
		oldEnv, err := os.ReadFile(env)
		if err != nil && !os.IsNotExist(err) { // never replace a .env we could not read
			sys.Warn("Hermes Agent not configured: cannot read %s: %v", env, err)
			return nil
		}
		envText := hermesEnv(string(oldEnv), hermesKeyEnv, key)
		if o.DryRun && envText != string(oldEnv) {
			sys.Dry("%s would set %s=<hidden> (other lines kept)", env, hermesKeyEnv)
		}
		clientWrite(o, env, envText, 0600) // the API key: private
		files = append(files, env)
	}
	mode := os.FileMode(0600) // Hermes keeps config.yaml private itself; an existing file keeps its mode
	if fi, err := os.Stat(conf); err == nil {
		mode = fi.Mode().Perm()
	}
	if o.DryRun && string(text) != string(old) {
		aux := ""
		if helper != "" {
			aux = fmt.Sprintf(", auxiliary.{%s}: provider main, model %s", strings.Join(hermesAuxTasks, ","), helper)
		}
		sys.Dry("%s would set model: provider custom, base_url %s, default %s, api_mode chat_completions%s%s (other keys kept)",
			conf, url, model, map[bool]string{true: ", api_key ${" + hermesKeyEnv + "}", false: ""}[key != ""], aux)
	}
	clientWrite(o, conf, string(text), mode)
	return append([]string{conf}, files...)
}

// nvimNote tells Neovim users about opencode.nvim (https://github.com/nickjvandyke/opencode.nvim); llm-client
// does not touch the Neovim configuration.
const nvimNote = `Neovim: the opencode.nvim plugin connects Neovim to OpenCode started in the same project, so it uses the
OpenCode configuration just written (https://github.com/nickjvandyke/opencode.nvim; needs Neovim 0.12+, OpenCode v2+
and curl). With lazy.nvim, add this plugin spec, then run :checkhealth opencode:

  {
    "nickjvandyke/opencode.nvim",
    config = function()
      ---@type opencode.Opts
      vim.g.opencode_opts = {
        -- Your configuration, if any; goto definition on the type for details
      }

      -- Recommended/example keymaps
      vim.keymap.set("n",          "goo", function() return require("opencode").operator() .. "_" end, { desc = "Mention line to OpenCode",   expr = true })
      vim.keymap.set({ "n", "x" }, "go",  function() return require("opencode").operator() end,        { desc = "Mention motion to OpenCode", expr = true })
    end,
  }
`
