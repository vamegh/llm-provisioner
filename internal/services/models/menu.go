package models

// The model menu (`llm-provision models` on a terminal). A full-screen terminal UI built
// with bubbletea and lipgloss:
//   top     free space per disk, the reserve (editable), the GPU memory limits
//   left    the models, grouped by type and family (both fold), with search, filter and sort
//   right   help for the focused field, with this machine's numbers (below the list on narrow terminals)
//   bottom  [Apply] [Update] [Quit], the pending changes, a message line, the keys
// Apply leaves the menu and the caller downloads / moves / deletes. Update runs straight away: the menu closes,
// the changed files are downloaded and new models added to the catalog, then the menu opens again.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/sys"
)

// ---- colours (256-colour palette; lipgloss drops them when NO_COLOR is set or the terminal has none) ----------

var (
	cGreen  = lipgloss.Color("113")
	cYellow = lipgloss.Color("221")
	cRed    = lipgloss.Color("203")
	cCyan   = lipgloss.Color("81")
	cMag    = lipgloss.Color("177")
	cOrange = lipgloss.Color("215")
	cBlue   = lipgloss.Color("69")
	cGrey   = lipgloss.Color("244")
	cBorder = lipgloss.Color("240")
	cText   = lipgloss.Color("252")
	cCurBG  = lipgloss.Color("237")
	cBlack  = lipgloss.Color("233")
)

