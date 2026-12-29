package dsh

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/services/models"
	"llm-provisioner/internal/sys"
)

const (
	releasesAPI = "https://api.github.com/repos/deepseek-ai/deepseek-harness/releases?per_page=30"
	npmPkg      = "@deepseek-ai/dsh"
	npmRegistry = "https://registry.npmjs.org/@deepseek-ai/dsh/"
	DshLink     = "/opt/dsh" // symlink to the active /opt/dsh-<version>
	dshBin      = DshLink + "/node_modules/.bin/dsh"
	Unit        = "/etc/systemd/system/llm-dsh.service"
	unitName    = "llm-dsh.service"
	tagPrefix   = "dsh-v"
)

// newestTag returns the newest dsh release tag on GitHub (dsh-v0.2.3-alpha.4) and its version (0.2.3-alpha.4).
func newestTag() (string, string, error) {
	b, err := sys.HTTPGet(releasesAPI, nil)
	if err != nil {
		return "", "", fmt.Errorf("cannot read the dsh releases on GitHub: %v", err)
	}
	var rel []struct {
		Tag       string `json:"tag_name"`
		Published string `json:"published_at"`
		Draft     bool   `json:"draft"`
	}
	if err := json.Unmarshal(b, &rel); err != nil {
		return "", "", fmt.Errorf("cannot parse the dsh releases: %v", err)
	}
	best, when := "", ""
	for _, r := range rel {
		if r.Draft || !strings.HasPrefix(r.Tag, tagPrefix) {
			continue
		}
		if r.Published > when {
			best, when = r.Tag, r.Published
		}
	}
	if best == "" {
		return "", "", fmt.Errorf("no %s* release found on GitHub", tagPrefix)
	}
	return best, strings.TrimPrefix(best, tagPrefix), nil
}

// npmEngines returns the Node.js range the npm package of a dsh version needs (an error when npm has no such version).
func npmEngines(version string) (string, error) {
	b, err := sys.HTTPGet(npmRegistry+version, nil)
	if err != nil {
		return "", fmt.Errorf("npm has no %s@%s (%v)", npmPkg, version, err)
	}
	var p struct {
		Version string            `json:"version"`
		Engines map[string]string `json:"engines"`
	}
	if err := json.Unmarshal(b, &p); err != nil || p.Version != version {
		return "", fmt.Errorf("npm answer for %s@%s is not a package version", npmPkg, version)
	}
	return p.Engines["node"], nil
}

// Version is the dsh version in use ("" when none).
func Version() string {
	t, err := filepath.EvalSymlinks(DshLink)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(filepath.Base(t), "dsh-")
}

// User is the account dsh runs as: the sudo user of this run, else the one recorded at install.
func User() string {
	if u := sys.BuilderUser(); u != "" {
		return u
	}
	return sys.StateGet("dsh_user")
}

// Home is the dsh directory of a user (~/dsh): DSH_HOME and the workspaces live in it.
func Home(u string) string {
	if a, err := user.Lookup(u); err == nil {
		return filepath.Join(a.HomeDir, "dsh")
	}
	return filepath.Join("/home", u, "dsh")
}

// Workspaces is the folder for dsh's workspaces.
func Workspaces(u string) string { return filepath.Join(Home(u), "workspaces") }

// patchFile is the web profile's patch file, where the provisioner writes the Lemonade provider and MCP server.
func patchFile(u string) string { return filepath.Join(Home(u), "profiles", "web", "cordis.patch.yml") }

// LANIP is the address of the interface with the default route ("" when there is none).
func LANIP() string {
	f := strings.Fields(sys.Out("ip", "-4", "route", "get", "1.1.1.1"))
	for i := 0; i+1 < len(f); i++ {
		if f[i] == "src" {
			return f[i+1]
		}
	}
	return ""
}

