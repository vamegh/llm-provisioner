package models

// The keys of the models menu: the footer shows the keys of the screen in use (7 per row), F1 opens a page that
// explains every key of that screen, and ? moves into the help panel to scroll it.

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// keyHint is one key of a screen: what is pressed, a short label (footer) and what it does (F1 page).
type keyHint struct{ key, label, what string }

// navHints are on every screen.
var navHints = []keyHint{
	{"F1", "keys", "this page: every key of the screen you are on"},
	{"?", "scroll help", "moves into the help panel on the right: ↑↓ scroll it, < > page through it, Esc goes back"},
}

// screenKeys are the keys of the screen in use.
func (m *menu) screenKeys() (string, []keyHint) {
	switch m.md {
	case mdCtx:
		return "Context size", []keyHint{{"↑↓", "choose", "move between the choices"}, {"Enter", "set", "use the context under the cursor"},
			{"0-9", "type", "type a number of tokens"}, {"Esc", "back", "back to the list, nothing changed"}}
	case mdFilter:
		return "Filter", []keyHint{{"↑↓", "move", "move between the filter lines"}, {"space/Enter", "change", "tick or untick, or edit a size"},
			{"/", "family search", "search the family list"}, {"Esc", "close", "close the filter (it stays on)"}}
	case mdApply:
		return "Apply", []keyHint{{"y/Enter", "apply", "leave the menu and download, move, delete and set up as listed"}, {"n/Esc", "back", "back to the list"}}
	case mdQuit:
		return "Quit", []keyHint{{"a", "apply", "apply the changes"}, {"d", "discard", "quit and keep the config file as it was"}, {"Esc", "back", "back to the list"}}
	case mdEval:
		l := []keyHint{{"↑↓", "move", "move between the models"}, {"space", "tick", "tick or untick the model"}, {"a", "all", "tick every model shown"},
			{"n", "none", "untick all"}}
		switch m.job {
		case jobEval:
			l = append(l, keyHint{"t", "full/quick", "switch between the full and the quick eval"})
		case jobPPL:
			l = append(l, keyHint{"t", "which test", "HellaSwag, WinoGrande or both"})
		}
		return "Test screen", append(l, keyHint{"Enter", "start", "start the test in the background"}, keyHint{"Esc", "back", "back to the list"})
	case mdAct:
		return colNames[m.col] + " menu", []keyHint{{"↑↓", "choose", "move between the choices"}, {"Enter", "do it", "run or set the choice under the cursor"},
			{"Esc", "back", "back to the list"}}
	case mdUpdate:
		return m.hubKeys()
	case mdSearch:
		return "Search", []keyHint{{"type", "narrow", "the list shows the models whose name, description or family has the text"},
			{"Enter", "keep", "keep the search and go back to the list"}, {"Esc", "clear", "clear the search"}}
	case mdInput:
		return "Input", []keyHint{{"Enter", "set", "use the value"}, {"Esc", "cancel", "leave it as it was"}}
	}
	switch m.focus {
	case focApply, focUpdate, focQuit:
		return "Buttons", []keyHint{{"←→ Tab", "move", "move between the buttons, the reserve and the list"}, {"Enter", "press", "press the button"},
			{"↑", "list", "back to the list"}}
	case focReserve:
		return "Reserve", []keyHint{{"Enter", "edit", "type the GB kept free on each disk"}, {"↓ Tab", "list", "back to the list"}}
	}
	l := []keyHint{
		{"↑↓", "move", "move between models and headings; ↑ at the top reaches the reserve"},
		{"←→ Tab", "field", "move between the fields of a row (the help panel follows); on a heading, fold or open it"},
		{"space/Enter", "change", "change the field under the cursor. On INST: [ ] → [x] install → [D] install and make it the default model → [ ] remove"},
		{"d", "disk", "move the model to the other disk"},
		{"c", "context", "choose the context size"},
		{"h", "helper", "make the chat model the helper: a small model that runs next to the main one (titles, summaries, subagent work, image requests for models without vision)"},
		{"e", "eval", "the eval screen (ranking) for several models"},
		{"p", "perplexity", "the perplexity screen for several models"},
		{"b", "bench", "the benchmark screen (ROCm against Vulkan) for several models"},
		{"u", "update", "the Update menu: update installed models, find new ones on Hugging Face, the publisher safe list"},
		{"a", "apply", "show every pending change, then do them"},
		{"r", "reserve", "edit the space kept free on each disk"},
		{"/", "search", "narrow the list by name, description or family"},
		{"f", "filter", "show only some models (installed, fit, size, type, family)"},
		{"s", "sort", "sort: catalog order, rank, size, memory, speed, name"},
		{"z", "fold", "fold or open every family"},
		{"q", "quit", "leave the menu (asks when changes are not applied)"},
	}
	return "Models", l
}

