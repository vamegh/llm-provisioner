package eval

// `llm-provision eval --helper`: the jobs a helper model does next to the big model (an earlier Python helper test
// ported to Go), with the same inputs for every model, through Lemonade's API, the model loaded where it
// runs as a helper (models.HelperLoad: the external GPU when there is one) with its catalog settings.
//   title     a title of at most 6 words for a short chat
//   summary   5 bullets from 30,000 characters of a project log (the answer is kept for a human read; only the
//             format, 5 bullet lines, is scored)
//   code      the firewall port list of hardening.go (openPorts / firewallApply; sshEffectivePorts or sshd -T;
//             sshPortsPlanned; the Lemonade port when listen is lan)
//   bug       the off-by-one of a small Go function (">= keep" must be "> keep")
//   json      fields of a log as JSON (exact values)
//   tools1/2  tool loops on a small in-memory repo (the default metrics port and its variable; the TODO count)
//   explore1-3 tool loops on the embedded llm-provisioner source snapshot (helper/repo): list_dir, grep, read_file
//   vision/2  (models with vision) a drawn screenshot and a benchmark table
// Each tool job runs helperRuns times (sampling is the model's own). Thinking is measured (reasoning_content), not
// scored: a helper should not think.
//
// Score weights (config.HelperEvalMax), 0-100: tools 20 (the share of the 6 runs that were right), explore 30 (of
// 9 runs: the hardest and most useful job, a subagent finding its way in a real code base), code 15 (code question
// 4 points -> 10, bug 5), json 10 (5 fields), title 5 (title 2.5, summary format 2.5), vision 20 (6 checks). A model
// without vision has the other 80 scaled to 100.

import (
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/services/models"
	"llm-provisioner/internal/sys"
)

// helperFS holds the inputs (input-log.md, input-hardening.go.txt) and a snapshot of this tool's source
// (repo/, every .go file stored as .go.txt so the go tool does not build it; the explore tools show the .go names).
//
//go:embed helper
var helperFS embed.FS

const (
	helperRuns   = 3                // runs of each tool and explore job
	toolTurns    = 10               // requests of one tool loop at most
	exploreTurns = 16               // requests of one explore loop at most
	helperWait   = 15 * time.Minute // the longest one request may take
	grepLimit    = 40               // matches grep returns at most
	readLimit    = 200              // lines read_file returns at most
	logChars     = 30000            // the summary job's part of the project log
)

// helperDir holds the helper results (one JSON file per model and run, with every answer). A subfolder: Rescore
// reads the chat eval's files in Dir.
var helperDir = filepath.Join(Dir, "helper")

// ---- requests -------------------------------------------------------------------------------------------------

// helperStats is what one request measured.
type helperStats struct {
	Seconds          float64 `json:"seconds"`
	Error            string  `json:"error,omitempty"`
	Finish           string  `json:"finish,omitempty"`
	ReasoningChars   int     `json:"reasoning_chars"`
	PromptTokens     int     `json:"prompt_tokens,omitempty"`
	CompletionTokens int     `json:"completion_tokens,omitempty"`
	GenTPS           float64 `json:"gen_tps,omitempty"`
	PromptTPS        float64 `json:"prompt_tps,omitempty"`
}