func fg(c lipgloss.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

var (
	stBorder = fg(cBorder)
	stTitle  = fg(cCyan).Bold(true)
	stHead   = fg(lipgloss.Color("255")).Bold(true)
	stText   = fg(cText)
	stDim    = fg(cGrey)
	stVal    = fg(cCyan)
	stOK     = fg(cGreen)
	stWarn   = fg(cYellow)
	stBad    = fg(cRed)
	stMove   = fg(cBlue)
	stAbl    = fg(cMag)
	stUnc    = fg(cOrange)
	stKey    = fg(cYellow).Bold(true)
	stFocus  = lipgloss.NewStyle().Background(cYellow).Foreground(cBlack).Bold(true)
	stButton = lipgloss.NewStyle().Background(cGreen).Foreground(cBlack).Bold(true)
)

// ---- layout constants ----------------------------------------------------------------------------------------

type colID int

const (
	colInst colID = iota
	colModel
	colBackend
	colHelper
	colDisk
	colSize
	colRAM
	colCtx
	colSlots
	colSamp
	colSpeed
	colRank
	colPPL
	nCols
)

// colSpeed is the BENCH field, colRank the EVAL field.
var (
	colNames = [nCols]string{"INST", "MODEL", "BACKEND", "HELPER", "DISK", "SIZE", "RAM", "CONTEXT", "SLOTS", "SAMP", "BENCH", "EVAL", "PPL"}
	colWidth = [nCols]int{4, 34, 11, 6, 6, 4, 4, 7, 5, 4, 5, 4, 4}
	colRight = [nCols]bool{false, false, false, false, false, true, true, true, true, false, true, true, true}
)

// sideMin is the terminal width from which the help panel sits beside the list.
const sideMin = 128

// focus areas
const (
	focList = iota
	focApply
	focUpdate
	focQuit
	focReserve
)

type itemKind int

const (
	itType itemKind = iota
	itFamily
	itFormat
	itModel
)

// item is one line of the list: a type heading, a family heading, a format heading (llama.cpp, vLLM, ...) or a
// model (index into rows).
type item struct {
	kind             itemKind
	typ, fam, format string
	row              int
	count, installed int
}

type modal int

const (
	mdNone modal = iota
	mdSearch
	mdCtx
	mdInput
	mdFilter
	mdApply
	mdUpdate
	mdQuit
	mdEval
	mdAct  // the menu of a field (BENCH, SAMP, EVAL, PPL)
	mdKeys // the h page: the keys of the screen in use
)

var typeOrder = []string{"chat", "image", "video", "stt", "tts", "embedding", "rerank", "audio"}

var typeLabel = map[string]string{"chat": "Chat", "stt": "Speech to text", "tts": "Voice (text to speech)",
	"embedding": "Embeddings", "rerank": "Reranking", "audio": "Music and sound", "image": "Image", "video": "Video"}

var sortNames = []string{"catalog order", "rank", "size", "memory", "speed", "name"}

// filter: what the list shows. Ticked sets that are empty mean "all".
type filter struct {
	show                     int // 0 all, 1 installed, 2 not installed
	fitOne, fitBoth, fitNone bool
	minGB, maxGB             int // 0 = no limit
	abl                      bool
	types, fams              map[string]bool
}

func defaultFilter() filter {
	return filter{fitOne: true, fitBoth: true, fitNone: true, abl: true, types: map[string]bool{}, fams: map[string]bool{}}
}

func (f filter) isDefault() bool {
	return f.show == 0 && f.fitOne && f.fitBoth && f.fitNone && f.minGB == 0 && f.maxGB == 0 && f.abl && len(f.types) == 0 && len(f.fams) == 0
}

func on(set map[string]bool, k string) bool { return len(set) == 0 || set[k] }

// toggle flips one entry of a ticked set (an empty set means all are ticked).
func toggle(set map[string]bool, all []string, k string) {
	if len(set) == 0 {
		for _, a := range all {
			set[a] = true
		}
	}
	set[k] = !set[k]
	n := 0
	for _, a := range all {
		if set[a] {
			n++
		}
	}
	if n == len(all) {
		for a := range set {
			delete(set, a)
		}
	}
}

type ctxOpt struct {
	label string
	val   int // 0 = type a number
}

type frow struct {
	kind, key string // kind: show fitOne fitBoth fitNone min max abl head type famsearch fam ok clear
}

type menu struct {
	comfyAt string // the GPU ComfyUI uses, for the BACKEND cells (comfyGPU)
	e       *env.Env
	rows    []config.Model // working copy of the catalog (the choices)
	orig    map[string]config.Model
	raw     map[string]int // free GiB per disk now
	total   map[string]int // size of each disk
	hasData bool
	reserve int

	fold   map[string]bool // "t:<type>" / "f:<type>/<family>" -> folded
	weight map[string]int  // installed + chosen models per type ("t:") and family: groups with more come first
	items  []item
	cur    int
	top    int
	col    colID
	focus  int
	md     modal
	prevMd modal
	msg    string

	input    textinput.Model
	inputFor string // ctx reserve min max famsearch
	search   string
	flt      filter
	fcur     int
	famQ     string
	sortBy   int
	ctxOpts  []ctxOpt
	ctxCur   int

	busy   bool
	upd    []Changed
	hub    *hubState // the Update menu
	updCur int
	updSel map[int]bool
	action string // apply | update | "" (quit)

	evalIDs    []string        // the eval screen: installed chat models
	evalSel    map[string]bool // ticked for eval
	evalCur    int
	evalNow    string // what a running eval is doing ("" = none)
	job        string // the test screen's test: eval, perplexity or bench
	quick      bool   // eval: the quick eval
	helperRun  bool   // eval: the helper bench (eval --helper) instead of the eval
	pplTest    string // perplexity: both, hellaswag or winogrande
	acts       []act  // the field menu (mdAct)
	actCur     int
	helperRole string          // the HELPER menu: the role whose models are listed ("" = the roles)
	engines    map[string]bool // the engines Lemonade has installed (nil = not asked: the setup choice counts)

	keysMd    modal // the screen the h page explains
	keysTop   int
	helpFocus bool // ? moved into the help panel: the keys scroll it
	helpTop   int  // first line of the help panel shown
	w, h      int
	listH     int
}

func typeOf(r config.Model) string {
	if r.Type == "" {
		return "chat"
	}
	return r.Type
}

func famOf(r config.Model) string {
	if r.Family == "" {
		return "Other"
	}
	return r.Family
}

func famKey(t, f string) string { return "f:" + t + "/" + f }

func formatKey(t, f, g string) string { return "g:" + t + "/" + f + "/" + g }

// formats are the groups of a family, in their order: how the model is run.
var formats = []string{"gguf", "vllm", "npu", "engine", "comfyui", "thenoise", "sd-cpp", "lemonade"}

var formatLabel = map[string]string{"gguf": "llama.cpp (GGUF)", "vllm": "vLLM", "npu": "NPU (FastFlowLM)", "engine": "Lemonade engines (iGPU)", "lemonade": "Lemonade",
	"comfyui": "ComfyUI", "thenoise": "Lemonade TheNoise", "sd-cpp": "Lemonade stable-diffusion.cpp"}

// formatOf is the group a model belongs to: llama.cpp GGUF files, vLLM, the NPU, or one of Lemonade's own backends
// (speech to text, voice).
func formatOf(r config.Model) string {
	switch {
	case r.IsRow(): // listed under its base
		return "gguf"
	case r.Comfy(), r.Recipe == "thenoise", r.Recipe == "sd-cpp": // image and video models, by what runs them
		return r.Recipe
	case r.Recipe == "vllm":
		return "vllm"
	case r.Recipe == "flm":
		return "npu"
	case engineOnly(r):
		return "engine"
	case pulled(r):
		return "lemonade"
	}
	return "gguf"
}

// isAbl: a build with the safety refusals removed or reduced, either kind (refusalKind).
func isAbl(r config.Model) bool { return refusalKind(r) != "" }

// refusalKind tells the two kinds of build with fewer refusals apart by their name, because they are made
// differently:
//   - "abl" abliterated: the refusal direction is removed from the weights (directional ablation, Arditi et al.
//     2024), no training; Heretic (p-e-w/heretic) is a tool that does it automatically, so "heretic" builds are
//     abliterated too. The knowledge stays; the model stops declining.
//   - "unc" uncensored / decensored / unfiltered: the name does not say how; such a build may be abliterated
//     (Heretic outputs are often published as "decensored" or "uncensored") or fine-tuned on data without refusals,
//     which also changes what it writes. The model card says which.
func refusalKind(r config.Model) string {
	u := strings.ToUpper(r.ID + " " + name(r) + " " + r.Description)
	switch {
	case strings.Contains(u, "ABLITERAT") || strings.Contains(u, "HERETIC") || strings.HasPrefix(r.ID, "abl-") || strings.Contains(r.ID, "-abl-"): // abl- after the publisher (huihui-ai-abl-...)
		return "abl"
	case strings.Contains(u, "UNCENSORED") || strings.Contains(u, "DECENSORED") || strings.Contains(u, "UNFILTERED"):
		return "unc"
	}
	return ""
}

// refusalMark is the list mark and style of a build with fewer refusals ("" = none).
func refusalMark(r config.Model) (string, lipgloss.Style) {
	switch refusalKind(r) {
	case "abl":
		return "⚠ ", stAbl
	case "unc":
		return "◇ ", stUnc
	}
	return "", stText
}

// refusalText is the help line of a build with fewer refusals.
func refusalText(r config.Model) string {
	switch refusalKind(r) {
	case "abl":
		return stAbl.Render("⚠ Abliterated: the refusal direction was removed from the weights (no training; \"heretic\" builds are made this way by the Heretic tool). It answers what the original refuses; its knowledge is the original's.")
	case "unc":
		return stUnc.Render("◇ Uncensored / decensored: built to refuse less, but the name does not say how: abliterated (no training) or fine-tuned on data without refusals (which also changes how it writes). The model card says which.")
	}
	return ""
}

func newMenu(e *env.Env) *menu {
	m := &menu{e: e, rows: menuRows(e.O.Catalog), orig: map[string]config.Model{},
		raw: map[string]int{}, total: map[string]int{}, fold: map[string]bool{}, reserve: e.O.ReserveGB,
		flt: defaultFilter(), updSel: map[int]bool{}, pplTest: "both"}
	for _, r := range m.rows {
		m.orig[r.ID] = r
	}
	for _, d := range []string{"system", "data"} {
		if r, err := root(e, d); err == nil {
			m.total[d], m.raw[d] = sys.DiskGiB(r)
			if d == "data" {
				m.hasData = true
			}
		}
	}
	for _, r := range m.rows { // families with nothing installed or chosen start folded
		k := famKey(typeOf(r), famOf(r))
		if _, ok := m.fold[k]; !ok {
			m.fold[k] = true
		}
		if r.Install || recordedDisk(r.ID) != "" {
			m.fold[k] = false
		}
	}
	if len(e.O.Engines) > 0 { // asked once: the BENCH menu offers only installed engines
		m.engines = lemonade.InstalledEngines(e)
	}
	m.input = textinput.New()
	m.input.CharLimit = 9
	m.weigh()
	m.rebuild()
	for i, it := range m.items { // start on the first model
		if it.kind == itModel {
			m.cur = i
			break
		}
	}
	return m
}

// menuRows are the catalog's models for the menu, without the engine rows that were removed (install: false and
// no longer in Lemonade): unticking a row removes it, and the next save drops it from the config file.
func menuRows(cat []config.Model) []config.Model {
	var l []config.Model
	for _, r := range cat {
		if !r.IsRow() || r.Install || recordedDisk(r.ID) != "" {
			l = append(l, r)
		}
	}
	return l
}

// weigh counts the installed and chosen models per type and family. It runs when the menu opens and after an
// update, not on every tick, so the list does not jump while you choose.
func (m *menu) weigh() {
	m.weight = map[string]int{}
	for _, r := range m.rows {
		if r.Install || recordedDisk(r.ID) != "" {
			m.weight["t:"+typeOf(r)]++
			m.weight[famKey(typeOf(r), famOf(r))]++
		}
	}
}

// ---- the list -------------------------------------------------------------------------------------------------

func (m *menu) narrowed() bool { return strings.TrimSpace(m.search) != "" || !m.flt.isDefault() }

// fit tells where a model runs at its chosen context: setOne, setBoth or setNever.
func (m *menu) fit(r config.Model) string {
	if onChosenEGPU(m.e, r) { // set to the external GPU (BENCH, GPU): it must fit there
		need := float64(r.RAMGiB)
		if kvKnown(r) {
			need = memAt(r, memCtxOf(r))
		}
		if need > eLimit(m.e) {
			return setNever
		}
		return setEGPU
	}
	if engineOnly(r) { // a container engine: the iGPU only, never both GPUs
		if fitsIGPU(m.e, r) != "" || (kvKnown(r) && memAt(r, memCtxOf(r)) > float64(limitOne(m.e)-headroomGiB)) {
			return setNever
		}
		return setOne
	}
	if kvKnown(r) {
		_, s := pickSet(m.e, r, modelOpts(m.e, r))
		return s
	}
	switch {
	case r.RAMGiB <= m.e.HW.GTT && !r.NeedsDGPU:
		return setOne
	case m.e.HW.HaveDGPU && r.RAMGiB <= bestLimit(m.e):
		return setBoth
	}
	return setNever
}

func (m *menu) passes(r config.Model) bool {
	if s := strings.ToLower(strings.TrimSpace(m.search)); s != "" {
		hay := strings.ToLower(r.ID + " " + r.Description + " " + famOf(r) + " " + name(r))
		if !strings.Contains(hay, s) {
			return false
		}
	}
	f := m.flt
	if (f.show == 1 && !r.Install) || (f.show == 2 && r.Install) {
		return false
	}
	switch m.fit(r) {
	case setOne:
		if !f.fitOne {
			return false
		}
	case setBoth:
		if !f.fitBoth {
			return false
		}
	default:
		if !f.fitNone {
			return false
		}
	}
	if (f.minGB > 0 && r.SizeGB < f.minGB) || (f.maxGB > 0 && r.SizeGB > f.maxGB) {
		return false
	}
	if !f.abl && isAbl(r) {
		return false
	}
	return on(f.types, typeOf(r)) && on(f.fams, famOf(r))
}

func (m *menu) typeList() []string {
	seen := map[string]bool{}
	var l []string
	for _, t := range typeOrder {
		seen[t] = true
		l = append(l, t)
	}
	var extra []string
	for _, r := range m.rows {
		if t := typeOf(r); !seen[t] {
			seen[t] = true
			extra = append(extra, t)
		}
	}
	sort.Strings(extra)
	l = append(l, extra...)
	sort.SliceStable(l, func(i, j int) bool { return m.weight["t:"+l[i]] > m.weight["t:"+l[j]] })
	return l
}

func (m *menu) famList() []string {
	seen := map[string]bool{}
	var l []string
	for _, r := range m.rows {
		if f := famOf(r); !seen[f] {
			seen[f] = true
			l = append(l, f)
		}
	}
	sort.Slice(l, func(i, j int) bool { return strings.ToLower(l[i]) < strings.ToLower(l[j]) })
	return l
}

func rankNum(r config.Model) int {
	n := 0
	for _, c := range r.Rank {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	if n == 0 {
		return 999
	}
	return n
}

func (m *menu) sortRows(l []int) {
	less := func(a, b config.Model) bool { return false }
	switch sortNames[m.sortBy] {
	case "rank":
		less = func(a, b config.Model) bool { return rankNum(a) < rankNum(b) }
	case "size":
		less = func(a, b config.Model) bool { return a.SizeGB < b.SizeGB }
	case "memory":
		less = func(a, b config.Model) bool { return ramShown(a) < ramShown(b) }
	case "speed":
		less = func(a, b config.Model) bool { x, _ := m.speedOf(a); y, _ := m.speedOf(b); return x > y }
	case "name":
		less = func(a, b config.Model) bool { return strings.ToLower(a.ID) < strings.ToLower(b.ID) }
	}
	sort.SliceStable(l, func(i, j int) bool { return less(m.rows[l[i]], m.rows[l[j]]) })
}

// rebuild makes the visible list from the rows, the folds, the search, the filter and the sort. The cursor stays
// on the same line when that line is still there.
func (m *menu) rebuild() {
	var keep item
	hadCur := m.cur >= 0 && m.cur < len(m.items)
	if hadCur {
		keep = m.items[m.cur]
	}
	act := m.narrowed()
	byType := map[string]map[string][]int{}
	for i, r := range m.rows {
		if !m.passes(r) {
			continue
		}
		t, f := typeOf(r), famOf(r)
		if byType[t] == nil {
			byType[t] = map[string][]int{}
		}
		byType[t][f] = append(byType[t][f], i)
	}
	m.items = nil
	for _, t := range m.typeList() {
		fams := byType[t]
		n := 0
		for _, l := range fams {
			n += len(l)
		}
		if n == 0 {
			continue // a type without models (or without matches) is hidden
		}
		inst := 0
		for _, l := range fams {
			for _, i := range l {
				if m.rows[i].Install {
					inst++
				}
			}
		}
		m.items = append(m.items, item{kind: itType, typ: t, count: n, installed: inst})
		if m.fold["t:"+t] && !act {
			continue
		}
		var names []string
		for f := range fams {
			names = append(names, f)
		}
		sort.Slice(names, func(i, j int) bool {
			wi, wj := m.weight[famKey(t, names[i])], m.weight[famKey(t, names[j])]
			if wi != wj {
				return wi > wj // the family with the most installed and chosen models first
			}
			return strings.ToLower(names[i]) < strings.ToLower(names[j])
		})
		for _, f := range names {
			l := fams[f]
			fi := 0
			for _, i := range l {
				if m.rows[i].Install {
					fi++
				}
			}
			m.items = append(m.items, item{kind: itFamily, typ: t, fam: f, count: len(l), installed: fi})
			if m.fold[famKey(t, f)] && !act {
				continue
			}
			byFormat := map[string][]int{}
			for _, i := range l {
				byFormat[formatOf(m.rows[i])] = append(byFormat[formatOf(m.rows[i])], i)
			}
			for _, g := range formats {
				gl := byFormat[g]
				if len(gl) == 0 {
					continue
				}
				gi := 0
				for _, i := range gl {
					if m.rows[i].Install {
						gi++
					}
				}
				m.items = append(m.items, item{kind: itFormat, typ: t, fam: f, format: g, count: len(gl), installed: gi})
				if m.fold[formatKey(t, f, g)] && !act {
					continue
				}
				m.sortRows(gl)
				for _, i := range m.underBase(gl) {
					m.items = append(m.items, item{kind: itModel, typ: t, fam: f, format: g, row: i})
				}
			}
		}
	}
	if hadCur {
		for i, it := range m.items {
			if it.kind == keep.kind && it.typ == keep.typ && it.fam == keep.fam && it.format == keep.format && (it.kind != itModel || it.row == keep.row) {
				m.cur = i
				return
			}
		}
	}
	if m.cur >= len(m.items) {
		m.cur = len(m.items) - 1
	}
	if m.cur < 0 {
		m.cur = 0
	}
}

// underBase puts each engine row right after its base model (rows whose base is not in the list keep their place).
func (m *menu) underBase(l []int) []int {
	in := map[string]bool{}
	rowsOf := map[string][]int{}
	for _, i := range l {
		if !m.rows[i].IsRow() {
			in[m.rows[i].ID] = true
		}
	}
	for _, i := range l {
		if r := m.rows[i]; r.IsRow() && in[r.Base] {
			rowsOf[r.Base] = append(rowsOf[r.Base], i)
		}
	}
	var out []int
	for _, i := range l {
		r := m.rows[i]
		if r.IsRow() && in[r.Base] {
			continue
		}
		out = append(out, i)
		out = append(out, rowsOf[r.ID]...)
	}
	return out
}

// cursorTo puts the cursor on a model's line (when the list shows it).
func (m *menu) cursorTo(id string) {
	for i, it := range m.items {
		if it.kind == itModel && m.rows[it.row].ID == id {
			m.cur = i
			return
		}
	}
}

func (m *menu) curItem() (item, bool) {
	if m.focus != focList || m.cur < 0 || m.cur >= len(m.items) {
		return item{}, false
	}
	return m.items[m.cur], true
}

func (m *menu) curModel() (*config.Model, bool) {
	it, ok := m.curItem()
	if !ok || it.kind != itModel {
		return nil, false
	}
	return &m.rows[it.row], true
}

func (m *menu) foldKey(it item) string {
	switch it.kind {
	case itType:
		return "t:" + it.typ
	case itFormat:
		return formatKey(it.typ, it.fam, it.format)
	}
	return famKey(it.typ, it.fam)
}

func (m *menu) setFold(it item, folded bool) {
	if m.narrowed() {
		m.msg = "folding is off while a search or filter is active"
		return
	}
	m.fold[m.foldKey(it)] = folded
	m.rebuild()
}

func (m *menu) foldAll() {
	if m.narrowed() {
		m.msg = "folding is off while a search or filter is active"
		return
	}
	open := false
	for _, it := range m.items {
		if it.kind == itFamily && !m.fold[m.foldKey(it)] {
			open = true
		}
	}
	for _, r := range m.rows {
		m.fold[famKey(typeOf(r), famOf(r))] = open
	}
	m.rebuild()
	if open { // keep the cursor on a heading
		for i, it := range m.items {
			if it.kind == itFamily {
				m.cur = i
				break
			}
		}
	}
}

// ---- disk space -------------------------------------------------------------------------------------------------

// left returns the GB left on each disk (after the reserve) once the current choices are applied.
func (m *menu) left() map[string]int {
	l := map[string]int{}
	for k, v := range m.raw {
		l[k] = v - m.reserve
	}
	for _, r := range m.rows {
		was := recordedDisk(r.ID)
		if r.Install && was != diskOf(r) {
			l[diskOf(r)] -= r.SizeGB
		}
		if was != "" && (!r.Install || was != diskOf(r)) {
			l[was] += r.SizeGB
		}
	}
	return l
}

// ---- changes ----------------------------------------------------------------------------------------------------

type change struct {
	sign  string
	style lipgloss.Style
	text  string
	gb    int
}

// rowChange is the pending change of one model ("" sign = none).
func (m *menu) rowChange(r config.Model) change {
	was := recordedDisk(r.ID)
	switch {
	case r.Install && was == "":
		return change{"+", stOK, fmt.Sprintf("%s (%d GB) on the %s disk", r.ID, r.SizeGB, diskOf(r)), r.SizeGB}
	case r.Install && was != diskOf(r):
		return change{"→", stMove, fmt.Sprintf("%s: %s disk → %s disk (%d GB)", r.ID, was, diskOf(r), r.SizeGB), r.SizeGB}
	case !r.Install && was != "":
		return change{"−", stBad, fmt.Sprintf("%s (%d GB on the %s disk)", r.ID, r.SizeGB, was), r.SizeGB}
	}
	o := m.orig[r.ID]
	var p []string
	if r.ContextSize != o.ContextSize {
		p = append(p, "context "+short(ctxOf(r)))
	}
	if r.Backend != o.Backend {
		p = append(p, "backend "+sys.OrStr(r.Backend, "fastest measured"))
	}
	if r.Options.Slots != o.Options.Slots {
		p = append(p, fmt.Sprintf("slots %d", r.Options.SlotCount()))
	}
	if r.Options.Device != o.Options.Device {
		p = append(p, "GPU "+sys.OrStr(r.Options.Device, "automatic"))
	}
	if sampChanged(r, o) {
		p = append(p, "sampling "+sys.OrStr(r.SamplingInUse().Args(), "none"))
	}
	if helpersChanged(r, o) {
		p = append(p, "helpers")
	}
	if len(p) > 0 {
		return change{"*", stVal, r.ID + ": " + strings.Join(p, ", "), 0}
	}
	return change{}
}

func (m *menu) changes() (add, move, del, ctx []change) {
	for _, r := range m.rows {
		c := m.rowChange(r)
		switch c.sign {
		case "+":
			add = append(add, c)
		case "→":
			move = append(move, c)
		case "−":
			del = append(del, c)
		case "*":
			ctx = append(ctx, c)
		}
	}
	for _, id := range m.droppedRows() {
		del = append(del, change{"−", stBad, id + " (engine row, never applied: removed from the catalog)", 0})
	}
	return
}

// droppedRows are the engine rows of the config file that the menu removed (never applied: nothing to delete in
// Lemonade), sorted.
func (m *menu) droppedRows() []string {
	var l []string
	for id, o := range m.orig {
		if o.IsRow() && m.rowIndex(id) < 0 {
			l = append(l, id)
		}
	}
	sort.Strings(l)
	return l
}

// pending: something differs from the config file (choices or the reserve).
func (m *menu) pending() bool {
	if m.reserve != m.e.O.ReserveGB {
		return true
	}
	for _, r := range m.rows {
		o := m.orig[r.ID]
		if r.Install != o.Install || diskOf(r) != diskOf(o) || r.ContextSize != o.ContextSize || helpersChanged(r, o) || r.Default != o.Default || r.Backend != o.Backend || sampChanged(r, o) || r.Options.Slots != o.Options.Slots || r.Options.Device != o.Options.Device {
			return true
		}
	}
	return len(m.droppedRows()) > 0
}

// ---- actions ----------------------------------------------------------------------------------------------------

func (m *menu) toggleInstall() {
	r, ok := m.curModel()
	if !ok {
		m.msg = "move the cursor to a model first"
		return
	}
	if !r.Install { // refuse a choice that the apply step would skip
		b, _ := baseOf(m.rows, *r)
		switch {
		case r.IsRow() && !b.Install:
			m.msg = r.ID + " runs the files of " + r.Base + ": tick " + r.Base + " first"
			return
		case r.IsRow() && engineOffer(m.e, *r, r.Engine, m.engines) != "":
			m.msg = r.ID + ": " + engineOffer(m.e, *r, r.Engine, m.engines)
			return
		case !fitsMachine(m.e, *r):
			need, limit, _ := selectable(m.e, *r)
			m.msg = fmt.Sprintf("%s needs about %d GiB of GPU memory; this machine's limit is %d GiB", r.ID, need, limit)
			return
		case r.NeedsDGPU && !m.e.HW.HaveDGPU:
			m.msg = r.ID + " needs the external GPU, which is not present"
			return
		case backendMissing(m.e, *r) != "":
			m.msg = backendMissing(m.e, *r)
			return
		case diskOf(*r) == "data" && !m.hasData:
			m.msg = "this model is set to the second disk, but none is set up (press d for the system disk)"
			return
		}
	}
	r.Install = !r.Install
	if l := m.left(); r.Install && l[diskOf(*r)] < 0 {
		r.Install = false
		m.msg = fmt.Sprintf("not enough space on the %s disk (%d GB needed, %d GB left after the %d GB reserve)", diskOf(*r), r.SizeGB, l[diskOf(*r)]+r.SizeGB, m.reserve)
		return
	}
	id := r.ID
	switch {
	case !r.Install && r.IsRow(): // an engine row unticked: removed like one unticked under BENCH
		m.untickRow(m.rowIndex(id))
	case !r.Install: // the base unticked: its engine rows go with it
		if l := m.rowsOf(id); len(l) > 0 {
			for _, x := range l {
				m.untickRow(m.rowIndex(x))
			}
			m.msg = id + " and its engine rows (" + strings.Join(l, ", ") + ") are removed on apply"
		}
	}
	m.rebuild()
	m.cursorTo(id)
}

func (m *menu) toggleDisk() {
	r, ok := m.curModel()
	if !ok {
		m.msg = "move the cursor to a model first"
		return
	}
	if !m.hasData {
		m.msg = "no second disk is set up (sudo llm-provision setup, Storage)"
		return
	}
	if pulled(*r) {
		m.msg = r.ID + " is downloaded by Lemonade itself (into its own folder): no disk choice"
		return
	}
	if r.IsRow() {
		m.msg = r.ID + " runs the files of " + r.Base + ": its disk is the one of " + r.Base
		return
	}
	old := r.Disk
	if diskOf(*r) == "system" {
		r.Disk = "data"
	} else {
		r.Disk = "system"
	}
	if l := m.left(); r.Install && l[diskOf(*r)] < 0 {
		r.Disk = old
		m.msg = "not enough space on that disk"
	}
}

func (m *menu) ctxOptions(r config.Model) []ctxOpt {
	var l []ctxOpt
	seen := map[int]bool{}
	add := func(label string, v int) {
		if v > 0 && !seen[v] && (r.NativeCtx == 0 || v <= r.NativeCtx) {
			seen[v] = true
			l = append(l, ctxOpt{label, v})
		}
	}
	add("recommended", r.Options.Ctx)
	add("tested with a real prompt", r.TestedCtx)
	if kvKnown(r) {
		n := r.Options.SlotCount() // every slot has the full context
		if onChosenEGPU(m.e, r) {
			add("largest on the external GPU", maxCtx(r, int(eLimit(m.e)))/n/1024*1024)
		}
		add("largest on the iGPU alone", maxCtx(r, limitOne(m.e))/n/1024*1024)
		if b, ok := limitBoth(m.e); ok && !engineOnly(r) {
			add("largest on both GPUs", maxCtx(r, b)/n/1024*1024)
		}
	}
	add("the model's maximum", r.NativeCtx)
	return append(l, ctxOpt{"type a number", 0})
}

func (m *menu) openCtx() {
	r, ok := m.curModel()
	if !ok {
		m.msg = "move the cursor to a model first"
		return
	}
	m.col = colCtx
	m.ctxOpts, m.ctxCur = m.ctxOptions(*r), 0
	for i, o := range m.ctxOpts {
		if o.val == ctxOf(*r) {
			m.ctxCur = i
		}
	}
	m.md = mdCtx
}

// setCtx sets the context of the current model (n = the recommended value clears the override).
func (m *menu) setCtx(n int) {
	r, ok := m.curModel()
	if !ok {
		return
	}
	switch {
	case n < 2048:
		m.msg = "context must be a number of tokens (at least 2048)"
		return
	case r.NativeCtx > 0 && n > r.NativeCtx:
		m.msg = fmt.Sprintf("the model supports at most %d tokens", r.NativeCtx)
		return
	}
	r.ContextSize = n
	if n == r.Options.Ctx {
		r.ContextSize = 0
	}
	if kvKnown(*r) {
		if m.fit(*r) == setNever {
			m.msg = fmt.Sprintf("about %d GiB needed at this context (every slot), more than this machine can give it: it may fail to load", int(memAt(*r, memCtxOf(*r))+0.999))
			if engineOnly(*r) {
				m.msg = fmt.Sprintf("about %d GiB needed at this context (every slot), more than the iGPU's %d GiB: apply gives it the largest context that fits there", int(memAt(*r, memCtxOf(*r))+0.999), limitOne(m.e))
			}
		}
	} else if n > r.Options.Ctx {
		m.msg = kvUnknownMsg(*r, n)
	}
}

// kvUnknownMsg warns that the memory of a model without kv_gib_per_100k is unknown above its recommended context.
func kvUnknownMsg(r config.Model, n int) string {
	return fmt.Sprintf("%s: the memory at %s tokens is unknown (no KV figure; ram_gib %d GiB is for %s tokens): it may fail to load", r.ID, ctxStr(n), r.RAMGiB, ctxStr(r.Options.Ctx))
}

func (m *menu) openInput(kind, val string) {
	m.inputFor = kind
	m.input.CharLimit = 9 // numbers
	if kind == "publisher" || kind == "famsearch" || kind == "hubsearch" || strings.HasPrefix(kind, "samp:") {
		m.input.CharLimit = 96
	}
	m.input.SetValue(val)
	m.input.CursorEnd()
	m.input.Focus()
	m.prevMd = m.md
	m.md = mdInput
}

func (m *menu) startUpdate() (tea.Model, tea.Cmd) { return m.openHub() }

// ---- keys -------------------------------------------------------------------------------------------------------

func (m *menu) Init() tea.Cmd { return tickEval() }

func (m *menu) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch k := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = k.Width, k.Height
		return m, nil
	case evalTick:
		m.onEvalTick()
		return m, tickEval()
	case hubChangedMsg, hubListMsg, hubDetailMsg, hubPubMsg:
		return m, m.onHubMsg(msg)
	case tea.KeyMsg:
		if k.String() == "ctrl+c" {
			m.action = ""
			return m, tea.Quit
		}
		if m.busy {
			return m, nil
		}
		if m.keyGlobal(k) {
			return m, nil
		}
		switch m.md {
		case mdSearch:
			return m.keySearch(k)
		case mdCtx:
			return m.keyCtx(k)
		case mdInput:
			return m.keyInput(k, msg)
		case mdFilter:
			return m.keyFilter(k)
		case mdEval:
			return m.keyEval(k)
		case mdAct:
			return m.keyAct(k)
		case mdApply:
			switch k.String() {
			case "y", "enter":
				if now := EvalRunning(); now != "" {
					m.md = mdNone
					m.msg = "eval / perplexity is running (" + now + "): apply restarts Lemonade; wait for it or stop it (" + stopHint + ")"
					return m, nil
				}
				m.action = "apply"
				return m, tea.Quit
			case "n", "esc", "q":
				m.md = mdNone
			}
			return m, nil
		case mdUpdate:
			return m.keyHub(k)
		case mdQuit:
			switch k.String() {
			case "a", "enter":
				m.md = mdApply
			case "d":
				m.action = ""
				return m, tea.Quit
			case "esc", "n", "q":
				m.md = mdNone
			}
			return m, nil
		}
		return m.keyMain(k)
	}
	return m, nil
}

