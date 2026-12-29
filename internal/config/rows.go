package config

// Engine rows: a catalog entry that runs another entry's files on one of Lemonade's container engines (or a
// llama.cpp fork). Its id is <engine>@<base> and its Lemonade name user.<engine>@<base>. It downloads nothing: the
// files, sizes and memory figures come from the base entry. Its own are the choices and results of any model
// (install, default, context, slots, helpers, sampling, bench, eval), so the default, the helpers and the clients
// treat it like any other catalog model.

import (
	"fmt"
	"os"
	"reflect"

	"llm-provisioner/internal/sys"
)

// IsRow reports whether a catalog entry is an engine row.
func (m Model) IsRow() bool { return m.Base != "" || m.Engine != "" }

// Own is what an engine row keeps in the config file: the fields of its own (the rest comes from its base).
func Own(m Model) Model {
	return Model{ID: m.ID, Engine: m.Engine, Base: m.Base, Install: m.Install, Default: m.Default, ContextSize: m.ContextSize,
		Options: ModelOptions{Slots: m.Options.Slots}, Bench: m.Bench, Eval: m.Eval, Perplexity: m.Perplexity, Helpers: m.Helpers,
		SamplingSet: m.SamplingSet, Rank: m.Rank, EvalScore: m.EvalScore}
}

// OwnRows is a catalog as the config file keeps it: engine rows reduced to their own fields.
func OwnRows(l []Model) []Model {
	out := make([]Model, len(l))
	for i, m := range l {
		out[i] = m
		if m.IsRow() {
			out[i] = Own(m)
		}
	}
	return out
}

// ResolveRow is an engine row as the tool uses it: the base's files, sizes and memory figures with the row's own
// fields. Nothing is downloaded for it (size 0); it has no backend choice or external GPU options (engines run on
// the iGPU only).
func ResolveRow(row, base Model) Model {
	r := base
	o := Own(row)
	r.ID, r.Engine, r.Base, r.Install, r.Default, r.ContextSize = o.ID, o.Engine, o.Base, o.Install, o.Default, o.ContextSize
	r.Bench, r.Eval, r.Perplexity, r.Helpers, r.SamplingSet, r.Rank, r.EvalScore = o.Bench, o.Eval, o.Perplexity, o.Helpers, o.SamplingSet, o.Rank, o.EvalScore
	r.Options.Slots, r.Options.Parallel = o.Options.Slots, 0
	r.SizeGB, r.SpeedTPS, r.SpeedEst, r.Backend, r.DGPU, r.Helper, r.Engines, r.LemonadeName = 0, 0, false, "", nil, false, nil, ""
	label := row.Engine
	if x, ok := EngineByName(row.Engine); ok {
		label = x.Label
	}
	r.Description = fmt.Sprintf("%s, run by %s (iGPU)", base.Description, label)
	return r
}

// NewRow is the engine row of base on an engine (models menu, BENCH: ticking an engine), set to install, with the
// base's context and helpers (the row runs the same model, so the same helpers suit it; HELPER changes
// them for the row alone).
func NewRow(base Model, engine string) Model {
	var h *HelperSet
	if base.Helpers != nil {
		c := *base.Helpers
		h = &c
	}
	return ResolveRow(Model{ID: RowID(engine, base.ID), Engine: engine, Base: base.ID, Install: true, ContextSize: base.ContextSize, Helpers: h}, base)
}

// checkRow stops on an engine row the tool cannot use: unknown engine, an id that is not <engine>@<base>, fields
// that belong to the base.
func checkRow(file string, m Model) {
	if _, ok := EngineByName(m.Engine); !ok || m.Base == "" {
		sys.Die("%s: model %q needs \"engine\" (one of %v) and \"base\" (the catalog model whose files it runs)", file, m.ID, EngineNames())
	}
	if m.ID != RowID(m.Engine, m.Base) {
		sys.Die("%s: model %q runs %s on %s: its id is %q", file, m.ID, m.Base, m.Engine, RowID(m.Engine, m.Base))
	}
	x := m
	x.Type, x.Family = "", "" // filled in by older menus; the base's apply
	if !reflect.DeepEqual(Own(x), x) {
		sys.Die("%s: model %q is an engine row of %q: only install, default, context_size, options.slots, helpers, sampling_override and the results are its own (files, sizes and the rest come from the base)", file, m.ID, m.Base)
	}
}