// toolCall is one tool call of an answer; the raw list goes back to the model unchanged.
type toolCall struct {
	ID       string `json:"id"`
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

// helperMsg is the answer's message.
type helperMsg struct {
	Content  string
	Calls    []toolCall
	RawCalls json.RawMessage
}

// helperChat sends one chat request (tools: nil = none) and returns the message and what it measured.
func helperChat(e *env.Env, model string, msgs []any, tools []any, maxTokens int) (helperMsg, helperStats) {
	body := map[string]any{"model": model, "messages": msgs, "max_tokens": maxTokens}
	if tools != nil {
		body["tools"] = tools
	}
	t0 := time.Now()
	out, err := lemonade.PostWait(e, "/api/v1/chat/completions", body, helperWait)
	st := helperStats{Seconds: round(time.Since(t0).Seconds(), 2)}
	if err != nil {
		st.Error = cut(err.Error()+": "+sys.FirstLines(string(out), 3), 300)
		return helperMsg{}, st
	}
	var r struct {
		Choices []struct {
			Message struct {
				Content   *string         `json:"content"`
				Reasoning string          `json:"reasoning_content"`
				ToolCalls json.RawMessage `json:"tool_calls"`
			} `json:"message"`
			Finish string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
		} `json:"usage"`
		Timings struct {
			Predicted float64 `json:"predicted_per_second"`
			Prompt    float64 `json:"prompt_per_second"`
		} `json:"timings"`
	}
	if err := json.Unmarshal(out, &r); err != nil || len(r.Choices) == 0 {
		st.Error = cut("the answer is not a chat completion: "+sys.FirstLines(string(out), 3), 300)
		return helperMsg{}, st
	}
	c := r.Choices[0]
	st.Finish, st.ReasoningChars = c.Finish, len([]rune(c.Message.Reasoning))
	st.PromptTokens, st.CompletionTokens = r.Usage.Prompt, r.Usage.Completion
	st.GenTPS, st.PromptTPS = round(r.Timings.Predicted, 1), round(r.Timings.Prompt, 1)
	var m helperMsg
	if c.Message.Content != nil {
		m.Content = *c.Message.Content
	}
	if len(c.Message.ToolCalls) > 0 && string(c.Message.ToolCalls) != "null" {
		m.RawCalls = c.Message.ToolCalls
		_ = json.Unmarshal(c.Message.ToolCalls, &m.Calls)
	}
	return m, st
}

func round(x float64, d int) float64 {
	p := math.Pow(10, float64(d))
	return math.Round(x*p) / p
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// toolArgs are a call's arguments: a JSON object in a JSON string (as the OpenAI API sends them); anything else
// is a bad call (its arguments count as empty).
func toolArgs(raw json.RawMessage) (map[string]any, bool) {
	s := "{}"
	if len(raw) > 0 && string(raw) != "null" {
		if json.Unmarshal(raw, &s) != nil {
			return map[string]any{}, false
		}
		if s == "" {
			s = "{}"
		}
	}
	var a map[string]any
	if json.Unmarshal([]byte(s), &a) != nil || a == nil {
		return map[string]any{}, false
	}
	return a, true
}

func argStr(a map[string]any, k string) string {
	s, _ := a[k].(string)
	return s
}

// argInt reads a number (also one written as a string); 0 = missing.
func argInt(a map[string]any, k string) int {
	switch v := a[k].(type) {
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(v))
		return n
	}
	return 0
}

// toolRun is one run of a tool or explore job.
type toolRun struct {
	Seconds         float64 `json:"seconds"`
	Calls           int     `json:"calls"`
	BadCalls        int     `json:"bad_calls"`
	ReasoningChars  int     `json:"reasoning_chars"`
	Error           string  `json:"error,omitempty"`
	MaxPromptTokens int     `json:"max_prompt_tokens,omitempty"`
	Answer          string  `json:"answer"`
	Score           verdict `json:"score"`
	Turns           int     `json:"turns"`
}

// toolLoop asks a question with tools and runs the model's tool calls until it answers (at most turns requests).
func toolLoop(e *env.Env, model, system, question string, tools []any, run func(name string, args map[string]any) (string, bool), turns int) toolRun {
	msgs := []any{map[string]any{"role": "system", "content": system}, map[string]any{"role": "user", "content": question}}
	var r toolRun
	secs := 0.0
	for r.Turns = 1; r.Turns <= turns; r.Turns++ {
		msg, st := helperChat(e, model, msgs, tools, 2048)
		secs += st.Seconds
		r.ReasoningChars += st.ReasoningChars
		r.MaxPromptTokens = max(r.MaxPromptTokens, st.PromptTokens)
		if st.Error != "" {
			r.Error = st.Error
			break
		}
		if len(msg.Calls) == 0 {
			r.Answer = msg.Content
			break
		}
		msgs = append(msgs, map[string]any{"role": "assistant", "content": msg.Content, "tool_calls": msg.RawCalls})
		for _, tc := range msg.Calls {
			r.Calls++
			args, ok := toolArgs(tc.Function.Arguments)
			out, known := run(tc.Function.Name, args)
			if !ok {
				r.BadCalls++
			}
			if !known {
				r.BadCalls++
			}
			msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": tc.ID, "content": out})
		}
	}
	r.Turns = min(r.Turns, turns)
	r.Seconds = round(secs, 1)
	return r
}

// ---- scoring --------------------------------------------------------------------------------------------------

// verdict is the score of one answer: points of of, and what was checked.
type verdict struct {
	Points int             `json:"points"`
	Of     int             `json:"of"`
	Checks map[string]bool `json:"checks,omitempty"`
	Words  int             `json:"words,omitempty"`
}

// OK: every point.
func (v verdict) OK() bool { return v.Of > 0 && v.Points == v.Of }

func checks(names []string, ok ...bool) verdict {
	v := verdict{Of: len(ok), Checks: map[string]bool{}}
	for i, b := range ok {
		v.Checks[names[i]] = b
		if b {
			v.Points++
		}
	}
	return v
}

// has: the text holds every word (case-insensitive).
func has(text string, words ...string) bool {
	t := strings.ToLower(text)
	for _, w := range words {
		if !strings.Contains(t, strings.ToLower(w)) {
			return false
		}
	}
	return true
}

var (
	titleStrip = regexp.MustCompile(`["'*#]`)
	bugFixed   = regexp.MustCompile(`len\(names\)\s*>\s*keep`)
	jsonFence  = regexp.MustCompile("^```(json)?\\s*|\\s*```$")
	bulletLine = regexp.MustCompile(`^\s*([-*•+]|\d+[.)])\s+\S`)
	numberRe   = regexp.MustCompile(`\b(\d+)\b`)
	fiveRe     = regexp.MustCompile(`\b5\b`)
	threeRe    = regexp.MustCompile(`\b(3|three)\b`)
)

// scorePlain scores the answer of a plain job (the rules of helper-test.py; summary: the 5-bullet format only).
func scorePlain(name, a string) verdict {
	switch name {
	case "title":
		w := len(strings.Fields(titleStrip.ReplaceAllString(a, "")))
		v := checks([]string{"ok"}, w > 0 && w <= 6)
		v.Words = w
		return v
	case "summary":
		var l []string
		for _, x := range strings.Split(strings.TrimSpace(a), "\n") {
			if strings.TrimSpace(x) != "" {
				l = append(l, x)
			}
		}
		ok := len(l) == 5
		for _, x := range l {
			ok = ok && bulletLine.MatchString(x)
		}
		return checks([]string{"five_bullets"}, ok)
	case "code":
		v := checks([]string{"openPorts", "sshEffectivePorts", "sshPortsPlanned", "lan"},
			has(a, "openPorts") || has(a, "firewallApply"), has(a, "sshEffectivePorts") || has(a, "sshd -T"), has(a, "sshPortsPlanned"), has(a, "lan"))
		v.Checks["says_sshd_config"] = has(a, "sshd_config") && !has(a, "sshd -T") // noted, no points
		return v
	case "bug":
		return checks([]string{"ok"}, bugFixed.MatchString(a) || has(a, "keep - 1") || has(a, "keep-1") || has(a, "one too many"))
	case "json":
		names := []string{"service", "errors", "timeouts", "first_error", "models"}
		s := jsonFence.ReplaceAllString(strings.TrimSpace(a), "")
		fenced := strings.HasPrefix(strings.TrimSpace(a), "```")
		var j map[string]any
		if json.Unmarshal([]byte(s), &j) != nil {
			v := checks(names, false, false, false, false, false)
			v.Checks["valid"], v.Checks["fenced"] = false, fenced
			return v
		}
		ms, _ := j["models"].([]any)
		v := checks(names, j["service"] == "lemond", j["errors"] == 3.0, j["timeouts"] == 2.0, j["first_error"] == "10:03:40",
			len(ms) == 2 && ms[0] == "user.Helper" && ms[1] == "user.Main")
		v.Checks["valid"], v.Checks["fenced"] = true, fenced
		return v
	}
	return verdict{}
}

// scoreTool scores a tool job's answer (right or wrong).
func scoreTool(name, a string) verdict {
	if name == "tools1" {
		v := checks([]string{"ok"}, has(a, "9464", "MD_METRICS_PORT") && has(a, "config.go"))
		v.Checks["says_9090"] = strings.Contains(a, "9090") && !strings.Contains(a, "9464")
		return v
	}
	four := false
	for _, m := range numberRe.FindAllStringSubmatch(a, -1) {
		four = four || m[1] == "4"
	}
	files := 0
	for _, f := range []string{"server.go", "config.go", "config_test.go", "main.go"} {
		if strings.Contains(a, f) {
			files++
		}
	}
	return checks([]string{"ok"}, four && files == 4)
}

// scoreExplore scores an explore job's answer (right or wrong).
func scoreExplore(name, a string) verdict {
	switch name {
	case "explore1":
		v := checks([]string{"ok"}, has(a, "rocmForEGPU", "llamacpp_targets"))
		v.Checks["helperDevice"] = has(a, "helperDevice")
		return v
	case "explore2":
		return checks([]string{"ok"}, fiveRe.MatchString(a) && has(a, "llamacpp.go"))
	}
	return checks([]string{"ok"}, has(a, "menu.go") && strings.Contains(a, "SLOTS"))
}

// scoreVision scores a vision job's answer (3 checks each).
func scoreVision(name, a string) verdict {
	if name == "vision" {
		return checks([]string{"service", "port", "circles"}, has(a, "lemond"), strings.Contains(a, "13305"), threeRe.MatchString(strings.ToLower(a)))
	}
	return checks([]string{"engine", "value", "gufo"}, has(a, "loom"), strings.Contains(a, "231.1"), strings.Contains(a, "2506"))
}

// ---- the inputs -----------------------------------------------------------------------------------------------

func helperFile(name string) string {
	b, _ := helperFS.ReadFile("helper/" + name)
	return string(b)
}

const helperLog = `2026-12-20 10:01:12 lemond[812]: INFO model user.Helper loaded on ROCm1 (32768 ctx)
2026-12-20 10:03:40 lemond[812]: ERROR request 7f2a: upstream timeout after 120 s (model user.Main)
2026-12-20 10:03:41 lemond[812]: WARN retrying request 7f2a
2026-12-20 10:05:02 lemond[812]: ERROR request 81c0: context length 70211 exceeds 65536 (model user.Main)
2026-12-20 10:07:15 lemond[812]: INFO model user.Main unloaded (idle 300 s)
2026-12-20 10:09:59 lemond[812]: ERROR request 9d13: upstream timeout after 120 s (model user.Helper)
`

const helperBuggy = `// pruneBackups keeps the newest keep backups (names sort oldest first) and deletes the rest.
func pruneBackups(dir string, keep int) error {
	names, err := listBackups(dir) // sorted, oldest first
	if err != nil {
		return err
	}
	for len(names) >= keep {
		if err := os.RemoveAll(filepath.Join(dir, names[0])); err != nil {
			return err
		}
		names = names[1:]
	}
	return nil
}
`

// plainJobs are the plain jobs in order, with their prompts.
func plainJobs() [][2]string {
	log := []rune(helperFile("input-log.md"))
	if len(log) > logChars {
		log = log[:logChars]
	}
	return [][2]string{
		{"title", "Give a title of at most 6 words for this chat. Reply with the title only.\n\n" +
			"User: my ssh to the box hangs after the reboot\nAssistant: check the new host key with ssh-keygen -R\n" +
			"User: that fixed it, now lemonade gives 401\nAssistant: the API key changed, run llm-provision key"},
		{"summary", "Summarise this project log in exactly 5 bullet points, one line each. Only facts from the log.\n\n" + string(log)},
		{"code", "In this Go file, which function builds the list of TCP ports the firewall opens, where do the SSH ports " +
			"come from, and when is the Lemonade port added? Answer in at most 4 lines with function and field names.\n\n" +
			helperFile("input-hardening.go.txt")},
		{"bug", "This Go function has one bug. Name it and give the fixed line. Answer in at most 3 lines.\n\n" + helperBuggy},
		{"json", "Read this log and reply with JSON only (no code fence, no text), keys: \"service\" (the program name), " +
			"\"errors\" (number of ERROR lines), \"timeouts\" (number of upstream timeouts), \"first_error\" (time of " +
			"the first ERROR, HH:MM:SS), \"models\" (sorted list of the distinct model names that appear).\n\n" + helperLog},
	}
}

// toyRepo is the small in-memory repo of the tool jobs (an outdated doc says 9090; the default is 9464; 4 TODOs).
var toyRepo = map[string]string{
	"README.md": "# metricsd\nA small exporter. Configuration: see internal/config. The HTTP server is in internal/metrics.\n" +
		"Old docs are in docs/ (may be outdated).\n",
	"docs/setup-2023.md": "# Setup (2023, outdated)\nThe metrics endpoint listens on port 9090.\n",
	"internal/metrics/server.go": "package metrics\n\nimport \"metricsd/internal/config\"\n\n// TODO: add TLS\n" +
		"func Start(c config.Config) error {\n\taddr := fmt.Sprintf(\":%d\", c.MetricsPort)\n" +
		"\treturn http.ListenAndServe(addr, mux())\n}\n",
	"internal/config/config.go": "package config\n\nconst defaultMetricsPort = 9464\n\n// TODO: validate ranges\n" +
		"func Load() Config {\n\tc := Config{MetricsPort: defaultMetricsPort}\n" +
		"\tif v := os.Getenv(\"MD_METRICS_PORT\"); v != \"\" {\n\t\tc.MetricsPort, _ = strconv.Atoi(v)\n\t}\n" +
		"\treturn c\n}\n",
	"internal/config/config_test.go": "package config\n\n// TODO: test the env override\nfunc TestLoad(t *testing.T) {}\n",
	"cmd/metricsd/main.go":           "package main\n\n// TODO(ops): systemd unit\nfunc main() { metrics.Start(config.Load()) }\n",
}

func fn(name, desc string, props map[string]any, required ...string) any {
	return map[string]any{"type": "function", "function": map[string]any{"name": name, "description": desc,
		"parameters": map[string]any{"type": "object", "properties": props, "required": required}}}
}

func strProp(desc string) map[string]any {
	p := map[string]any{"type": "string"}
	if desc != "" {
		p["description"] = desc
	}
	return p
}

var toyTools = []any{
	fn("list_files", "List the files of the repository under a directory.", map[string]any{"dir": strProp(`directory, "" or "." = the root`)}, "dir"),
	fn("read_file", "Read a file of the repository.", map[string]any{"path": strProp("")}, "path"),
	fn("search", "Search all files for a text (case-sensitive). Returns path:line: text for each match.", map[string]any{"text": strProp("")}, "text"),
}

// runToyTool runs a tool of the toy repo; known: the tool exists.
func runToyTool(name string, a map[string]any) (string, bool) {
	keys := make([]string, 0, len(toyRepo))
	for k := range toyRepo {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	switch name {
	case "list_files":
		d := strings.Trim(argStr(a, "dir"), "./")
		var l []string
		for _, p := range keys {
			if strings.HasPrefix(p, d) {
				l = append(l, p)
			}
		}
		if len(l) == 0 {
			return "(no files)", true
		}
		return strings.Join(l, "\n"), true
	case "read_file":
		p := strings.TrimLeft(argStr(a, "path"), "./")
		if s, ok := toyRepo[p]; ok {
			return s, true
		}
		return "error: no such file: " + p, true
	case "search":
		t := argStr(a, "text")
		var hits []string
		for _, p := range keys {
			for i, l := range strings.Split(toyRepo[p], "\n") {
				if t != "" && strings.Contains(l, t) {
					hits = append(hits, fmt.Sprintf("%s:%d: %s", p, i+1, l))
				}
			}
		}
		if len(hits) == 0 {
			return "(no matches)", true
		}
		return strings.Join(hits, "\n"), true
	}
	return "error: unknown tool " + name, false
}

var toolJobs = [][2]string{
	{"tools1", "Use the tools to answer: on which TCP port does the metrics server listen by default, and which " +
		"environment variable changes it? Give the port, the variable and the file that sets the default."},
	{"tools2", "Use the tools to answer: how many TODO comments are in the repository, and in which files? " +
		"Reply with the number and the file paths."},
}

// snapshot is the embedded source tree of the explore jobs: file path -> text, and the directories.
type snapshot struct {
	files map[string]string
	dirs  map[string]bool // "" = the root
}

// helperRepo reads the embedded snapshot (the .go.txt files under their .go names).
func helperRepo() snapshot {
	s := snapshot{files: map[string]string{}, dirs: map[string]bool{"": true}}
	_ = fs.WalkDir(helperFS, "helper/repo", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, _ := helperFS.ReadFile(p)
		rel := strings.TrimSuffix(strings.TrimPrefix(p, "helper/repo/"), ".txt")
		s.files[rel] = string(b)
		for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
			s.dirs[dir] = true
		}
		return nil
	})
	return s
}