func (m *menu) quit() (tea.Model, tea.Cmd) {
	if m.pending() {
		m.md = mdQuit
		return m, nil
	}
	m.action = ""
	return m, tea.Quit
}

// tab moves through the fields of the row, then the buttons, then the reserve.
func (m *menu) tab(d int) {
	n := int(nCols) + 4
	pos := int(m.col)
	switch m.focus {
	case focApply:
		pos = int(nCols)
	case focUpdate:
		pos = int(nCols) + 1
	case focQuit:
		pos = int(nCols) + 2
	case focReserve:
		pos = int(nCols) + 3
	}
	pos = (pos + d + n) % n
	switch {
	case pos < int(nCols):
		m.focus, m.col = focList, colID(pos)
	case pos == int(nCols):
		m.focus = focApply
	case pos == int(nCols)+1:
		m.focus = focUpdate
	case pos == int(nCols)+2:
		m.focus = focQuit
	default:
		m.focus = focReserve
	}
}

func (m *menu) keyMain(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.msg = ""
	it, haveItem := m.curItem()
	page := max(m.listH-1, 1)
	switch k.String() {
	case "q", "esc":
		return m.quit()
	case "up", "k":
		switch {
		case m.focus == focReserve:
		case m.focus != focList:
			m.focus = focList
		case m.cur > 0:
			m.cur--
		default: // from the top of the list to the reserve
			m.focus = focReserve
		}
	case "down", "j":
		switch m.focus {
		case focList:
			if m.cur < len(m.items)-1 {
				m.cur++
			} else {
				m.focus = focApply
			}
		case focReserve: // back to the top of the list
			m.focus, m.cur = focList, 0
		}
	case "pgdown":
		m.cur = min(m.cur+page, len(m.items)-1)
	case "pgup":
		m.cur = max(m.cur-page, 0)
	case "home", "g":
		m.cur = 0
	case "end", "G":
		m.cur = len(m.items) - 1
	case "left":
		switch {
		case m.focus == focUpdate || m.focus == focQuit:
			m.focus--
		case m.focus != focList:
		case haveItem && it.kind != itModel:
			m.setFold(it, true)
		case m.col > 0:
			m.col--
		}
	case "right", "l":
		switch {
		case m.focus == focApply || m.focus == focUpdate:
			m.focus++
		case m.focus != focList:
		case haveItem && it.kind != itModel:
			m.setFold(it, false)
		case m.col < nCols-1:
			m.col++
		}
	case "tab":
		m.tab(1)
	case "shift+tab":
		m.tab(-1)
	case "enter":
		switch m.focus {
		case focApply:
			m.md = mdApply
		case focUpdate:
			return m.startUpdate()
		case focQuit:
			return m.quit()
		case focReserve:
			m.openInput("reserve", strconv.Itoa(m.reserve))
		default:
			if !haveItem {
				break
			}
			if it.kind != itModel {
				m.setFold(it, !m.fold[m.foldKey(it)])
				break
			}
			switch m.col {
			case colInst:
				m.cycleInst()
			case colDisk:
				m.toggleDisk()
			case colCtx:
				m.openCtx()
			case colHelper, colBackend, colSpeed, colSlots, colSamp, colRank, colPPL:
				m.helperRole = ""
				m.openAct()
			default:
				m.msg = colNames[m.col] + " is information only (the help panel explains it); Enter changes INST, BACKEND, HELPER, DISK, CONTEXT, SLOTS, SAMP, BENCH, EVAL and PPL"
			}
		}
	case " ", "x":
		if haveItem && it.kind != itModel {
			m.setFold(it, !m.fold[m.foldKey(it)])
		} else {
			m.cycleInst()
		}
	case "d":
		m.toggleDisk()
	case "e":
		m.openEval()
	case "p":
		m.openPerplexity()
	case "b":
		m.openBench()
	case "i":
		m.switchComfyGPU()
	case "c":
		m.openCtx()
	case "a":
		m.md = mdApply
	case "u":
		return m.startUpdate()
	case "r":
		m.focus = focReserve
		m.openInput("reserve", strconv.Itoa(m.reserve))
	case "/":
		m.focus = focList
		m.md = mdSearch
	case "f":
		m.md, m.fcur = mdFilter, 0
	case "s":
		m.sortBy = (m.sortBy + 1) % len(sortNames)
		m.rebuild()
		m.msg = "sorted by " + sortNames[m.sortBy]
	case "z":
		m.foldAll()
	}
	return m, nil
}

