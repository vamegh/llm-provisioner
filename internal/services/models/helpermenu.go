package models

// The HELPER field of the models menu: the cell, its help and its menu (the roles of a chat model, then the models
// a role can use).

import (
	"fmt"
	"reflect"
	"strings"

	"llm-provisioner/internal/config"
)

// helperCell is the HELPER cell: ✓ when a main, agent or vision helper model runs next to this chat model, - when the
// model does its jobs itself, empty for other model types.
func (m *menu) helperCell(r config.Model) string {
	if !servedChat(r) {
		return ""
	}
	for _, pk := range resolveHelpers(m.e, m.rows, r) {
		if chatHelper(pk.Role) && !pk.none() && !pk.Self && !pk.BuiltIn {
			return "✓"
		}
	}
	return "-"
}

func helpersChanged(a, b config.Model) bool { return !reflect.DeepEqual(a.Helpers, b.Helpers) }

// pickLine is one role of a model for the help and the menu: the helper, where it runs and why.
func (m *menu) pickLine(pk helperPick) string {
	switch {
	case pk.BuiltIn:
		return stDim.Render("built in: " + pk.Why)
	case pk.none():
		return stDim.Render("none (" + pk.Why + ")")
	}
	t := pk.name()
	if pk.Model.Helper {
		t += " (recommended)"
	}
	st := stVal
	if !pk.Fits {
		st = stWarn
	}
	s := st.Render(t)
	if !pk.Self {
		s += stDim.Render(fmt.Sprintf(", %s, %.0f GiB", pk.Place, helperMem(m.e, pk.Model)))
	}
	return s + stDim.Render("; "+pk.Why)
}

const selfDrawbacks = "This model itself: no extra memory and nothing to swap, but every helper job (a title, a summary, a subagent " +
	"task) runs on this model: it waits behind your own requests and takes as long as this model needs, which is slow " +
	"for a big model, and it uses this model's context and thinking."

func (m *menu) helpHelper(r config.Model) string {
	var b strings.Builder
	b.WriteString(hdr(r.ID) + "\n\n")
	b.WriteString("HELPER: the models that do the small jobs next to this chat model, so it does not have to. " +
		"A helper is only offered when it runs next to this model without either being unloaded (the other way they would swap " +
		"in and out of memory on every job). Best place first: the external GPU, the NPU, then next to it in the iGPU's memory.\n\n")
	if !servedChat(r) {
		b.WriteString(stDim.Render("Only chat models have helpers."))
		return b.String()
	}
	for _, pk := range resolveHelpers(m.e, m.rows, r) {
		fmt.Fprintf(&b, "%s %s\n  %s\n", hdr(roleLabel[pk.Role]), stDim.Render("("+roleJob[pk.Role]+")"), m.pickLine(pk))
	}
	if n := m.splitNote(r); n != "" {
		b.WriteString("\n" + n + "\n")
	}
	rec, ok := recommendedHelper(m.rows)
	b.WriteString("\n" + hdr("Default") + ": the main helper is the model itself; the agent helper is the main helper (same model, no extra memory).\n")
	if ok {
		fmt.Fprintf(&b, "%s: %s (tested as the helper: small, fast, vision, thinking off). It is offered when it fits next to this model.\n",
			hdr("Recommended"), stOK.Render(rec.ID))
	}
	b.WriteString(stDim.Render(selfDrawbacks) + "\n\n")
	b.WriteString("Clients call the main helper by one fixed name, " + stVal.Render(HelperRouter) + ": llm-helper points it at the main helper of the model " +
		"Lemonade has loaded (the default model's when none is) and keeps that model's helpers loaded. Subagent and explore work (OpenCode's explore agent and helper subagent, " +
		"DeepSeek Harness subagents) calls " + stVal.Render(AgentRouter) + ", which llm-helper points at the agent helper the same way. Image requests of a model without vision go " +
		"through its router, " + routerName(r) + ". Voice and speech-to-text models have their own slots: they never push a chat model out.\n")
	if c := m.rowChange(r); c.sign == "*" && helpersChanged(r, m.orig[r.ID]) {
		b.WriteString(stWarn.Render("Changed: applies when you apply.") + "\n")
	}
	b.WriteString("\n" + stKey.Render("Enter") + ": choose this model's helpers.")
	return b.String()
}