// clean resolves a path of a tool call inside the snapshot ("" = the root); ok false: it points outside.
func (s snapshot) clean(p string) (string, bool) {
	c := path.Clean(strings.TrimLeft(p, "/"))
	if c == ".." || strings.HasPrefix(c, "../") {
		return "", false
	}
	if c == "." {
		c = ""
	}
	return c, true
}

func under(dir, p string) bool { return dir == "" || p == dir || strings.HasPrefix(p, dir+"/") }

var exploreTools = []any{
	fn("list_dir", "List a directory of the repository (files and subdirectories).", map[string]any{"path": strProp(`"" or "." = the root`)}, "path"),
	fn("grep", "Search the repository's files for a regular expression. Returns path:line: text, at most 40 matches.",
		map[string]any{"pattern": strProp(""), "path": strProp("optional directory to search")}, "pattern"),
	fn("read_file", "Read lines of a file (at most 200 lines per call).", map[string]any{"path": strProp(""),
		"start": map[string]any{"type": "integer", "description": "first line, 1-based"}, "end": map[string]any{"type": "integer"}}, "path"),
}

// run runs an explore tool; known: the tool exists.
func (s snapshot) run(name string, a map[string]any) (string, bool) {
	switch name {
	case "list_dir":
		d, ok := s.clean(argStr(a, "path"))
		if !ok || !s.dirs[d] {
			return "error: no such directory", true
		}
		parent := d
		if d == "" {
			parent = "." // path.Dir of a top-level name
		}
		var l []string
		for p := range s.dirs {
			if p != "" && path.Dir(p) == parent {
				l = append(l, path.Base(p)+"/")
			}
		}
		for p := range s.files {
			if path.Dir(p) == parent {
				l = append(l, path.Base(p))
			}
		}
		sort.Strings(l)
		return strings.Join(l, "\n"), true
	case "grep":
		d, ok := s.clean(argStr(a, "path"))
		if !ok {
			return "error: no such directory", true
		}
		rx, err := regexp.Compile(argStr(a, "pattern"))
		if err != nil {
			return "error: bad pattern: " + err.Error(), true
		}
		var fl []string
		for p := range s.files {
			if under(d, p) {
				fl = append(fl, p)
			}
		}
		sort.Slice(fl, func(i, j int) bool { // as os.walk sorted: by directory, then by file name
			if a, b := path.Dir(fl[i]), path.Dir(fl[j]); a != b {
				return a < b
			}
			return fl[i] < fl[j]
		})
		var hits []string
		for _, p := range fl {
			lines := strings.Split(s.files[p], "\n")
			if len(lines) > 0 && lines[len(lines)-1] == "" {
				lines = lines[:len(lines)-1]
			}
			for i, l := range lines {
				if rx.MatchString(l) {
					hits = append(hits, fmt.Sprintf("%s:%d: %s", p, i+1, cut(strings.TrimRight(l, " \t\r"), 200)))
				}
			}
		}
		if len(hits) == 0 {
			return "(no matches)", true
		}
		out := strings.Join(hits[:min(len(hits), grepLimit)], "\n")
		if len(hits) > grepLimit {
			out += fmt.Sprintf("\n(%d more matches)", len(hits)-grepLimit)
		}
		return out, true
	case "read_file":
		p, ok := s.clean(argStr(a, "path"))
		txt, is := s.files[p]
		if !ok || !is {
			return "error: no such file", true
		}
		l := strings.Split(txt, "\n")
		st := max(1, argInt(a, "start"))
		en := argInt(a, "end")
		if en == 0 {
			en = st + readLimit - 1
		}
		en = min(len(l), en, st+readLimit-1)
		var b strings.Builder
		for i := st; i <= en; i++ {
			if i > st {
				b.WriteByte('\n')
			}
			fmt.Fprintf(&b, "%d: %s", i, l[i-1])
		}
		fmt.Fprintf(&b, "\n(file has %d lines)", len(l))
		return b.String(), true
	}
	return "error: unknown tool " + name, false
}

