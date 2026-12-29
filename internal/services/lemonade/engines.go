package lemonade

// Lemonade's optional engines (setup, Optional: engines): the container ("guest") backends, each in a rootless
// podman container per loaded model on the Strix Halo iGPU only, and the experimental Loom (native) and Strata
// (Python) backends. `lemonade backends install` pulls the image or release Lemonade pins; `lemonade backends
// uninstall` removes it.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/sys"
)

// BackendState is one backend of GET /api/v1/system-info (recipes.<recipe>.backends.<backend>).
type BackendState struct {
	State   string `json:"state"`   // installed | update_available | update_required | installable | action_required | unsupported
	Message string `json:"message"` // what is missing (action_required) or the version
	Action  string `json:"action"`  // the command that completes it
	Version string `json:"version"`
}

// Ready: the backend is installed and needs no setup step.
func (b BackendState) Ready() bool {
	switch b.State {
	case "installed", "update_available", "update_required":
		return true
	}
	return false
}

// parseBackendStates reads the backends of a system-info answer ("recipe:backend" -> state).
func parseBackendStates(b []byte) (map[string]BackendState, error) {
	var r struct {
		Recipes map[string]struct {
			Backends map[string]BackendState `json:"backends"`
		} `json:"recipes"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	out := map[string]BackendState{}
	for rn, rc := range r.Recipes {
		for bn, st := range rc.Backends {
			out[rn+":"+bn] = st
		}
	}
	return out, nil
}

// BackendStates are the states of every Lemonade backend ("recipe:backend" -> state), from GET /api/v1/system-info.
func BackendStates(e *env.Env) (map[string]BackendState, error) {
	b, err := lemonadeAPI(e, "/api/v1/system-info")
	if err != nil {
		return nil, err
	}
	return parseBackendStates(b)
}

// InstalledEngines are the names of the engines Lemonade has installed and ready (nil when Lemonade does not
// answer).
func InstalledEngines(e *env.Env) map[string]bool {
	st, err := BackendStates(e)
	if err != nil {
		return nil
	}
	out := map[string]bool{}
	for _, x := range config.EngineList {
		if st[x.Backend].Ready() {
			out[x.Name] = true
		}
	}
	return out
}

// engineStateKey records in the state file that setup installed an engine (only those are removed when unticked).
func engineStateKey(name string) string { return "engine_installed:" + name }

// enginesToRemove are the engines setup installed earlier that are no longer ticked (sorted).
func enginesToRemove(ticked []string, recorded map[string]string) []string {
	var l []string
	for n, v := range recorded {
		if v != "" && !sys.ContainsStr(ticked, n) {
			l = append(l, n)
		}
	}
	sort.Strings(l)
	return l
}

// SetupEngines installs the ticked engines (Update: installs them again, which moves them to the image Lemonade
// pins now) and, after asking, removes the ones setup installed that are no longer ticked. lemond must be running.
func SetupEngines(e *env.Env) {
	gone := enginesToRemove(e.O.Engines, sys.StateValues("engine_installed:"))
	if len(e.O.Engines) == 0 && len(gone) == 0 {
		return
	}
	sys.Step("Lemonade engines")
	if e.O.DryRun {
		for _, n := range e.O.Engines {
			x, _ := config.EngineByName(n)
			sys.Dry("lemonade backends install %s (unless installed; Update installs it again)", x.Backend)
		}
		for _, n := range gone {
			x, _ := config.EngineByName(n)
			sys.Dry("lemonade backends uninstall %s (asked first)", x.Backend)
		}
		return
	}
	if !WaitReady(e) {
		sys.Warn("Lemonade does not answer: engines not set up (run setup again)")
		return
	}
	st, err := BackendStates(e)
	if err != nil {
		sys.Warn("Lemonade's backend list: %v; engines not set up (run setup again)", err)
		return
	}
	for _, n := range e.O.Engines {
		x, _ := config.EngineByName(n)
		s := st[x.Backend]
		switch {
		case s.State == "action_required":
			sys.Warn("%s needs a setup step first: %s %s", x.Backend, s.Message, s.Action)
			continue
		case s.State == "unsupported" || s.State == "":
			sys.Warn("%s is not supported on this machine (%s)", x.Backend, sys.OrStr(s.Message, "Lemonade does not list it"))
			continue
		case s.Ready() && !e.O.Updating:
			sys.OK("%s installed (%s; newer pin: setup Update)", x.Backend, s.Version)
			sys.StateSet(engineStateKey(n), "1")
			continue
		}
		sys.Info("installing %s (downloads the image or release Lemonade pins)", x.Backend)
		if err := CLI("backends", "install", x.Backend); err != nil {
			sys.Warn("lemonade backends install %s failed (%v); journalctl -u lemond shows why", x.Backend, err)
			continue
		}
		sys.StateSet(engineStateKey(n), "1")
		sys.OK("%s ready: its models and the engines per model are in the models menu", x.Backend)
	}
	if len(gone) == 0 {
		return
	}
	var names []string
	for _, n := range gone {
		x, _ := config.EngineByName(n)
		names = append(names, x.Backend)
	}
	fmt.Printf("  These engines are no longer ticked and will be removed (their image or release; models registered for\n  them stop working until the next models apply removes those entries): %s\n", strings.Join(names, ", "))
	if !sys.Confirm("  Remove them?") {
		sys.Info("kept; tick them again in setup, or run setup later to remove them")
		return
	}
	for _, n := range gone {
		x, _ := config.EngineByName(n)
		if err := CLI("backends", "uninstall", x.Backend); err != nil {
			sys.Warn("lemonade backends uninstall %s failed (%v)", x.Backend, err)
			continue
		}
		sys.StateSet(engineStateKey(n), "")
		sys.OK("%s removed", x.Backend)
	}
}

// VerifyEngines checks each ticked engine: installed and not waiting for a setup step.
func VerifyEngines(e *env.Env, v *sys.Checker) {
	if len(e.O.Engines) == 0 {
		v.Pass("no Lemonade engine enabled (opt-in: setup, Optional)")
		return
	}
	st, err := BackendStates(e)
	if err != nil {
		v.Fail("Lemonade's backend list (/api/v1/system-info) is not readable: %v; engines not checked", err)
		return
	}
	for _, n := range e.O.Engines {
		x, _ := config.EngineByName(n)
		s := st[x.Backend]
		switch {
		case s.State == "update_required":
			v.Warn("Lemonade's %s engine is installed but needs an update (sudo llm-provision setup, Update)", x.Backend)
		case s.Ready():
			v.Pass("Lemonade's %s engine is installed (%s)", x.Backend, s.Version)
		case s.State == "action_required":
			v.Fail("Lemonade's %s engine needs a setup step: %s %s", x.Backend, s.Message, s.Action)
		default:
			v.Fail("Lemonade's %s engine is not installed (%s; sudo llm-provision setup)", x.Backend, sys.OrStr(s.State, "not listed"))
		}
	}
}