func (m *menu) keySearch(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.Type {
	case tea.KeyEnter:
		m.md = mdNone
		for i, it := range m.items { // to the first match
			if it.kind == itModel {
				m.cur = i
				break
			}
		}
		return m, nil
	case tea.KeyEsc:
		m.search, m.md = "", mdNone
	case tea.KeyBackspace:
		if r := []rune(m.search); len(r) > 0 {
			m.search = string(r[:len(r)-1])
		}
	case tea.KeyRunes, tea.KeySpace:
		m.search += string(k.Runes)
	default:
		return m, nil
	}
	m.rebuild()
	return m, nil
}

func (m *menu) keyCtx(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch s := k.String(); {
	case s == "up" || s == "k":
		if m.ctxCur > 0 {
			m.ctxCur--
		}
	case s == "down" || s == "j":
		if m.ctxCur < len(m.ctxOpts)-1 {
			m.ctxCur++
		}
	case s == "enter":
		o := m.ctxOpts[m.ctxCur]
		if o.val == 0 {
			r, _ := m.curModel()
			m.openInput("ctx", strconv.Itoa(ctxOf(*r)))
			return m, nil
		}
		m.md = mdNone
		m.setCtx(o.val)
	case s == "esc" || s == "q":
		m.md = mdNone
	case len(s) == 1 && s[0] >= '0' && s[0] <= '9': // typing a number opens the field
		m.openInput("ctx", s)
	}
	return m, nil
}

func (m *menu) keyInput(k tea.KeyMsg, msg tea.Msg) (tea.Model, tea.Cmd) {
	switch k.Type {
	case tea.KeyEsc:
		m.md = m.prevMd
		if m.md == mdCtx {
			m.md = mdNone
		}
		if m.md == mdAct {
			m.openAct()
		}
		return m, nil
	case tea.KeyEnter:
		v := strings.TrimSpace(strings.ReplaceAll(m.input.Value(), "_", ""))
		n, err := strconv.Atoi(v)
		back := m.prevMd
		if back == mdCtx {
			back = mdNone
		}
		m.md = back
		switch m.inputFor {
		case "ctx":
			if err != nil {
				m.msg = "context must be a number of tokens"
				return m, nil
			}
			if n == 0 {
				r, _ := m.curModel()
				n = r.Options.Ctx
			}
			m.setCtx(n)
		case "reserve":
			if err != nil || n < 0 || n > 10000 {
				m.msg = "the reserve is a number of GB (0 to 10000)"
				return m, nil
			}
			m.reserve = n
			for d, l := range m.left() {
				if l < 0 {
					m.msg = fmt.Sprintf("with a %d GB reserve the chosen models do not fit on the %s disk (%d GB short): untick some", n, d, -l)
				}
			}
		case "min", "max":
			if err != nil || n < 0 {
				n = 0
			}
			if m.inputFor == "min" {
				m.flt.minGB = n
			} else {
				m.flt.maxGB = n
			}
			m.rebuild()
		case "famsearch":
			m.famQ = strings.TrimSpace(m.input.Value())
		case "publisher":
			if p := strings.TrimSpace(m.input.Value()); p != "" {
				m.setSafe(p, true)
			}
		case "hubsearch":
			m.hub.search, m.hub.cur, m.hub.top = strings.TrimSpace(m.input.Value()), 0, 0
		default:
			if key, ok := strings.CutPrefix(m.inputFor, "samp:"); ok {
				m.setSampling(key, strings.TrimSpace(m.input.Value()))
				m.openAct()
			}
		}
		return m, nil
	}
	var c tea.Cmd
	m.input, c = m.input.Update(msg)
	return m, c
}

func (m *menu) filterRows() []frow {
	l := []frow{{"show", ""}, {"fitOne", ""}, {"fitBoth", ""}, {"fitNone", ""}, {"min", ""}, {"max", ""}, {"abl", ""}, {"head", "Type"}}
	for _, t := range m.typeList() {
		for _, r := range m.rows {
			if typeOf(r) == t {
				l = append(l, frow{"type", t})
				break
			}
		}
	}
	l = append(l, frow{"famsearch", ""})
	q := strings.ToLower(m.famQ)
	for _, f := range m.famList() {
		if q == "" || strings.Contains(strings.ToLower(f), q) {
			l = append(l, frow{"fam", f})
		}
	}
	return append(l, frow{"ok", ""}, frow{"clear", ""})
}

func (m *menu) keyFilter(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	rows := m.filterRows()
	m.fcur = min(m.fcur, len(rows)-1)
	switch k.String() {
	case "up", "k":
		for m.fcur > 0 {
			m.fcur--
			if rows[m.fcur].kind != "head" {
				break
			}
		}
	case "down", "j":
		for m.fcur < len(rows)-1 {
			m.fcur++
			if rows[m.fcur].kind != "head" {
				break
			}
		}
	case "esc", "f", "q":
		m.md = mdNone
	case "/":
		m.fcur = 0
		for i, r := range rows {
			if r.kind == "famsearch" {
				m.fcur = i
			}
		}
		m.openInput("famsearch", m.famQ)
	case "left", "right", " ", "x", "enter":
		f := &m.flt
		switch r := rows[m.fcur]; r.kind {
		case "show":
			if k.String() == "left" {
				f.show = (f.show + 2) % 3
			} else {
				f.show = (f.show + 1) % 3
			}
		case "fitOne":
			f.fitOne = !f.fitOne
		case "fitBoth":
			f.fitBoth = !f.fitBoth
		case "fitNone":
			f.fitNone = !f.fitNone
		case "abl":
			f.abl = !f.abl
		case "min":
			m.openInput("min", strconv.Itoa(f.minGB))
		case "max":
			m.openInput("max", strconv.Itoa(f.maxGB))
		case "type":
			toggle(f.types, m.typeList(), r.key)
		case "fam":
			toggle(f.fams, m.famList(), r.key)
		case "famsearch":
			m.openInput("famsearch", m.famQ)
		case "ok":
			m.md = mdNone
		case "clear":
			m.flt, m.famQ = defaultFilter(), ""
		}
		m.rebuild()
	}
	return m, nil
}

// keyUpdate is the screen of the installed models with changed files (in the Update menu).
func (m *menu) keyUpdate(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	n := len(m.upd)
	switch k.String() {
	case "up", "k":
		if m.updCur > 0 {
			m.updCur--
		}
	case "down", "j":
		if m.updCur < n-1 {
			m.updCur++
		}
	case " ", "x":
		if m.updCur < len(m.upd) && m.upd[m.updCur].Unknown {
			m.msg = "this model was downloaded before file ids were recorded: changes cannot be detected"
			break
		}
		if n > 0 {
			m.updSel[m.updCur] = !m.updSel[m.updCur]
		}
	case "enter":
		for _, v := range m.updSel {
			if v {
				m.action = "update"
				return m, tea.Quit
			}
		}
		m.msg = "nothing is ticked: no update"
	case "esc", "q":
		m.hub.screen = uHome
	}
	return m, nil
}

// ---- drawing helpers ----------------------------------------------------------------------------------------

// fit pads or cuts s (which may hold colour codes) to exactly n columns.
func fitW(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if lipgloss.Width(s) > n {
		s = ansi.Truncate(s, n, "…")
	}
	return s + strings.Repeat(" ", n-lipgloss.Width(s))
}

func cell(s string, w int, right bool) string {
	if len([]rune(s)) > w {
		s = string([]rune(s)[:w-1]) + "…"
	}
	if right {
		return strings.Repeat(" ", w-lipgloss.Width(s)) + s
	}
	return s + strings.Repeat(" ", w-lipgloss.Width(s))
}

func hl(n int) string { return strings.Repeat("─", max(n, 0)) }

// seg is a border piece of width n with a title: "─ Title ─────".
func seg(title string, n int) string {
	if n < 4 {
		return hl(n)
	}
	t := fitW(title, min(lipgloss.Width(title), n-3))
	return "─ " + t + " " + hl(n-3-lipgloss.Width(t))
}

// wrap breaks text into lines of width n.
func wrap(text string, n int) []string {
	return strings.Split(lipgloss.NewStyle().Width(max(n, 10)).Render(text), "\n")
}

func ctxStr(n int) string {
	if n == 0 {
		return "-"
	}
	return short(n)
}

func gib(v float64) string { return fmt.Sprintf("%d GiB", int(v+0.999)) }

func (m *menu) setName(s string) string {
	switch s {
	case setOne:
		return "iGPU alone"
	case setBoth:
		return "both GPUs"
	case setEGPU:
		return "external GPU"
	}
	return "does not fit"
}

func (m *menu) setStyle(s string) lipgloss.Style {
	switch s {
	case setOne, setEGPU:
		return stOK
	case setBoth:
		return stWarn
	}
	return stBad
}

func rankStyle(r config.Model) lipgloss.Style {
	switch n := rankNum(r); {
	case n <= 3:
		return stOK
	case n <= 7:
		return stWarn
	case n < 999:
		return stBad
	}
	return stDim
}

// ---- the screen ---------------------------------------------------------------------------------------------

func (m *menu) View() string {
	egpuMu.Lock()
	egpuCacheOn = true
	egpuMu.Unlock()
	defer func() { egpuMu.Lock(); egpuCacheOn = false; egpuMu.Unlock() }()
	if m.action != "" {
		return ""
	}
	w, h := m.w, m.h
	if w == 0 {
		w, h = 140, 44
	}
	if w < 80 || h < 20 {
		return fmt.Sprintf("The terminal is %dx%d; the model menu needs at least 80x20. Make the window larger (q quits).", w, h)
	}
	B := stBorder.Render
	inner := w - 2
	side := w >= sideMin
	rw := 0
	if side {
		rw = min(60, max(44, inner/3))
	}
	lw := inner
	if side {
		lw = inner - rw - 1
	}
	bodyH := h - 7 - len(m.footer())
	helpTitle, helpText := m.help()
	if m.helpFocus {
		helpTitle += " (scrolling)"
	}
	var out []string
	out = append(out, B("┌")+stTitle.Render(" llm-provision ")+B("─ ")+stHead.Render("Models")+" "+B(hl(inner-24)+"┐"))
	out = append(out, B("│")+fitW(" "+m.statusLine(), inner)+B("│"))
	out = append(out, B("│")+fitW(" "+m.apiLine(), inner)+B("│"))
	if side {
		out = append(out, B("├"+seg(m.leftTitle(), lw)+"┬"+seg(helpTitle, rw)+"┤"))
		m.listH = bodyH
		L := m.leftLines(lw, bodyH)
		R := m.helpLines(helpText, rw, bodyH)
		for i := 0; i < bodyH; i++ {
			out = append(out, B("│")+fitW(L[i], lw)+B("│")+fitW(R[i], rw)+B("│"))
		}
		out = append(out, B("├"+hl(lw)+"┴"+hl(rw)+"┤"))
	} else {
		hh := min(12, bodyH/2)
		lh := bodyH - hh - 1
		m.listH = lh
		out = append(out, B("├"+seg(m.leftTitle(), lw)+"┤"))
		for _, l := range m.leftLines(lw, lh) {
			out = append(out, B("│")+fitW(l, lw)+B("│"))
		}
		out = append(out, B("├"+seg(helpTitle, lw)+"┤"))
		for _, l := range m.helpLines(helpText, lw, hh) {
			out = append(out, B("│")+fitW(l, lw)+B("│"))
		}
		out = append(out, B("├"+hl(lw)+"┤"))
	}
	for _, l := range m.footer() {
		out = append(out, B("│")+fitW(" "+l, inner)+B("│"))
	}
	out = append(out, B("└"+hl(inner)+"┘"))
	return strings.Join(out, "\n")
}