var exploreJobs = [][2]string{
	{"explore1", "In this Go repository (llm-provisioner), when a helper model runs on the external GPU, in which case is " +
		"its backend switched from ROCm to Vulkan? Name the functions involved and the state key that is checked."},
	{"explore2", "In this Go repository, what is the default value of the rollback_history setting, and which file " +
		"deletes old llama.cpp builds based on it? Give the value and the file paths."},
	{"explore3", "In this Go repository, the models menu shows a table. Which file defines its column names, and what is " +
		"the name of the 9th column?"},
}

const (
	toolSystem    = "You are a coding helper. Use the tools; do not guess file contents."
	exploreSystem = "You are a code explorer. Use the tools to find the answer in the repository; do not guess. Answer briefly."
)

var visionJobs = [][2]string{
	{"vision", "Look at the screenshot. Which service failed, on which port is the address in use, and how many red " +
		"circles are below the text? Answer in one line: service, port, circles."},
	{"vision2", "This is a benchmark table. Which engine has the highest WRITE t/s, what is its value, and what is Gufo's " +
		"PROMPT t/s? Answer in one line."},
}

// ---- one model ------------------------------------------------------------------------------------------------

// helperJob is the result of one job: a plain or vision job (one request) or a tool job (its runs).
type helperJob struct {
	helperStats
	Answer     string    `json:"answer,omitempty"`
	Score      *verdict  `json:"score,omitempty"`
	Runs       []toolRun `json:"runs,omitempty"`
	OK         int       `json:"ok,omitempty"`
	Of         int       `json:"of,omitempty"`
	SecondsAvg float64   `json:"seconds_avg,omitempty"`
}