// helperActs is the HELPER menu: the roles, or (m.helperRole set) the models one role can use.
func (m *menu) helperActs(r *config.Model) []act {
	picks := resolveHelpers(m.e, m.rows, *r)
	if m.helperRole == "" {
		var l []act
		for _, pk := range picks {
			pk := pk
			a := act{label: fmt.Sprintf("%-15s %s", roleLabel[pk.Role], pk.name()), note: pk.Why}
			if pk.BuiltIn {
				a.label = fmt.Sprintf("%-15s built in", roleLabel[pk.Role])
				a.do = func() {
					m.msg = r.ID + " has " + roleAbility[pk.Role] + " built in: it needs no " + strings.ToLower(roleLabel[pk.Role]) + " helper"
				}
			} else {
				a.do = func() { m.helperRole = pk.Role; m.actCur = 0 }
			}
			l = append(l, a)
		}
		return l
	}
	role := m.helperRole
	cur, curDefault := "", false
	for _, pk := range picks {
		if pk.Role == role {
			cur, curDefault = pk.name(), role == roleAgent && !pk.Chosen
		}
	}
	var l []act
	for _, c := range helperCandidates(m.e, m.rows, *r, role) {
		c := c
		a := act{label: c.name(), on: c.name() == cur && !curDefault}
		switch {
		case c.Default:
			a.label, a.on = "the main helper ("+helperPick{Self: c.Self, Model: c.Model}.name()+")", curDefault
			a.note = "the default: the same model as the main helper, no extra memory"
		case c.Self && role == roleAgent:
			a.note = "subagent work runs on this model: no extra memory, slow for a big model"
		case c.Self:
			a.note = "the default: no extra memory; helper jobs run on this model (slow for a big model)"
		case c.none():
			a.note = "no helper for this role"
		default:
			a.note = fmt.Sprintf("%s, %.0f GiB", c.Place, helperMem(m.e, c.Model)) + helperScoreNote(c.Model)
			if c.Model.Helper {
				a.label += " (recommended)"
			}
			if !c.Model.Install {
				a.note += ", not installed yet: ticked for install"
			}
		}
		a.do = func() { m.setHelper(r, role, c) }
		l = append(l, a)
	}
	return l
}

// setHelper stores the choice of one role (the default value stays empty in the config).
func (m *menu) setHelper(r *config.Model, role string, c helperPick) {
	v := c.Model.ID
	switch {
	case c.Default:
		v = "" // the agent helper's default: the main helper
	case c.Self && role == roleAgent:
		v = "self"
	case c.Self:
		v = "" // the default
	case c.none():
		v = "none"
		if role != roleMain {
			if d := defaultPick(m.e, m.rows, *r, role, resolveHelpers(m.e, m.rows, *r)[0], mainPool(m.e, *r)); d.none() {
				v = "" // the default is none already
			}
		}
	}
	r.Helpers = config.SetRole(r.Helpers, role, v)
	if !c.Self && !c.none() && !c.Model.Install {
		for i := range m.rows {
			if m.rows[i].ID == c.Model.ID {
				m.rows[i].Install = true
			}
		}
	}
	m.helperRole = ""
	m.md = mdNone
	m.msg = fmt.Sprintf("%s: %s = %s on apply", r.ID, strings.ToLower(roleLabel[role]), c.name())
	m.rebuild()
}

// helperLines are the helpers part of the apply screen: changed helpers and the chat models loaded at once.
func (m *menu) helperLines() []string {
	var l []string
	for _, r := range m.rows {
		if helpersChanged(r, m.orig[r.ID]) {
			var p []string
			for _, pk := range resolveHelpers(m.e, m.rows, r) {
				if !pk.BuiltIn {
					p = append(p, strings.ToLower(roleLabel[pk.Role])+" "+pk.name())
				}
			}
			l = append(l, "  "+stVal.Render("Helpers of "+r.ID+": "+strings.Join(p, ", ")))
		}
	}
	n, why := loadedAtOnce(m.e, m.rows)
	l = append(l, "  "+stDim.Render(fmt.Sprintf("Chat models loaded at once: %d (%s)", n, why)))
	return l
}

// splitNote warns when a chat model runs on both GPUs at its context (layer split): nothing fits next to it, so a
// separate main helper swaps with it on every helper job ("" = it runs on one GPU).
func (m *menu) splitNote(r config.Model) string {
	if !servedChat(r) || m.fit(r) != setBoth {
		return ""
	}
	s := stWarn.Render(fmt.Sprintf("Split across both GPUs: at %s tokens %s needs more memory than the iGPU has, so it runs on the iGPU and the external GPU together (Vulkan, layer split; the backend chosen by bench does not apply).", ctxStr(ctxOf(r)), r.ID)) + "\n" +
		"No other model fits next to it. A separate main helper is unloaded and loaded again with this model on every helper job (titles, summaries, subagent work), which costs more time than the helper saves; a separate vision helper swaps the same way on every image request."
	if pk := resolveHelpers(m.e, m.rows, r)[0]; !pk.Self && !pk.none() {
		s += "\n" + stWarn.Render("Remove the main helper "+pk.Model.ID+": set it to \"this model itself\" (HELPER, Enter, Main helper), or choose a smaller context (CTX) so the model fits on one GPU.")
	} else {
		s += "\nThe main helper is this model itself, which avoids the swapping. A smaller context (CTX) keeps it on one GPU."
	}
	return s
}