func (m *menu) diskBar(d, label string, left int) string {
	total := m.total[d]
	free := left + m.reserve
	if total <= 0 {
		return label + " ?"
	}
	used := float64(total-max(free, 0)) / float64(total)
	n := min(max(int(used*12+0.5), 0), 12)
	st := stOK
	switch {
	case left < 0:
		st = stBad
	case float64(free) < 0.25*float64(total):
		st = stWarn
	}
	return label + " " + st.Render(strings.Repeat("█", n)) + stBorder.Render(strings.Repeat("░", 12-n)) + " " + stVal.Render(fmt.Sprintf("%d GB", max(free, 0))) + " free"
}

func (m *menu) statusLine() string {
	l := m.left()

	s := m.diskBar("system", "System disk", l["system"])
	if m.hasData {
		s += "   " + m.diskBar("data", "Second disk", l["data"])
	} else {
		s += "   " + stDim.Render("Second disk: none")
	}
	res := fmt.Sprintf("[ %d GB ]", m.reserve)
	if m.focus == focReserve {
		res = stFocus.Render(res)
	} else {
		res = stVal.Render(res)
	}
	s += "   Reserve " + res
	g := fmt.Sprintf("GPU %s", stVal.Render(fmt.Sprintf("%d GiB", m.e.HW.GTT)))
	if b, ok := limitBoth(m.e); ok {
		g = fmt.Sprintf("GPU %s / %s", stVal.Render(fmt.Sprint(m.e.HW.GTT)), stVal.Render(fmt.Sprintf("%d GiB", b)))
	}
	return s + "   " + g
}

// apiLine is the address and key other machines use (llm-client asks for the key).
func (m *menu) apiLine() string {
	k := lemonade.APIKey()
	if k == "" {
		k = "none (sudo llm-provision setup generates it)"
	}
	return fmt.Sprintf("API %s   key %s", stVal.Render(fmt.Sprintf("http://%s:%d", sys.Hostname(), m.e.O.Port)), stVal.Render(k))
}

func (m *menu) leftTitle() string {
	n := 0
	for _, r := range m.rows {
		if m.passes(r) {
			n++
		}
	}
	t := fmt.Sprintf("Models %d of %d", n, len(m.rows))
	if strings.TrimSpace(m.search) != "" {
		t += fmt.Sprintf(" · search %q", m.search)
	}
	if !m.flt.isDefault() {
		t += " · filtered"
	}
	if m.sortBy > 0 {
		t += " · by " + sortNames[m.sortBy]
	}
	switch m.md {
	case mdCtx:
		t = "Context size"
	case mdFilter:
		t = "Filter"
	case mdApply:
		t = "Apply these changes?"
	case mdUpdate:
		t = m.hubTitle()
	case mdQuit:
		t = "Quit"
	case mdEval:
		t = "Eval (ranking test)"
		switch m.job {
		case jobPPL:
			t = "Perplexity (llama-perplexity, information only)"
		case jobBench:
			t = "Bench (speed per backend, engine or GPU)"
		}
	case mdAct:
		t = m.actTitle()
	case mdKeys:
		t = "Keys (h)"
	}
	return stTitle.Render(t)
}

func (m *menu) leftLines(w, h int) []string {
	var l []string
	md := m.md
	if md == mdInput {
		md = m.prevMd
	}
	switch md {
	case mdCtx:
		l = m.ctxLines()
	case mdFilter:
		l = m.filterLines()
	case mdApply:
		l = m.applyLines()
	case mdUpdate:
		l = m.hubLines(w, h)
	case mdEval:
		l = m.evalLines()
	case mdAct:
		l = m.actLines()
	case mdKeys:
		l = m.keysLines(w)
		if len(l) > h {
			l = l[min(m.keysTop, len(l)-h):]
		}
	case mdQuit:
		l = []string{"", "  The changes are not applied yet.", "",
			"  " + stKey.Render("a") + " apply them    " + stKey.Render("d") + " discard them and quit    " + stKey.Render("Esc") + " back to the list"}
	default:
		l = m.listLines(w, h)
	}
	for len(l) < h {
		l = append(l, "")
	}
	return l[:h]
}

func (m *menu) headerRow() string {
	s := "      "
	for c := colInst; c < nCols; c++ {
		t := colNames[c]
		if (c == colRank && m.sortBy == 1) || (c == colSize && m.sortBy == 2) || (c == colRAM && m.sortBy == 3) || (c == colSpeed && m.sortBy == 4) || (c == colModel && m.sortBy == 5) {
			t += map[bool]string{true: "▼", false: "▲"}[c == colSpeed]
		}
		t = cell(t, colWidth[c], colRight[c])
		if m.focus == focList && c == m.col {
			t = stWarn.Bold(true).Underline(true).Render(t)
		} else {
			t = stHead.Render(t)
		}
		s += t + " "
	}
	return s
}

func (m *menu) listLines(w, h int) []string {
	l := []string{m.headerRow()}
	rowsH := h - 1
	if m.cur < m.top {
		m.top = m.cur
	}
	if m.cur >= m.top+rowsH {
		m.top = m.cur - rowsH + 1
	}
	if m.top > max(len(m.items)-rowsH, 0) {
		m.top = max(len(m.items)-rowsH, 0)
	}
	if len(m.items) == 0 {
		return append(l, "", stDim.Render("  No model matches the search / filter (Esc clears the search, f changes the filter)."))
	}
	for i := m.top; i < len(m.items) && i < m.top+rowsH; i++ {
		l = append(l, m.itemLine(i, w))
	}
	if m.top+rowsH < len(m.items) {
		l[len(l)-1] = stDim.Render(fmt.Sprintf("  ↓ %d more", len(m.items)-m.top-rowsH+1))
	}
	return l
}

func (m *menu) itemLine(i, w int) string {
	it := m.items[i]
	isCur := i == m.cur && m.focus == focList
	bg := func(s lipgloss.Style) lipgloss.Style {
		if isCur {
			return s.Background(cCurBG)
		}
		return s
	}
	cur := bg(stText).Render("  ")
	if isCur {
		cur = bg(stKey).Render("▶ ")
	}
	if it.kind != itModel {
		arrow := "▼"
		if m.fold[m.foldKey(it)] && !m.narrowed() {
			arrow = "▶"
		}
		var t string
		if it.kind == itType {
			t = fmt.Sprintf("%s %s (%d)", arrow, typeLabel[it.typ], it.count)
			if typeLabel[it.typ] == "" {
				t = fmt.Sprintf("%s %s (%d)", arrow, it.typ, it.count)
			}
		} else if it.kind == itFormat {
			t = fmt.Sprintf("    %s %s (%d)", arrow, formatLabel[it.format], it.count)
		} else {
			t = fmt.Sprintf("  %s %s (%d)", arrow, it.fam, it.count)
		}
		if it.installed > 0 {
			t += fmt.Sprintf("   %d chosen", it.installed)
		}
		st := stTitle
		switch it.kind {
		case itFamily:
			st = stHead
		case itFormat:
			st = stVal
		}
		return cur + bg(st).Render(fitW(t, w-2))
	}
	r := m.rows[it.row]
	ch := m.rowChange(r)
	mark := bg(stText).Render("  ")
	if ch.sign != "" {
		mark = bg(ch.style).Render(ch.sign + " ")
	}
	base := stText
	if !r.Install {
		base = stDim
	}
	s := cur + mark + bg(base).Render("  ")
	for c := colInst; c < nCols; c++ {
		var t string
		st := base
		switch c {
		case colInst:
			t = "[ ]"
			if r.Install {
				t, st = "[x]", stOK
			}
			if r.Install && r.Default {
				t = "[D]"
			}
		case colModel:
			t = r.ID
			if r.IsRow() { // under its base
				t = "↳ " + r.ID
			}
			if mk, ms := refusalMark(r); mk != "" {
				t, st = mk+t, ms
			}
		case colBackend:
			t = m.backendText(r)
			if r.Backend != m.orig[r.ID].Backend || r.Options.Device != m.orig[r.ID].Options.Device {
				st = stVal
			}
		case colSlots:
			t = "-"
			if hasSlots(r) {
				t = strconv.Itoa(r.Options.SlotCount())
			}
			if r.Options.Slots != m.orig[r.ID].Options.Slots {
				st = stVal
			}
		case colHelper:
			t = m.helperCell(r)
			if t == "✓" {
				st = stOK
			}
			if helpersChanged(r, m.orig[r.ID]) {
				st = stVal
			}

		case colDisk:
			t = diskOf(r)
			if ch.sign == "→" {
				st = stMove
			}
		case colSize:
			t = strconv.Itoa(r.SizeGB)
		case colRAM:
			t = strconv.Itoa(ramShown(r))
			st = m.setStyle(m.fit(r))
		case colSpeed:
			t = m.benchText(r)
			if _, est := m.speedOf(r); est {
				st = stDim
			}
			if r.Backend != m.orig[r.ID].Backend || m.rowsChanged(r.ID) {
				st = stVal
			}
		case colSamp:
			t = sampText(r)
			if t == "own" {
				st = stVal
			}
		case colPPL:
			t = pplText(r)
		case colCtx:
			t = ctxStr(ctxOf(r))
			if r.ContextSize != 0 {
				st = stVal
			}
		case colRank:
			t = evalText(r)
			st = rankStyle(r)
			if h := helperEvalCell(m.rows, r); h != "" { // a helper row: its helper score
				t, st = h, stVal
			}
		}
		if r.Media() && (c == colCtx || c == colSamp || c == colPPL || c == colRank || c == colSlots || c == colHelper) {
			t, st = "-", base // not for image and video models
		}
		t = cell(t, colWidth[c], colRight[c])
		if isCur && c == m.col {
			s += stFocus.Render(t) + bg(base).Render(" ")
		} else {
			s += bg(st).Render(t) + bg(base).Render(" ")
		}
	}
	if pad := w - lipgloss.Width(s); pad > 0 {
		s += bg(base).Render(strings.Repeat(" ", pad))
	}
	return s
}

func (m *menu) ctxLines() []string {
	r, ok := m.curModel()
	if !ok {
		return nil
	}
	l := []string{"", "  " + stHead.Render(r.ID) + stDim.Render("   now "+ctxStr(ctxOf(*r))+" tokens"), ""}
	for i, o := range m.ctxOpts {
		var t string
		if o.val == 0 {
			t = fmt.Sprintf("%-28s", o.label+" ...")
		} else {
			rr := *r
			rr.ContextSize = o.val
			set := m.fit(rr)
			mem := float64(rr.RAMGiB)
			if kvKnown(rr) {
				mem = memAt(rr, o.val)
			}
			t = fmt.Sprintf("%-28s %7s   %8s   ", o.label, ctxStr(o.val), gib(mem)) + m.setStyle(set).Render(m.setName(set))
		}
		if i == m.ctxCur {
			l = append(l, stKey.Render("  ▶ ")+stFocus.Render(ansi.Strip(t)))
		} else {
			l = append(l, "    "+t)
		}
	}
	return append(l, "", stDim.Render("  ↑↓ choose   Enter set   a digit types a number   Esc back"))
}

func check(b bool) string {
	if b {
		return stOK.Render("[x]")
	}
	return stDim.Render("[ ]")
}

func (m *menu) filterLines() []string {
	f := m.flt
	l := []string{""}
	shows := []string{"all", "installed", "not installed"}
	for i, r := range m.filterRows() {
		var t string
		switch r.kind {
		case "show":
			var p []string
			for j, s := range shows {
				mark := "( )"
				if f.show == j {
					mark = stOK.Render("(•)")
				}
				p = append(p, mark+" "+s)
			}
			t = "Show       " + strings.Join(p, "  ")
		case "fitOne":
			t = "Fits       " + check(f.fitOne) + " the iGPU alone"
		case "fitBoth":
			t = "           " + check(f.fitBoth) + " only on both GPUs"
		case "fitNone":
			t = "           " + check(f.fitNone) + " does not fit"
		case "min":
			t = fmt.Sprintf("Size from  [ %d ] GB", f.minGB)
		case "max":
			v := "no limit"
			if f.maxGB > 0 {
				v = fmt.Sprintf("%d GB", f.maxGB)
			}
			t = "Size to    [ " + v + " ]"
		case "abl":
			t = "Abliterated " + check(f.abl) + " show"
		case "head":
			t = stHead.Render(r.key)
		case "type":
			n := 0
			for _, x := range m.rows {
				if typeOf(x) == r.key {
					n++
				}
			}
			t = fmt.Sprintf("           %s %s (%d)", check(on(f.types, r.key)), typeLabel[r.key], n)
		case "famsearch":
			t = stHead.Render("Family") + "     search: [ " + m.famQ + " ]  (/ or Enter)"
		case "fam":
			n := 0
			for _, x := range m.rows {
				if famOf(x) == r.key {
					n++
				}
			}
			t = fmt.Sprintf("           %s %s (%d)", check(on(f.fams, r.key)), r.key, n)
		case "ok":
			t = "< OK >"
		case "clear":
			t = "< Clear >"
		}
		if i == m.fcur {
			l = append(l, stKey.Render("  ▶ ")+t)
		} else {
			l = append(l, "    "+t)
		}
	}
	return append(l, "", stDim.Render("  ↑↓ move   space / Enter change   / family search   Esc close (the filter stays)"))
}