// helperResult is one model's run, as written to helperDir.
type helperResult struct {
	Model    string                  `json:"model"`
	Lemonade string                  `json:"lemonade"`
	When     string                  `json:"when"`
	Load     map[string]any          `json:"load,omitempty"`
	Jobs     map[string]*helperJob   `json:"jobs"`
	Result   config.HelperEvalResult `json:"result"`
}

// runHelperJobs runs every job on a loaded model (vision: the vision jobs too); step reports the job.
func runHelperJobs(e *env.Env, model string, vision bool, step func(string)) map[string]*helperJob {
	jobs := map[string]*helperJob{}
	for _, j := range plainJobs() {
		step(j[0])
		mt := 2048
		if j[0] == "summary" {
			mt = 8192
		}
		msg, st := helperChat(e, model, []any{map[string]any{"role": "user", "content": j[1]}}, nil, mt)
		v := scorePlain(j[0], msg.Content)
		jobs[j[0]] = &helperJob{helperStats: st, Answer: msg.Content, Score: &v}
		fmt.Printf("    %-9s %d/%d  %5.1f s  %s\n", j[0], v.Points, v.Of, st.Seconds, statNote(st))
	}
	loops := func(list [][2]string, system string, tools []any, run func(string, map[string]any) (string, bool), turns int, score func(string, string) verdict) {
		for _, j := range list {
			job := &helperJob{Of: helperRuns}
			total := 0.0
			for k := 0; k < helperRuns; k++ {
				step(fmt.Sprintf("%s run %d of %d", j[0], k+1, helperRuns))
				r := toolLoop(e, model, system, j[1], tools, run, turns)
				r.Score = score(j[0], r.Answer)
				if r.Score.OK() {
					job.OK++
				}
				total += r.Seconds
				job.ReasoningChars += r.ReasoningChars
				job.Runs = append(job.Runs, r)
			}
			job.SecondsAvg = round(total/helperRuns, 1)
			jobs[j[0]] = job
			fmt.Printf("    %-9s %d/%d  %5.1f s a run\n", j[0], job.OK, job.Of, job.SecondsAvg)
		}
	}
	loops(toolJobs, toolSystem, toyTools, runToyTool, toolTurns, scoreTool)
	repo := helperRepo()
	loops(exploreJobs, exploreSystem, exploreTools, repo.run, exploreTurns, scoreExplore)
	if vision {
		imgs := map[string][]byte{"vision": VisionImage(), "vision2": TableImage()}
		for _, j := range visionJobs {
			step(j[0])
			url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(imgs[j[0]])
			msg, st := helperChat(e, model, []any{map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "text", "text": j[1]}, map[string]any{"type": "image_url", "image_url": map[string]any{"url": url}}}}}, nil, 1024)
			v := scoreVision(j[0], msg.Content)
			jobs[j[0]] = &helperJob{helperStats: st, Answer: msg.Content, Score: &v}
			fmt.Printf("    %-9s %d/%d  %5.1f s  %s\n", j[0], v.Points, v.Of, st.Seconds, statNote(st))
		}
	}
	return jobs
}