// Install sets up (or updates) Node.js, dsh, its directory, its profile and the service. Called by setup when dsh is
// ticked (Apply and Update).
func Install(e *env.Env) {
	sys.Step("DeepSeek Harness (dsh, opt-in)")
	u := User()
	if u == "" {
		sys.Warn("dsh runs as your normal user: run setup with sudo from that account (no sudo user found); skipped")
		return
	}
	if !e.O.Updating && Version() != "" && sys.FileExists(dshBin) { // Apply keeps the installed release
		sys.OK("dsh %s installed (newer releases: setup --update)", Version())
		finishInstall(e, u)
		return
	}
	tag, ver, err := newestTag()
	if err != nil {
		if Version() != "" {
			sys.Warn("%v; keeping dsh %s", err, Version())
		} else {
			sys.Warn("%v; dsh not installed", err)
			return
		}
		ver = Version()
		tag = tagPrefix + ver
	}
	engines, err := npmEngines(ver)
	if err != nil {
		sys.Warn("%v; dsh not installed", err)
		return
	}
	sys.Info("newest dsh release: %s (npm %s@%s, needs Node.js %s)", tag, npmPkg, ver, sys.OrStr(engines, "any"))
	if err := ensureNode(e, engines); err != nil {
		sys.Warn("Node.js: %v; dsh not installed", err)
		return
	}
	dest := "/opt/dsh-" + ver
	if Version() == ver && sys.FileExists(dshBin) {
		sys.OK("dsh %s already installed (%s)", ver, dest)
	} else {
		sys.Info("installing dsh %s into %s (npm; its cache is removed afterwards)", ver, dest)
		_ = sys.Run("rm", "-rf", dest)
		sys.EnsureDir(0755, "", dest)
		env := []string{"PATH=" + NodeLink + "/bin:/usr/local/bin:/usr/bin:/bin", "npm_config_update_notifier=false", "HOME=" + dest}
		if err := sys.RunEnv(env, NodeLink+"/bin/npm", "install", "--prefix", dest, "--no-fund", "--no-audit",
			"--cache", dest+"/.npm-cache", npmPkg+"@"+ver); err != nil {
			sys.Warn("npm install %s@%s failed; dsh not installed", npmPkg, ver)
			_ = sys.Run("rm", "-rf", dest)
			return
		}
		_ = sys.Run("rm", "-rf", dest+"/.npm-cache", dest+"/.npm")
		_ = sys.Run("chmod", "-R", "a+rX", dest) // the service user reads the program (directory created above)
		sys.Must("ln", "-sfn", dest, DshLink)
		sys.StateSet("dsh_version", ver)
		pruneOld(e, "/opt/dsh-*", DshLink)
		sys.OK("dsh %s installed in %s (active: %s)", ver, dest, DshLink)
	}
	finishInstall(e, u)
}

// finishInstall sets up dsh's directories, profile and service (Apply and Update).
func finishInstall(e *env.Env, u string) {
	sys.StateSet("dsh_user", u)
	group := sys.Out("id", "-gn", u)
	for _, d := range []string{Home(u), Workspaces(u), filepath.Dir(patchFile(u))} {
		sys.EnsureDir(0700, u+":"+group, d)
	}
	writeProfile(e, false) // the restart below reads it
	writeUnit(e, u, group)
	_ = sys.Run("systemctl", "daemon-reload")
	_ = sys.Run("systemctl", "enable", unitName)
	started := time.Now()
	_ = sys.Run("systemctl", "restart", unitName)
	sys.StateSet("dsh", "yes")
	ip := sys.OrStr(LANIP(), "127.0.0.1")
	sys.OK("dsh on http://%s:%d (runs as %s; data and workspaces in %s)", ip, e.O.DSHPort, u, Home(u))
	if !e.O.DryRun {
		if l := waitLoginURL(started, 30*time.Second); l != "" {
			fmt.Printf("  Open this link once in your browser to sign in (it carries the login token): %s\n", l)
		} else {
			fmt.Printf("  The sign-in link (with its login token) is printed by the service: journalctl -u llm-dsh | grep 'dsh web'\n")
		}
	}
	fmt.Printf("  Agent helper as dsh subagent: in the dsh web UI open Plugins -> Subagent and allow the lemonade route user.Agent (it follows the loaded model's agent helper, by default its main helper user.Helper).\n")
}