func (m *menu) applyLines() []string {
	add, move, del, ctx := m.changes()
	l := []string{""}
	if was, now := m.defaultChange(); was != "" && now == "" { // first, so it is not missed
		l = append(l, "  "+stBad.Bold(true).Render("NO DEFAULT MODEL: "+was+" stops being the default."),
			"  "+stBad.Render("user.Default is deleted: OpenCode and DeepSeek Harness have no default model and nothing is loaded at start."),
			"  "+stDim.Render("n / Esc, then [D] on a model's INST, to keep one."), "")
	}
	sec := func(t string, st lipgloss.Style, c []change) {
		if len(c) == 0 {
			return
		}
		l = append(l, "  "+st.Render(t))
		for _, x := range c {
			l = append(l, "      "+x.text)
		}
	}
	sec("Download", stOK, add)
	sec("Move", stMove, move)
	sec("Delete (files and Lemonade entry)", stBad, del)
	sec("Settings (context, backend, engines, sampling)", stVal, ctx)
	if m.reserve != m.e.O.ReserveGB {
		l = append(l, "  "+stVal.Render(fmt.Sprintf("Reserve: %d GB → %d GB", m.e.O.ReserveGB, m.reserve)))
	}
	if was, now := m.defaultChange(); was != now {
		l = append(l, "  "+stVal.Render(fmt.Sprintf("Default model: %s → %s", sys.OrStr(was, "none"), sys.OrStr(now, "none"))))
	}
	if len(l) == 1 {
		l = append(l, "  Nothing changes; the models are checked and their settings written again.")
	}
	l = append(l, m.helperLines()...)
	return append(l, "", "  "+stKey.Render("y")+" / "+stKey.Render("Enter")+" OK      "+stKey.Render("n")+" / "+stKey.Render("Esc")+" back to the list")
}

func (m *menu) updateLines() []string {
	l := []string{""}
	if len(m.upd) > 0 {
		l = append(l, "  "+stHead.Render("Installed models with newer files"))
	}
	line := func(i int, t string) {
		mark := check(m.updSel[i])
		if i < len(m.upd) && m.upd[i].Unknown {
			mark = stDim.Render(" - ")
		}
		if i == m.updCur {
			l = append(l, stKey.Render("  ▶ ")+mark+" "+t)
		} else {
			l = append(l, "    "+mark+" "+t)
		}
	}
	for i, c := range m.upd {
		switch {
		case c.Unknown:
			line(i, stDim.Render(fmt.Sprintf("%-34s cannot check (downloaded before file ids were recorded)", c.Model.ID)))
		case c.Note != "":
			line(i, fmt.Sprintf("%-34s %s", c.Model.ID, c.Note))
		default:
			line(i, fmt.Sprintf("%-34s %d of %d files changed (%.1f GB)", c.Model.ID, c.Files, c.Of, c.GB))
		}
	}
	if len(m.upd) == 0 {
		l = append(l, "  Installed models: no changed files.")
	}
	return append(l, "", stDim.Render("  ↑↓ move   space tick   Enter update now (downloads straight away)   Esc back to the Update menu"))
}

func (m *menu) footer() []string {
	btn := func(f int, t string) string {
		if m.focus == f {
			return stButton.Render(t)
		}
		return stText.Render(t)
	}
	f1 := btn(focApply, "[ Apply ]") + "  " + btn(focUpdate, "[ Update ]") + "  " + btn(focQuit, "[ Quit ]") + "    "
	add, move, del, ctx := m.changes()
	sum := func(c []change) int {
		n := 0
		for _, x := range c {
			n += x.gb
		}
		return n
	}
	var p []string
	if len(add) > 0 {
		p = append(p, stOK.Render(fmt.Sprintf("+%d download %d GB", len(add), sum(add))))
	}
	if len(move) > 0 {
		p = append(p, stMove.Render(fmt.Sprintf("→%d move %d GB", len(move), sum(move))))
	}
	if len(del) > 0 {
		p = append(p, stBad.Render(fmt.Sprintf("−%d delete %d GB", len(del), sum(del))))
	}
	if len(ctx) > 0 {
		p = append(p, stVal.Render(fmt.Sprintf("*%d settings", len(ctx))))
	}
	if m.reserve != m.e.O.ReserveGB {
		p = append(p, stVal.Render("reserve changed"))
	}
	if was, now := m.defaultChange(); was != now {
		if now == "" {
			p = append(p, stBad.Render("NO default model"))
		} else {
			p = append(p, stVal.Render("default changed"))
		}
	}
	if len(p) == 0 {
		f1 += stDim.Render("No pending changes")
	} else {
		f1 += stDim.Render("Pending: ") + strings.Join(p, "  ")
	}
	f2 := stWarn.Render(m.msg)
	if m.msg == "" && m.evalNow != "" {
		f2 = stWarn.Render("eval running: ") + m.evalNow
	}
	switch {
	case m.md == mdInput:
		label := map[string]string{"ctx": "Context size (tokens, 0 = recommended)", "reserve": "Reserve per disk (GB)", "min": "Smallest size (GB)", "max": "Largest size (GB, 0 = no limit)", "famsearch": "Family search", "publisher": "Publisher to add to the safe list (its Hugging Face name, the part before the / of a model)", "hubsearch": "Search (model or publisher name; empty = all)"}[m.inputFor]
		f2 = stHead.Render(label+": ") + m.input.View() + stDim.Render("   Enter set · Esc cancel")
	case m.md == mdSearch:
		f2 = stHead.Render("Search: ") + m.search + stKey.Render("▏") + stDim.Render("   type to narrow the list · Enter keep · Esc clear")
	case m.busy:
		f2 = stWarn.Render(m.msg)
	}
	return append([]string{f1, f2}, m.footerKeys()...)
}

// ---- the help panel -----------------------------------------------------------------------------------------

func (m *menu) helpLines(text string, w, h int) []string {
	l := wrap(text, w-2)
	for i := range l {
		l[i] = " " + l[i]
	}
	if len(l) > h { // ? scrolls it (helpTop)
		m.helpTop = min(m.helpTop, len(l)-h+1)
		l = l[m.helpTop:]
		if len(l) > h {
			more := fmt.Sprintf(" … %d more lines: ? scrolls the help", len(l)-h+1)
			if m.helpFocus {
				more = fmt.Sprintf(" … %d more lines (↑↓ scroll, < > page, Esc back)", len(l)-h+1)
			}
			l = append(l[:h-1], stKey.Render(more))
		}
	} else {
		m.helpTop = 0
	}
	for len(l) < h {
		l = append(l, "")
	}
	return l
}

// help returns the panel title and text for what has the focus.
func (m *menu) help() (string, string) {
	md := m.md
	if md == mdInput {
		md = m.prevMd
		if m.inputFor == "reserve" {
			return "Help: RESERVE", m.helpReserve()
		}
	}
	switch md {
	case mdCtx:
		if r, ok := m.curModel(); ok {
			return "Help: CONTEXT", m.helpCtx(*r)
		}
	case mdFilter:
		return "Help: FILTER", m.helpFilter()
	case mdApply:
		return "Help: APPLY", m.helpApply()
	case mdUpdate:
		return m.hubHelp()
	case mdQuit:
		return "Help: QUIT", "Apply runs the pending changes. Discard leaves the menu and the config file as they were."
	case mdEval:
		switch m.job {
		case jobPPL:
			return "Help: PERPLEXITY", m.helpEval()
		case jobBench:
			return "Help: BENCH", m.helpEval()
		}
		return "Help: EVAL", m.helpEval()
	case mdAct:
		if r, ok := m.curModel(); ok {
			return "Help: " + colNames[m.col], m.colHelp(*r)
		}
	case mdSearch:
		return "Help: SEARCH", "The list shows the models whose name, description or family contains the text. Folding is off while searching: every family with a match is open. Enter keeps the search, Esc clears it."
	}
	switch m.focus {
	case focApply:
		return "Help: APPLY", m.helpApply()
	case focUpdate:
		return "Help: UPDATE", m.helpUpdateButton()
	case focQuit:
		return "Help: QUIT", "Leave the menu. When there are changes that are not applied, it asks: apply them, discard them, or go back."
	case focReserve:
		return "Help: RESERVE", m.helpReserve()
	}
	it, ok := m.curItem()
	if !ok {
		return "Help", ""
	}
	switch it.kind {
	case itType:
		return "Help: " + strings.ToUpper(typeLabel[it.typ]), m.helpType(it)
	case itFamily:
		return "Help: FAMILY " + it.fam, m.helpFamily(it)
	case itFormat:
		return "Help: " + strings.ToUpper(formatLabel[it.format]), m.helpFormat(it)
	}
	return "Help: " + colNames[m.col], m.colHelp(m.rows[it.row])
}

// colHelp is the help of the focused field of a model.
func (m *menu) colHelp(r config.Model) string {
	return map[colID]func(config.Model) string{colInst: m.helpInst, colModel: m.helpModel, colBackend: m.helpBackend, colHelper: m.helpHelper, colDisk: m.helpDisk, colSize: m.helpSize,
		colRAM: m.helpRAM, colSpeed: m.helpBench, colCtx: m.helpCtx, colSlots: m.helpSlots, colSamp: m.helpSamp, colRank: m.helpRank, colPPL: m.helpPPL}[m.col](r)
}

func hdr(s string) string { return stHead.Render(s) }

func (m *menu) helpInst(r config.Model) string {
	var b strings.Builder
	b.WriteString(hdr(r.ID) + "\n\n")
	if r.IsRow() {
		b.WriteString("Install: this engine row is registered in Lemonade with the files of " + r.Base + " when you apply (nothing is downloaded). Unticking it deletes its Lemonade entry when you apply; the files stay with " + r.Base + ".\n\n")
	} else {
		b.WriteString("Install: the model is downloaded from Hugging Face and set up in Lemonade when you apply. Unticking an installed model deletes its files and its Lemonade entry (and its engine rows) when you apply.\n\n")
	}
	switch d := recordedDisk(r.ID); {
	case d != "":
		b.WriteString("Now: " + stOK.Render("installed") + " on the " + d + " disk, Lemonade name " + stVal.Render(lemonadeID(r)) + "\n")
	default:
		b.WriteString("Now: " + stDim.Render("not installed") + "\n")
	}
	if c := m.rowChange(r); c.sign != "" {
		b.WriteString("On apply: " + c.style.Render(c.sign+" "+c.text) + "\n")
	}
	switch m.fit(r) {
	case setNever:
		b.WriteString("\n" + stBad.Render("It does not fit this machine's GPU memory at its context.") + "\n")
	case setBoth:
		b.WriteString("\n" + stWarn.Render("At this context it needs both GPUs.") + "\n")
	}
	b.WriteString("\n" + stKey.Render("space") + " / " + stKey.Render("x") + " / " + stKey.Render("Enter") + " cycle: [ ] → [x] install → [D] install and make it the default model (loaded after every Lemonade start; OpenCode and DeepSeek Harness start with it) → [ ] remove. Only one model is the default; speech and other non-chat models go [ ] → [x] → [ ].")
	return b.String()
}