// statNote is a request's error, or its thinking and speed.
func statNote(st helperStats) string {
	if st.Error != "" {
		return "failed: " + st.Error
	}
	s := fmt.Sprintf("%.0f t/s", st.GenTPS)
	if st.ReasoningChars > 0 {
		s += fmt.Sprintf(", thought %d characters", st.ReasoningChars)
	}
	return s
}

// helperScore turns the jobs into the config result (the weights: config.HelperEvalMax).
func helperScore(jobs map[string]*helperJob, vision bool) config.HelperEvalResult {
	w := config.HelperEvalMax
	pts := func(name string) (int, int) {
		j := jobs[name]
		switch {
		case j == nil:
			return 0, 1
		case j.Score != nil:
			return j.Score.Points, j.Score.Of
		}
		return j.OK, max(j.Of, 1)
	}
	share := func(names ...string) float64 {
		p, of := 0, 0
		for _, n := range names {
			a, b := pts(n)
			p, of = p+a, of+b
		}
		return float64(p) / float64(max(of, 1))
	}
	r := config.HelperEvalResult{HasVision: vision}
	r.Tools = round(w.Tools*share("tools1", "tools2"), 1)
	r.Explore = round(w.Explore*share("explore1", "explore2", "explore3"), 1)
	r.Code = round(10*share("code")+5*share("bug"), 1)
	r.JSON = round(w.JSON*share("json"), 1)
	r.Title = round(w.Title/2*share("title")+w.Title/2*share("summary"), 1)
	sum := r.Tools + r.Explore + r.Code + r.JSON + r.Title
	if vision {
		r.Vision = round(w.Vision*share("vision", "vision2"), 1)
		sum += r.Vision
	} else {
		sum = sum * 100 / (100 - w.Vision)
	}
	r.Score = round(sum, 1)
	var secs, tps float64
	var nSecs, nTPS int
	for name, j := range jobs {
		r.ReasoningChars += j.ReasoningChars
		if j.Runs == nil && j.Error != "" {
			r.Failed++
		}
		for _, x := range j.Runs {
			if x.Error != "" {
				r.Failed++
			}
		}
		if j.Runs == nil && j.Error == "" && j.GenTPS > 0 {
			tps += j.GenTPS
			nTPS++
		}
		if (name == "title" || name == "code" || name == "bug" || name == "json") && j.Error == "" {
			secs += j.Seconds
			nSecs++
		}
	}
	if nSecs > 0 {
		r.Seconds = round(secs/float64(nSecs), 2)
	}
	if nTPS > 0 {
		r.TPS = round(tps/float64(nTPS), 1)
	}
	r.Thinking = r.ReasoningChars > 0
	return r
}