// writeUnit writes the systemd service. It starts `llm-provision dsh-run`, which looks up the LAN address at every
// start (the address can change) and then runs dsh.
func writeUnit(e *env.Env, u, group string) {
	sys.WriteFile(Unit, fmt.Sprintf(`[Unit]
Description=DeepSeek Harness web UI (managed by llm-provision)
Wants=network-online.target
After=network-online.target lemond.service

[Service]
User=%s
Group=%s
EnvironmentFile=-%s
Environment=DSH_HOME=%s
Environment=HOME=%s
Environment=PATH=%s/bin:/usr/local/bin:/usr/bin:/bin
WorkingDirectory=%s
ExecStart=%s dsh-run
Restart=on-failure
RestartSec=10

[Install]
WantedBy=multi-user.target
`, u, group, paths.LemonadeEnv, Home(u), filepath.Dir(Home(u)), NodeLink, Workspaces(u), paths.BinPath), 0644, "")
}

// Run is `llm-provision dsh-run` (the service's start command): dsh on the LAN address and the configured port.
func Run(e *env.Env) {
	ip := LANIP()
	if ip == "" {
		ip = "127.0.0.1"
		fmt.Fprintln(os.Stderr, "llm-provision dsh-run: no LAN address found (no default route); listening on 127.0.0.1")
	}
	args := []string{dshBin, "--profile", "web", "--no-open", "--host", ip, "--port", itoa(e.O.DSHPort)}
	envv := append(os.Environ(), "PATH="+NodeLink+"/bin:"+os.Getenv("PATH"))
	if err := syscall.Exec(dshBin, args, envv); err != nil {
		sys.Die("cannot start %s: %v", dshBin, err)
	}
}

var loginRe = regexp.MustCompile(`https?://\S+token=\S+`)

// loginURLSince is the sign-in link the service printed since t ("" when none yet). Every dsh process mints its own
// token, so a link from before the last restart no longer works.
func loginURLSince(t time.Time) string {
	out := sys.Out("journalctl", "-u", unitName, "-o", "cat", "--no-pager", "--since", fmt.Sprintf("@%d", t.Unix()))
	found := ""
	for _, l := range sys.Lines(out) {
		if m := loginRe.FindString(l); m != "" {
			found = m
		}
	}
	return found
}

// waitLoginURL waits up to d for the new process to print its sign-in link.
func waitLoginURL(t time.Time, d time.Duration) string {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(2 * time.Second) {
		if l := loginURLSince(t); l != "" {
			return l
		}
	}
	return ""
}

// WriteProfile writes the Lemonade parts of dsh's web profile (cordis.patch.yml): the provider with the installed
// models (vision models and routers accept images), Lemonade's MCP server and, with ComfyUI, the image MCP server.
// Other entries in the file (made in dsh's settings) are kept. Called after every models run. dsh re-reads the
// provider on the next request, so the service is restarted only when an MCP server entry changed (a restart ends the running sessions and mints a new
// sign-in token).
func WriteProfile(e *env.Env) { writeProfile(e, true) }

func writeProfile(e *env.Env, restart bool) {
	u := sys.StateGet("dsh_user")
	if u == "" {
		u = User()
	}
	if u == "" || !e.O.DSH {
		return
	}
	f := patchFile(u)
	imgPort := 0 // the image MCP server (ComfyUI models) runs only with ComfyUI
	if e.O.ComfyUI {
		imgPort = e.O.ImageMCPPort
	}
	text, err := profileText(sys.ReadFile(f), e.O.Port, imgPort, models.AgentModels(e), apiKey())
	if err != nil {
		sys.Warn("dsh profile %s: %v (left unchanged)", f, err)
		return
	}
	shown := text
	if k := apiKey(); k != "" {
		shown = strings.ReplaceAll(text, k, "<key>")
	}
	if e.O.DryRun {
		sys.Dry("write %s:\n%s", f, sys.Indent(shown, "    "))
		return
	}
	group := sys.Out("id", "-gn", u)
	oldMCP := mcpPart(sys.ReadFile(f))
	if sys.WriteFile(f, text, 0600, u+":"+group) {
		sys.OK("dsh profile updated: %s (Lemonade models and MCP)", f)
		if restart && mcpPart(text) != oldMCP && sys.Quiet("systemctl", "is-active", "--quiet", unitName) {
			sys.Info("the MCP server entry changed: restarting dsh (sign in again with the new link: journalctl -u llm-dsh | grep 'dsh web')")
			_ = sys.Run("systemctl", "restart", unitName)
		}
	}
}