// migrateRows turns the old per-model settings into the new ones, in memory: engines: [x, ...] becomes an engine
// row x@<id> per engine (set to install like the model, with its context; its bench result moves to the row), and
// options.parallel becomes options.slots. It returns what changed (nothing for a current file).
func migrateRows(s *Settings) []string {
	var msgs []string
	have := map[string]bool{}
	for _, m := range s.ModelCatalog {
		have[m.ID] = true
	}
	var out []Model
	for _, m := range s.ModelCatalog {
		for _, o := range []*ModelOptions{&m.Options, m.DGPU} {
			if o == nil || o.Parallel == 0 {
				continue
			}
			if o.Slots == 0 && o.Parallel > 1 {
				o.Slots = min(o.Parallel, MaxSlots)
			}
			msgs = append(msgs, fmt.Sprintf("%s: options parallel %d is now slots %d (Lemonade's parallel_requests)", m.ID, o.Parallel, o.SlotCount()))
			o.Parallel = 0
		}
		var rows []Model
		for _, x := range m.Engines {
			id := RowID(x, m.ID)
			if _, ok := EngineByName(x); !ok || m.Pull != "" {
				msgs = append(msgs, fmt.Sprintf("%s: engine %q dropped (not an engine for this model)", m.ID, x))
				continue
			}
			if have[id] {
				continue
			}
			have[id] = true
			rows = append(rows, Model{ID: id, Engine: x, Base: m.ID, Install: m.Install, ContextSize: m.ContextSize, Bench: takeEngineBench(&m, x)})
			msgs = append(msgs, fmt.Sprintf("%s: engine %s is now the catalog model %s (Lemonade name user.%s)", m.ID, x, id, id))
		}
		if len(m.Engines) > 0 && len(rows) == 0 {
			msgs = append(msgs, m.ID+": engines: removed (its engine rows are in the catalog)")
		}
		if m.Pull == "" && !m.IsRow() && m.Bench != nil && len(m.Bench.Engines) > 0 { // results of engines it has no row for
			var l []string
			for _, x := range m.Bench.Engines {
				l = append(l, x.Engine)
			}
			b := *m.Bench
			b.Engines, m.Bench = nil, &b
			msgs = append(msgs, fmt.Sprintf("%s: the old bench results of %v dropped (engines are measured as their engine rows now)", m.ID, l))
		}
		m.Engines = nil
		out = append(out, m)
		out = append(out, rows...)
	}
	if len(msgs) > 0 {
		s.ModelCatalog = out
	}
	return msgs
}

// takeEngineBench moves an engine's result out of a model's bench result into a bench result of its own.
func takeEngineBench(m *Model, engine string) *BenchResult {
	if m.Bench == nil {
		return nil
	}
	for i, x := range m.Bench.Engines {
		if x.Engine != engine {
			continue
		}
		b := *m.Bench
		b.Engines = append([]EngineBench(nil), m.Bench.Engines[:i]...)
		b.Engines = append(b.Engines, m.Bench.Engines[i+1:]...)
		if len(b.Engines) == 0 {
			b.Engines = nil
		}
		m.Bench = &b
		return &BenchResult{Date: b.Date, Method: b.Method, Engines: []EngineBench{x}}
	}
	return nil
}

// isRoot: the tool runs as root (a variable for the tests).
var isRoot = func() bool { return os.Geteuid() == 0 }

// MigrateEngineRows writes the new per-model settings into an older config file, once (a backup is kept): each
// engine of engines: becomes an engine row, options.parallel becomes options.slots. The Lemonade entries the older
// version registered (user.<id>@<engine>, recorded in the state file as model_engines:<id>) and their recipe options
// are deleted, and the rows registered as user.<engine>@<id>, by the next models --apply. It returns true when the
// file changed. Only as root, not in a dry run (a dry run reads the old file the same way, in memory).
func MigrateEngineRows(path string, dryRun bool) bool {
	if dryRun || !isRoot() {
		return false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	o := Defaults()
	o.ConfigFile = path
	if decodeStrict(dropObsolete(b), &o.Settings) != nil {
		return false // Load reports the error
	}
	msgs := migrateRows(&o.Settings)
	if len(msgs) == 0 {
		return false
	}
	quietSave = true
	saveResults(o)
	quietSave = false
	for _, m := range msgs {
		fmt.Printf("[info]  %s\n", m)
	}
	fmt.Printf("[info]  %s updated (backup kept); the Lemonade entries get their new names on: sudo llm-provision models --apply\n", path)
	return true
}