func (m *menu) helpModel(r config.Model) string {
	var b strings.Builder
	b.WriteString(hdr(r.ID) + "\n" + r.Description + "\n\n")
	switch p := config.Publisher(r); p {
	case "":
		fmt.Fprintf(&b, "Publisher: %s\n", stDim.Render("unknown (no Hugging Face repo in its entry)"))
	case "lemonade":
		fmt.Fprintf(&b, "Publisher: %s\n", stVal.Render("Lemonade's own model registry (Lemonade downloads it)"))
	default:
		fmt.Fprintf(&b, "Publisher: %s (huggingface.co/%s)\n", stVal.Render(p), p)
	}
	fmt.Fprintf(&b, "Family:   %s\nType:     %s\nLemonade: %s\n", stVal.Render(famOf(r)), stVal.Render(typeLabel[typeOf(r)]), stVal.Render(lemonadeID(r)))
	if r.IsRow() {
		fmt.Fprintf(&b, "Engine:   %s, with the files of %s (engine row: nothing of its own to download)\n", stVal.Render(r.Engine), stVal.Render(r.Base))
	}
	if src := r.Source; src != "" {
		fmt.Fprintf(&b, "Source:   %s\n", stVal.Render(src))
	} else if repo := repoOf(r); repo != "" {
		fmt.Fprintf(&b, "Source:   %s\n", stVal.Render(repo))
	} else if r.Pull != "" {
		fmt.Fprintf(&b, "Source:   %s\n", stVal.Render("Lemonade registry: "+r.Pull+" (Lemonade downloads it)"))
	}
	var ab []string
	for _, a := range config.ModelAbilities {
		if r.Has(a) {
			ab = append(ab, map[string]string{"vision": "vision (image input)", "tts": "voice", "stt": "speech to text", "image": "image generation", "tools": "tool calling"}[a])
		}
	}
	if len(ab) > 0 {
		fmt.Fprintf(&b, "Can do:   %s\n", stVal.Render(strings.Join(ab, ", ")))
	}
	if r.Helper {
		b.WriteString(stOK.Render("Recommended helper: tested as one (small, fast, vision, thinking off); the HELPER field of a chat model offers it when it fits next to it.") + "\n")
	}
	if r.Default {
		b.WriteString(stOK.Render("[D] Default model: loaded after every Lemonade start (not pinned: another model can replace it); OpenCode (llm-client) and DeepSeek Harness start with it.") + "\n")
	}
	if typeOf(r) == "chat" && !r.Has("vision") {
		b.WriteString(stDim.Render("No vision: image requests go to its vision helper (HELPER) through a Lemonade router, "+routerName(r)+".") + "\n")
	}
	if r.Eval != nil {
		fmt.Fprintf(&b, "Eval:     %s\n", stVal.Render(r.Eval.Summary()))
	}
	if t := refusalText(r); t != "" {
		b.WriteString(t + "\n")
	}
	if a := r.SamplingInUse().Args(); a != "" {
		b.WriteString("\n" + hdr("Sampling") + " (written as llama-server defaults; SAMP changes it)\n" + stVal.Render(a) + "\n")
		if r.Sampling != nil && r.Sampling.Source != "" {
			b.WriteString(stDim.Render(r.Sampling.Source) + "\n")
		}
	}
	if r.Notes != "" {
		b.WriteString("\n" + hdr("Notes") + "\n" + r.Notes)
	}
	if typeOf(r) == "chat" && !pulled(r) {
		b.WriteString("\n\n" + hdr("Helpers") + ": the HELPER field (right of MODEL) chooses the models that do this model's small jobs: titles, summaries, subagent work, images, voice, speech to text.\n" +
			hdr("Default") + ": [D] in INST (space or Enter on INST: [ ] → [x] → [D] → [ ]). The default model is loaded after every Lemonade start and is the one OpenCode and DeepSeek Harness start with.")
	}
	return b.String()
}

func (m *menu) diskLine(d string, l map[string]int) string {
	r, err := root(m.e, d)
	if err != nil {
		return stDim.Render("not set up (sudo llm-provision setup, Storage)")
	}
	return fmt.Sprintf("%s, %s free after your choices (reserve %d GB kept)", r, stVal.Render(fmt.Sprintf("%d GB", max(l[d], 0))), m.reserve)
}

func (m *menu) helpDisk(r config.Model) string {
	l := m.left()
	var b strings.Builder
	b.WriteString(hdr(r.ID) + "\n\n")
	b.WriteString("Disk: where the files of this model live. Every model can be on its own disk.\n\n")
	fmt.Fprintf(&b, "System disk: %s\n\nSecond disk: %s\n\n", m.diskLine("system", l), m.diskLine("data", l))
	b.WriteString("Chosen: " + stVal.Render(diskOf(r)) + " disk")
	if d := recordedDisk(r.ID); d != "" && d != diskOf(r) {
		b.WriteString(stMove.Render(fmt.Sprintf(" (now on the %s disk: apply copies the %d GB, registers the model again, then removes the old copy)", d, r.SizeGB)))
	}
	b.WriteString("\n\n" + stKey.Render("d") + " / " + stKey.Render("Enter") + " switches the disk.")
	return b.String()
}

func (m *menu) helpSize(r config.Model) string {
	l := m.left()
	var b strings.Builder
	b.WriteString(hdr(r.ID) + "\n\n")
	fmt.Fprintf(&b, "Size: the download, %s on disk.\n\n", stVal.Render(fmt.Sprintf("%d GB", r.SizeGB)))
	fmt.Fprintf(&b, "Its disk (%s) has %s left after your choices; %d GB are kept free as the reserve (r changes it).\n", diskOf(r), stVal.Render(fmt.Sprintf("%d GB", max(l[diskOf(r)], 0))), m.reserve)
	if r.SizeGB > ramShown(r) {
		b.WriteString("\nThe file is larger than the memory it needs: part of it is read from the disk while it runs (lazy loading, -lzm on / -lm mmap / Engram tables), so a fast NVMe matters.\n")
	}
	return b.String()
}

func (m *menu) helpRAM(r config.Model) string {
	var b strings.Builder
	b.WriteString(hdr(r.ID) + "\n\n")
	b.WriteString("RAM: the GPU memory the model needs at its chosen context. On this machine the GPU uses system memory (unified).\n\n")
	c := memCtxOf(r)
	if n := r.Options.SlotCount(); n > 1 {
		fmt.Fprintf(&b, "%d slots, each with its own KV cache of %s tokens: the KV cache is for %s tokens.\n", n, ctxStr(ctxOf(r)), ctxStr(c))
	}
	total := float64(ramShown(r))
	if kvKnown(r) {
		total = memAt(r, c)
		file := float64(r.SizeGB) * 0.9313
		kv := r.KVGiBPer100k * float64(c) / 100000
		rest := total - kv - file
		fmt.Fprintf(&b, "At %s tokens:\n", ctxStr(c))
		if rest >= 0 {
			fmt.Fprintf(&b, "  model file   %s\n  KV cache     %s (%.1f GiB per 100k tokens)\n  the rest     %s (compute buffers, vision)\n", gib(file), gib(kv), r.KVGiBPer100k, gib(rest))
		} else {
			fmt.Fprintf(&b, "  KV cache     %s (%.1f GiB per 100k tokens)\n  model + rest %s (part of the %s file stays on the disk)\n", gib(kv), r.KVGiBPer100k, gib(total-kv), gib(file))
		}
		fmt.Fprintf(&b, "  total        %s\n\n", stHead.Render(gib(total)))
	} else {
		fmt.Fprintf(&b, "About %s (a fixed value: this model has no KV figure, so it does not change with the context).\n\n", stHead.Render(gib(total)))
	}
	fmt.Fprintf(&b, "Limits: iGPU alone %s", stVal.Render(fmt.Sprintf("%d GiB", limitOne(m.e))))
	if bl, ok := limitBoth(m.e); ok {
		fmt.Fprintf(&b, ", both GPUs %s", stVal.Render(fmt.Sprintf("%d GiB", bl)))
	}
	set := m.fit(r)
	b.WriteString("\nResult: " + m.setStyle(set).Render(m.setName(set)) + "\n")
	if n := m.splitNote(r); n != "" {
		b.WriteString(n + "\n")
	}

	b.WriteString(stDim.Render("\nThe numbers are estimates from our tests and the GGUF header; a long real prompt needs a little more."))
	return b.String()
}

func (m *menu) helpCtx(r config.Model) string {
	var b strings.Builder
	b.WriteString(hdr(r.ID) + "\n\n")
	b.WriteString("Context: how many tokens the model can see at once: your prompt, the files it reads and its own answer. More context needs more memory (the KV cache).\n\n")
	if n := r.Options.SlotCount(); n > 1 {
		fmt.Fprintf(&b, "It has %d slots (SLOTS): each has this context, so the memory below is for %d times the tokens.\n\n", n, n)
	}
	if engineOnly(r) {
		b.WriteString("It runs on the iGPU only: apply gives it at most the largest context that fits there.\n\n")
	}
	row := func(label string, v int) {
		if v <= 0 {
			return
		}
		rr := r
		rr.ContextSize = v
		set := m.fit(rr)
		mem := float64(rr.RAMGiB)
		if kvKnown(rr) {
			mem = memAt(rr, memCtxOf(rr))
		}
		fmt.Fprintf(&b, "  %-17s %6s %8s  %s\n", label, ctxStr(v), gib(mem), m.setStyle(set).Render(m.setName(set)))
	}
	row("recommended", r.Options.Ctx)
	row("tested", r.TestedCtx)
	if kvKnown(r) {
		n := r.Options.SlotCount()
		row("iGPU maximum", maxCtx(r, limitOne(m.e))/n/1024*1024)
		if bl, ok := limitBoth(m.e); ok && !engineOnly(r) {
			row("both GPUs max", maxCtx(r, bl)/n/1024*1024)
		}
	}
	row("model's maximum", r.NativeCtx)
	b.WriteString("\n")
	c := ctxOf(r)
	set := m.fit(r)
	fmt.Fprintf(&b, "Chosen: %s tokens → %s\n", stVal.Render(ctxStr(c)), m.setStyle(set).Render(m.setName(set)))
	if kvKnown(r) {
		fmt.Fprintf(&b, "Every 100k tokens add %s.\n", stVal.Render(fmt.Sprintf("%.1f GiB", r.KVGiBPer100k)))
		if one := maxCtx(r, limitOne(m.e)); set == setBoth && one > 0 {
			b.WriteString(stWarn.Render(fmt.Sprintf("Above %s it runs on both GPUs (layer split). %s or less keeps the second GPU free.", ctxStr(one), ctxStr(one))) + "\n")
		}
		if n := m.splitNote(r); n != "" {
			b.WriteString(n + "\n")
		}
	} else {
		b.WriteString(stDim.Render("No KV figure for this model: the memory shown does not change with the context.") + "\n")
	}
	if r.TestedCtx == 0 {
		b.WriteString(stDim.Render("Not tested with a real long prompt on this machine yet.") + "\n")
	}
	b.WriteString("\n" + stKey.Render("c") + " / " + stKey.Render("Enter") + ": choose one of these or type a number.")
	return b.String()
}

func (m *menu) helpRank(r config.Model) string {
	n := 0
	for _, x := range m.rows {
		if x.Rank != "" {
			n++
		}
	}
	var b strings.Builder
	b.WriteString(hdr(r.ID) + "\n\n")
	b.WriteString(helperEvalHelp(m.rows, r))
	b.WriteString("EVAL: the rank from llm-provision eval, our own tests with exact answers: a 50 KB ledger (20 planted errors), a 100 KB project plan (34 planted issues), 10 Go tasks with hidden tests. Score = 25 ledger + 25 plan + 50 coding; 1 is the best score, \"=\" is a tie. " +
		"Bonus: real faults of the plan that models found and that were not planted (14 so far). Finding one is never counted as wrong; it is listed below and gives no points. " +
		"q after the rank: a quick eval ranked it (the ledger and 3 Go tasks, 16k thinking budget, at most 2 hours; score = 50 ledger + 50 coding), a rougher measure than the full eval.\n\n")
	switch {
	case r.Eval == nil:
		b.WriteString(stDim.Render("This model has no eval result yet, so it is not ranked.") + "\n")
	case r.Eval.Incomplete != "":
		b.WriteString(stWarn.Render("Its last eval is incomplete, so it is not ranked: "+r.Eval.Incomplete+". Run eval again (e).") + "\n")
	default:
		fmt.Fprintf(&b, "Rank %s of %d ranked models, score %s (tested %s).\n", rankStyle(r).Render(r.Rank), n, stVal.Render(fmt.Sprintf("%.1f", r.Eval.Score)), r.Eval.Date)
		if r.Eval.Quick() {
			b.WriteString(stWarn.Render("Ranked by a quick eval.") + " Run the full eval for the full measure.\n")
		}
		b.WriteString("\n")
		b.WriteString(evalDetail(*r.Eval))
	}
	b.WriteString("\n" + hdr("llama-perplexity") + " " + stDim.Render("(information, not in the score or the rank)") + "\n")
	if p := r.Perplexity; p != nil {
		place, of := pplPlace(m.rows, r.ID)
		est := ""
		if p.Estimated {
			est = ", estimated"
		}
		if p.Failed() {
			fmt.Fprintf(&b, "  no score (%s, %d min)\n", p.Date, p.Minutes)
		} else {
			fmt.Fprintf(&b, "  HellaSwag %.1f %%, WinoGrande %.1f %% (place %d of %d by their average; %s, %d min%s)\n", p.HellaSwag, p.WinoGrande, place, of, p.Date, p.Minutes, est)
		}
		b.WriteString(pplNotes(*p))
	} else {
		b.WriteString(stDim.Render("  no result yet") + "\n")
	}
	b.WriteString("\n" + stKey.Render("Enter") + ": run the full or the quick eval of this model. " + stKey.Render("e") + " opens the eval screen for several models, " + stKey.Render("p") + " the perplexity screen.")
	return b.String()
}