// mcpPart is the MCP server rows of a profile text ("" when there is none or the text does not parse).
func mcpPart(text string) string {
	var doc []map[string]any
	if yaml.Unmarshal([]byte(text), &doc) != nil {
		return ""
	}
	out := ""
	for _, row := range doc {
		ins, _ := row["insert"].([]any)
		for _, r := range ins {
			if rm, ok := r.(map[string]any); ok && (rm["id"] == mcpRow || rm["id"] == imagesRow) {
				b, _ := yaml.Marshal(rm)
				out += string(b)
			}
		}
	}
	return out
}

// apiKey is the Lemonade API key (written into the MCP server's header; the provider reads LEMONADE_API_KEY from the
// service's environment).
func apiKey() string {
	for _, l := range strings.Split(sys.ReadFile(paths.LemonadeEnv), "\n") {
		if strings.HasPrefix(l, "LEMONADE_API_KEY=") {
			return strings.Trim(strings.TrimPrefix(l, "LEMONADE_API_KEY="), `"'`)
		}
	}
	return ""
}

const mcpRow = "mcp-server-lemonade"

// imagesRow is the image MCP server of the ComfyUI models (llm-image-mcp.service), next to Lemonade's.
const imagesRow = "mcp-server-images"

// defaultRow is dsh's default-model row (dsh-base sets deepseek-official; this profile row wins over it, and dsh's
// model picker writes it too).
const defaultRow = "agent-default-model"