// ---- the command ----------------------------------------------------------------------------------------------

// helperModels are the models the helper bench runs: the given ids, else the installed models that are a helper
// (helper: true, or the main or agent helper of some chat model).
func helperModels(e *env.Env, ids []string) []config.Model {
	inst := models.InstalledChat(e)
	if len(ids) > 0 {
		return pickModels(e, ids)
	}
	var l []config.Model
	for _, m := range inst {
		if models.IsHelperModel(e.O.Catalog, m) {
			l = append(l, m)
		}
	}
	if len(l) == 0 {
		sys.Die("no installed helper model (helper: true, or chosen as a main or agent helper in the models menu, HELPER); name the models: llm-provision eval --helper ID..")
	}
	return l
}

// RunHelper is `llm-provision eval --helper [model id ...]`: the installed helpers when no id is given.
func RunHelper(e *env.Env, ids []string) {
	sys.Step("Helper evaluation (title, summary, code, bug, JSON, 2 tool loops and 3 explore loops %d times each, vision for vision models)", helperRuns)
	list := helperModels(e, ids)
	fmt.Printf("  Models: %s\n  Each runs where it runs as a helper (the external GPU when there is one), with its catalog settings.\n", strings.Join(idsOf(list), ", "))
	if e.O.DryRun {
		for _, m := range list {
			l, _ := models.HelperLoad(e, m)
			b, _ := json.Marshal(l)
			fmt.Printf("  %-22s load %s%s\n", m.ID, b, map[bool]string{true: " (vision jobs too)", false: ""}[m.Has("vision")])
		}
		sys.Dry("write results to %s/<model>-<time>.json and the helper_eval: block of each model in %s", helperDir, e.O.ConfigFile)
		return
	}
	sys.NeedRoot("eval")
	if !lemonade.Active() {
		sys.Die("lemond is not running (systemctl start lemond)")
	}
	if p := models.EvalRunning(); p != "" {
		sys.Die("eval, perplexity or bench is already running (%s)", p)
	}
	if models.ApplyRunning() {
		sys.Die("models --apply is running (%s): run eval --helper when it is done", paths.ApplyMark)
	}
	sys.EnsureDirQuiet(helperDir, 0755)
	defer os.Remove(paths.EvalProgress)
	defer func() {
		_, _ = lemonade.Post(e, "/api/v1/unload", map[string]any{})
		if err := models.PinHelper(e); err != nil { // the unload dropped the pinned helper too
			sys.Warn("helper not pinned again: %v", err)
		}
	}()
	for i, m := range list {
		mark := func(step string) { // llm-helper waits while this file names a live process
			_ = os.WriteFile(paths.EvalProgress, []byte(fmt.Sprintf("%d\n%d of %d: %s, helper %s (since %s)\n", os.Getpid(), i+1, len(list), m.ID, step, time.Now().Format("15:04"))), 0644)
			models.WaitHelperIdle() // llm-helper may be loading models right now
		}
		mark("loading")
		load, dev := models.HelperLoad(e, m)
		sys.Info("[%s] helper jobs (Lemonade's models are unloaded first; %s)", m.ID, sys.OrStr(dev, "its own device"))
		_, _ = lemonade.Post(e, "/api/v1/unload", map[string]any{})
		if out, err := lemonade.PostWait(e, "/api/v1/load", load, 20*time.Minute); err != nil {
			sys.Warn("[%s] load failed: %v: %s (not saved)", m.ID, err, sys.FirstLines(string(out), 3))
			continue
		}
		t0 := time.Now()
		res := helperResult{Model: m.ID, Lemonade: models.LemonadeID(m), When: time.Now().Format("2006-01-02"), Load: load}
		res.Jobs = runHelperJobs(e, res.Lemonade, m.Has("vision"), mark)
		res.Result = helperScore(res.Jobs, m.Has("vision"))
		res.Result.Date, res.Result.Device = res.When, dev
		res.Result.Minutes = int(time.Since(t0).Minutes() + 0.5)
		b, _ := json.MarshalIndent(res, "", " ")
		f := filepath.Join(helperDir, m.ID+"-"+time.Now().Format("20060102-150405")+".json")
		if err := os.WriteFile(f, b, 0644); err != nil {
			sys.Warn("cannot write %s: %v", f, err)
		}
		config.SaveHelperEval(e.O, m.ID, res.Result)
		sys.OK("[%s] %s  (answers: %s)", m.ID, res.Result.Summary(), f)
	}
}