// PlanBonusText is what each bonus issue of the plan test is (set by the eval package from its key).
var PlanBonusText = map[string]string{}

// evalDetail is the result of each test: what was found, the points it gave and how long it took.
func evalDetail(e config.EvalResult) string {
	lp, pp, cp := e.Points()
	t := func(min int) string {
		if min == 0 {
			return ""
		}
		return stDim.Render(fmt.Sprintf(", %d min", min))
	}
	res := func(found, of, wrong int, skipped string) string {
		if skipped != "" {
			return stWarn.Render("skipped (" + skipped + ")")
		}
		return fmt.Sprintf("%d of %d found, %d wrong", found, of, wrong)
	}
	var b strings.Builder
	if e.Quick() { // the ledger counts 50, no plan test, the first 3 Go tasks
		b.WriteString(stWarn.Render("Quick eval:") + " the ledger and the first 3 of the 10 Go tasks, 16k thinking budget, at most 2 hours.\n")
		fmt.Fprintf(&b, "%s %s\n  %s%s\n", hdr("Ledger"), stVal.Render(fmt.Sprintf("%.1f / 50", lp)), res(e.LedgerFound, config.EvalLedgerErrors, e.LedgerWrong, e.LedgerSkipped), t(e.LedgerMin))
		fmt.Fprintf(&b, "%s %s\n", hdr("Plan"), stDim.Render("not part of the quick eval"))
		fmt.Fprintf(&b, "%s %s\n  %d of %d test cases of 3 tasks (%d on the first try)%s\n", hdr("Coding"), stVal.Render(fmt.Sprintf("%.1f / 50", cp)), e.CodingFinal, e.CodingTotal, e.CodingFirst, t(e.CodingMin))
		if e.TimedOut {
			b.WriteString(stWarn.Render("The 2-hour limit stopped it: the tests not run count 0.") + "\n")
		}
		fmt.Fprintf(&b, "\nTotal eval time %s.\n", stVal.Render(hm(e.Minutes)))
		return b.String()
	}
	fmt.Fprintf(&b, "%s %s\n  %s%s\n", hdr("Ledger"), stVal.Render(fmt.Sprintf("%.1f / 25", lp)), res(e.LedgerFound, config.EvalLedgerErrors, e.LedgerWrong, e.LedgerSkipped), t(e.LedgerMin))
	fmt.Fprintf(&b, "%s %s\n  %s%s\n", hdr("Plan"), stVal.Render(fmt.Sprintf("%.1f / 25", pp)), res(e.PlanFound, config.EvalPlanIssues, e.PlanWrong, e.PlanSkipped), t(e.PlanMin))
	if e.PlanSkipped == "" && !e.Quick() {
		fmt.Fprintf(&b, "  %s %s\n", hdr("Bonus"), stVal.Render(fmt.Sprintf("%d of %d", len(e.PlanBonus), config.EvalPlanBonus))+stDim.Render(" (real faults found that were not planted; no points)"))
		for _, id := range e.PlanBonus {
			fmt.Fprintf(&b, "    %s %s\n", stVal.Render(id), stDim.Render(PlanBonusText[id]))
		}
	}
	fmt.Fprintf(&b, "%s %s\n  %d of %d test cases (%d on the first try)%s\n", hdr("Coding"), stVal.Render(fmt.Sprintf("%.1f / 50", cp)), e.CodingFinal, e.CodingTotal, e.CodingFirst, t(e.CodingMin))
	fmt.Fprintf(&b, "\nTotal eval time %s.\n", stVal.Render(hm(e.Minutes)))
	return b.String()
}

func (m *menu) helpType(it item) string {
	return fmt.Sprintf("%s: %d model(s), %d chosen.\n\nModels are grouped by type, then by family. Lemonade keeps one model loaded per type.\n\n%s / %s or %s / %s fold and open; %s folds or opens every family.",
		hdr(typeLabel[it.typ]), it.count, it.installed, stKey.Render("Enter"), stKey.Render("space"), stKey.Render("←"), stKey.Render("→"), stKey.Render("z"))
}

// formatHelp says how the models of a format group are run.
var formatHelp = map[string]string{
	"gguf":     "GGUF files run by llama.cpp (built on this machine, ROCm or Vulkan). The tool downloads the files itself and registers them with Lemonade.",
	"vllm":     "Hugging Face models in their own format (FP16, FP8, AWQ) run by Lemonade's vLLM backend (vllm:rocm). Lemonade downloads them. Needs vLLM turned on in setup (Optional).",
	"npu":      "Small models run on the NPU by Lemonade's FastFlowLM backend (flm:npu). Lemonade downloads them. Needs the NPU turned on in setup (Optional).",
	"engine":   "Models only one of Lemonade's engines runs (Halogen .hgn files, DS4's own GGUFs, ROCmFP4 builds for ROCm FPX, Loom packages, Strata's Qwen builds). Lemonade downloads them and runs them on the iGPU only (the container engines in a podman container; their memory check uses the iGPU alone). Needs the engine ticked in setup (Optional).",
	"lemonade": "Models Lemonade downloads and runs with its own backends (whisper.cpp for speech to text, Kokoro for voice).",
}

func (m *menu) helpFormat(it item) string {
	return fmt.Sprintf("%s · %s: %d model(s), %d chosen.\n\n%s\n\n%s / %s or %s / %s fold and open the group.",
		hdr(it.fam), hdr(formatLabel[it.format]), it.count, it.installed, formatHelp[it.format],
		stKey.Render("Enter"), stKey.Render("space"), stKey.Render("←"), stKey.Render("→"))
}

func (m *menu) helpFamily(it item) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d model(s), %d chosen.\n\nA family is the base model. Builds of it (other quantizations, abliterated builds, fine-tunes) belong to the same family.\n\n", hdr(it.fam), it.count, it.installed)
	used := 0
	for _, r := range m.rows {
		if typeOf(r) != it.typ || famOf(r) != it.fam {
			continue
		}
		fmt.Fprintf(&b, "  %s %-22s %4d GB\n", check(r.Install), r.ID, r.SizeGB)
		if recordedDisk(r.ID) != "" {
			used += r.SizeGB
		}
	}
	fmt.Fprintf(&b, "\nOn disk now: %d GB.\n\n%s / %s or %s / %s fold and open.", used, stKey.Render("Enter"), stKey.Render("space"), stKey.Render("←"), stKey.Render("→"))
	return b.String()
}

func (m *menu) helpReserve() string {
	l := m.left()
	return fmt.Sprintf("Reserve: the space kept free on each disk, so the system and other files never run out. A model that would use it is refused.\n\nNow %s per disk.\nSystem disk: %s\nSecond disk: %s\n\n%s / %s changes it; it is saved as reserve_gb in the config file when you apply.",
		stVal.Render(fmt.Sprintf("%d GB", m.reserve)), m.diskLine("system", l), m.diskLine("data", l), stKey.Render("r"), stKey.Render("Enter"))
}

func (m *menu) helpApply() string {
	add, move, del, ctx := m.changes()
	return fmt.Sprintf("Apply: shows the list of changes, then on OK leaves the menu and runs them: %s downloads, %s moves, %s deletions, %s context changes. The choices are saved in the config file.\n\nApply only does what you changed: models already installed are not downloaded again or checked for newer files (that is Update, Update installed models). Downloads resume when they are interrupted: run the menu again.",
		stOK.Render(strconv.Itoa(len(add))), stMove.Render(strconv.Itoa(len(move))), stBad.Render(strconv.Itoa(len(del))), stVal.Render(strconv.Itoa(len(ctx))))
}

func (m *menu) helpUpdateButton() string {
	return "Update: newer versions of the installed models (files changed on Hugging Face; for the models Lemonade downloaded, a newer version in its registry; the NPU model can only be pulled again), updated when you confirm, new models from Hugging Face by kind: llama.cpp (GGUF), vLLM, speech to text, voice; and the Lemonade engine models of its own registry (Loom, Halogen, DS4, Gufo, Strata) for the installed engines. Each list shows the most downloaded models that fit this machine, with their publishers; a model you choose is added to this menu (not installed). The publisher safe list is set there too.\n\nA model the installed llama.cpp cannot load is marked; build a newer llama.cpp with Update in sudo llm-provision setup."
}

func (m *menu) helpUpdateItem() string {
	if m.updCur < len(m.upd) {
		c := m.upd[m.updCur]
		if c.Unknown {
			return hdr(c.Model.ID) + "\n\nThis model was downloaded before the tool recorded the Hugging Face file ids, so a change cannot be detected."
		}
		if c.Note != "" {
			return hdr(c.Model.ID) + "\n\nLemonade downloaded this model: " + c.Note + ". Update runs lemonade pull for it."
		}
		return fmt.Sprintf("%s\n\n%d of its %d files changed on Hugging Face since the download (%.1f GB). Update downloads only those files and registers the model again.", hdr(c.Model.ID), c.Files, c.Of, c.GB)
	}
	return ""
}

func (m *menu) helpFilter() string {
	rows := m.filterRows()
	if m.fcur >= len(rows) {
		return ""
	}
	switch rows[m.fcur].kind {
	case "show":
		return "Show all models, only the ticked (installed or chosen) ones, or only the others."
	case "fitOne", "fitBoth", "fitNone":
		return "Where the model runs at its chosen context: on the iGPU alone, only with both GPUs (layer split), or not at all on this machine."
	case "min", "max":
		return "Only models whose download is within this size (GB). 0 = no limit."
	case "abl":
		return "Show or hide the builds with fewer refusals: ⚠ abliterated (the refusal direction removed from the weights, also \"heretic\" builds) and ◇ uncensored / decensored (made to refuse less; the name does not say how)."
	case "type":
		return "Model types: chat, speech to text, voice, embeddings, reranking, music and sound. Only types that are in the catalog are listed."
	case "famsearch", "fam":
		return "Families in the catalog with their model count. / or Enter on the search line narrows this list when there are many families."
	case "clear":
		return "Back to showing every model."
	}
	return "Close the filter; it stays active until you clear it (the list title shows \"filtered\")."
}

// ---- running it -----------------------------------------------------------------------------------------------

// runUpdate does what the Update screen chose: new models go into the catalog (config file, not installed) and
// the changed files of installed models are downloaded. The menu's own pending choices are not saved here.
func (m *menu) runUpdate() {
	e := m.e
	var refresh []config.Model
	for i, c := range m.upd {
		if m.updSel[i] && !c.Unknown {
			refresh = append(refresh, c.Model)
		}
	}
	if len(refresh) > 0 {
		if n := UpdateModels(e, refresh); n > 0 {
			sys.Warn("%d model(s) failed to update", n)
		}
	}
	m.upd, m.updSel, m.md = nil, map[int]bool{}, mdNone
	m.weigh()
	m.rebuild()
}

// Menu shows the model menu. It returns true when the user chose to apply; the choices are then in e.O.
func Menu(e *env.Env) bool {
	config.LoadCatalog(e.O)
	m := newMenu(e)
	for {
		m.action = ""
		if _, err := tea.NewProgram(m, tea.WithAltScreen()).Run(); err != nil {
			sys.Die("menu: %v", err)
		}
		if m.action != "update" {
			break
		}
		m.runUpdate()
		sys.ReadLine("\n  Press Enter to return to the menu ")
	}
	if m.action != "apply" {
		fmt.Println("No changes saved.")
		return false
	}
	e.O.ModelCatalog = config.OwnRows(m.rows) // engine rows keep only their own fields
	e.O.ReserveGB = m.reserve
	config.LoadCatalog(e.O)
	return true
}

// ---- small helpers used by other files ------------------------------------------------------------------------

func ctxOf(r config.Model) int {
	if r.ContextSize > 0 {
		return r.ContextSize
	}
	return r.Options.Ctx
}

// memCtxOf is the context the memory is for: ctxOf for each of the model's slots (each has its own KV cache).
func memCtxOf(r config.Model) int { return ctxOf(r) * r.Options.SlotCount() }

// ramShown is the memory the model needs at its chosen context (the fixed ram_gib without kv_gib_per_100k).
func ramShown(r config.Model) int {
	if !kvKnown(r) {
		return r.RAMGiB
	}
	return int(memAt(r, memCtxOf(r)) + 0.999)
}

func short(n int) string {
	switch {
	case n == 0:
		return "-"
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%dM", n>>20)
	case n >= 1024:
		return fmt.Sprintf("%dk", n/1024)
	}
	return strconv.Itoa(n)
}