// profileText returns the patch file with the managed parts replaced: the llm-pi-ai row's provider "lemonade", an
// inserted MCP server row and, when the server has user.Default, dsh's default model (agent-default-model:
// lemonade / user.Default; a model picked in dsh lasts until the next models run). imgPort > 0 adds the image MCP
// server's row (ComfyUI on). Everything else in cur stays.
func profileText(cur string, port, imgPort int, list []models.AgentModel, key string) (string, error) {
	var doc []map[string]any
	if strings.TrimSpace(cur) != "" {
		if err := yaml.Unmarshal([]byte(cur), &doc); err != nil {
			return "", fmt.Errorf("cannot parse it: %v", err)
		}
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	var ms []map[string]any
	list = append([]models.AgentModel(nil), list...) // sorted below: the caller's list stays as it is
	sort.Slice(list, func(i, j int) bool {           // the default model first, then by name
		if list[i].Default != list[j].Default {
			return list[i].Default
		}
		return list[i].ID < list[j].ID
	})
	for _, m := range list {
		in := []string{"text"}
		if m.Vision {
			in = append(in, "image")
		}
		ms = append(ms, map[string]any{"id": m.ID, "input": in, "contextWindow": m.Ctx})
	}
	provider := map[string]any{
		"apiKeyEnv": "LEMONADE_API_KEY",
		"api":       "openai-completions",
		"baseURL":   base + "/api/v1",
		"compat":    map[string]any{"supportsDeveloperRole": false, "maxTokensField": "max_tokens"},
		"models":    ms,
	}
	var out []map[string]any
	donePI, doneDef := false, false
	hasDefault := false
	for _, m := range list {
		hasDefault = hasDefault || m.ID == models.DefaultRouter
	}
	defRow := map[string]any{"id": defaultRow, "name": "@deepseek-ai/dsh-agent-default-model",
		"config": map[string]any{"provider": "lemonade", "model": models.DefaultRouter}}
	for _, row := range doc {
		if row["id"] == defaultRow && hasDefault {
			out = append(out, defRow)
			doneDef = true
			continue
		}
		if ins, ok := row["insert"].([]any); ok { // drop our earlier MCP row, keep other inserted rows
			var keep []any
			for _, r := range ins {
				if rm, ok := r.(map[string]any); ok && (rm["id"] == mcpRow || rm["id"] == imagesRow) {
					continue
				}
				keep = append(keep, r)
			}
			if len(keep) == 0 {
				continue
			}
			row["insert"] = keep
		}
		if row["id"] == "llm-pi-ai" {
			cfg, _ := row["config"].(map[string]any)
			if cfg == nil {
				cfg = map[string]any{}
			}
			prov, _ := cfg["providers"].(map[string]any)
			if prov == nil {
				prov = map[string]any{}
			}
			prov["lemonade"] = provider
			cfg["providers"] = prov
			row["config"] = cfg
			donePI = true
		}
		out = append(out, row)
	}
	if !donePI {
		out = append(out, map[string]any{"id": "llm-pi-ai", "config": map[string]any{"providers": map[string]any{"lemonade": provider}}})
	}
	if hasDefault && !doneDef {
		out = append(out, defRow)
	}
	mcp := map[string]any{"serverName": "lemonade", "transport": "streamable-http", "url": base + "/mcp"}
	if key != "" {
		mcp["headers"] = map[string]any{"Authorization": "Bearer " + key}
	}
	out = append(out, map[string]any{"insert": []any{map[string]any{"id": mcpRow, "name": "@deepseek-ai/dsh-mcp-manager/server", "config": mcp}}})
	if imgPort > 0 {
		img := map[string]any{"serverName": "images", "transport": "streamable-http", "url": fmt.Sprintf("http://127.0.0.1:%d/mcp", imgPort)}
		if key != "" {
			img["headers"] = map[string]any{"Authorization": "Bearer " + key}
		}
		out = append(out, map[string]any{"insert": []any{map[string]any{"id": imagesRow, "name": "@deepseek-ai/dsh-mcp-manager/server", "config": img}}})
	}
	b, err := yaml.Marshal(out)
	if err != nil {
		return "", err
	}
	return "# Lemonade provider and MCP server: managed by llm-provision (rewritten by setup and after models runs).\n" + string(b), nil
}

// Verify checks the dsh service when it is enabled.
func Verify(e *env.Env, v *sys.Checker) {
	if !e.O.DSH {
		v.Pass("dsh not enabled (opt-in: setup, Optional)")
		return
	}
	if !sys.FileExists(dshBin) {
		v.Fail("dsh is enabled but not installed (%s missing): sudo llm-provision setup", dshBin)
		return
	}
	v.Pass("dsh %s, Node.js %s", Version(), sys.OrStr(NodeVersion(), "?"))
	if !sys.Quiet("systemctl", "is-active", "--quiet", unitName) {
		v.Fail("llm-dsh.service is not running (journalctl -u llm-dsh)")
		return
	}
	ip := sys.OrStr(LANIP(), "127.0.0.1")
	url := fmt.Sprintf("http://%s:%d/", ip, e.O.DSHPort)
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Get(url)
	if err != nil {
		v.Fail("dsh web UI does not answer on %s (%v)", url, err)
		return
	}
	resp.Body.Close()
	if resp.StatusCode >= 500 {
		v.Fail("dsh web UI on %s answers HTTP %d", url, resp.StatusCode)
		return
	}
	v.Pass("dsh web UI answers on %s (HTTP %d); sign-in link: journalctl -u llm-dsh | grep 'dsh web' (the newest one)", url, resp.StatusCode)
	if u := sys.StateGet("dsh_user"); u != "" && sys.FileExists(patchFile(u)) {
		v.Pass("dsh profile with the Lemonade provider and MCP server: %s", patchFile(u))
	} else {
		v.Warn("dsh profile not written yet (sudo llm-provision setup)")
	}
}