// footerKeys are the footer rows: the screen's keys, 7 per row.
func (m *menu) footerKeys() []string {
	_, l := m.screenKeys()
	if m.helpFocus {
		l = []keyHint{{"↑↓", "scroll", ""}, {"< >", "page", ""}, {"Esc", "back", ""}}
	} else {
		l = append(l, navHints...)
	}
	var rows []string
	var cur []string
	for i, k := range l {
		cur = append(cur, stKey.Render(k.key)+" "+stDim.Render(k.label))
		if len(cur) == 7 || i == len(l)-1 {
			rows = append(rows, strings.Join(cur, stDim.Render(" · ")))
			cur = nil
		}
	}
	return rows
}

// openKeys opens the F1 page of the screen in use.
func (m *menu) openKeys() {
	m.keysMd, m.keysTop = m.md, 0
	m.md = mdKeys
}

// keysLines is the F1 page: how to move around, then every key of the screen.
func (m *menu) keysLines(w int) []string {
	md := m.md
	m.md = m.keysMd
	title, l := m.screenKeys()
	m.md = md
	out := []string{"", "  " + stHead.Render("Keys: "+title), ""}
	for _, k := range append(l, navHints...) {
		for i, line := range wrap(k.what, max(w-24, 20)) {
			key := ""
			if i == 0 {
				key = k.key
			}
			out = append(out, fmt.Sprintf("  %s %s", stKey.Render(fmt.Sprintf("%-14s", key)), line))
		}
	}
	out = append(out, "", "  "+stHead.Render("Moving around"))
	for _, line := range wrap("↑↓ move in a list, ←→ and Tab move between the fields of a row and the buttons, Enter or space changes the field under the cursor, Esc goes back one screen. The help panel on the right always explains the field under the cursor; ? moves into it to scroll a long text. Changes to the models are only made when you apply (a).", max(w-6, 20)) {
		out = append(out, "  "+line)
	}
	return append(out, "", stDim.Render("  Esc back"))
}

// keyGlobal handles F1 and ? and the keys of the help panel; true = the key was used.
func (m *menu) keyGlobal(k tea.KeyMsg) bool {
	if m.md == mdInput || m.md == mdSearch {
		return false
	}
	s := k.String()
	if m.helpFocus {
		switch s {
		case "up", "k":
			m.helpTop = max(m.helpTop-1, 0)
		case "down", "j":
			m.helpTop++
		case "<", ",":
			m.helpTop = max(m.helpTop-max(m.listH-2, 1), 0)
		case ">", ".":
			m.helpTop += max(m.listH-2, 1)
		case "esc", "?", "q":
			m.helpFocus = false
		}
		return true
	}
	switch {
	case s == "f1" && m.md != mdKeys:
		m.openKeys()
		return true
	case m.md == mdKeys:
		if s == "esc" || s == "q" || s == "f1" {
			m.md = m.keysMd
		}
		return true
	case s == "?":
		m.helpFocus, m.helpTop = true, 0
		return true
	}
	return false
}
