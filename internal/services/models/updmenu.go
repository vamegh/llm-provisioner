package models

// The Update menu of the models menu (u): update the installed models whose files changed, and browse Hugging Face
// for new models of each kind (llama.cpp GGUF, vLLM, speech to text, voice) that fit this machine, by model or by
// publisher, with the publisher safe list. Builds you tick are added to the models menu (not installed) when you
// leave the Update menu.

import (
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/sys"
)

// the screens of the Update menu
const (
	uHome = iota
	uChanged
	uList
	uPubs
	uDetail
)

// the fields of a list row
const (
	ucCheck = iota
	ucModel
	ucPub
	ucDown
	ucSize
	ucDate
	ucN
)

var ucNames = [ucN]string{"", "MODEL", "PUBLISHER", "DOWNLOADS", "SIZE", "UPDATED"}

// sortOrders: per field, the order names after the default (Enter cycles them and back to the default).
var sortOrders = map[int][2]string{ucDown: {"most downloaded first", "least downloaded first"},
	ucSize: {"largest first", "smallest first"}, ucDate: {"newest first", "oldest first"}}

// buildKey names a ticked build of a model.
func buildKey(repo, build string) string { return repo + "\x00" + build }

// ticked are the ticked builds of a model, sorted.
func (m *menu) ticked(repo string) []string {
	var l []string
	for _, c := range m.hub.chosen {
		if c.d.Model.ID == repo {
			l = append(l, c.b.Name)
		}
	}
	sort.Strings(l)
	return l
}

// added maps the builds of a Hugging Face repo that are in the models menu already (installed or not) to the
// entry's id. A repo with one build only (vLLM, voice) is added as "".
func (m *menu) added(repo string) map[string]string {
	out := map[string]string{}
	for _, r := range m.rows {
		src := r.Source
		if src == "" {
			src = r.PullRepo
		}
		rp, v, _ := strings.Cut(src, ":")
		if src == "" && r.HF != nil && len(r.HF.Files) > 0 { // a catalog entry with a file list: its build from the files
			rp = r.HF.Files[0].Repo
			for _, inc := range r.HF.Files[0].Include {
				if b := buildOf(strings.ReplaceAll(inc, "*", "x")); b != "" {
					v = b
					break
				}
			}
		}
		if strings.EqualFold(rp, repo) {
			out[v] = r.ID
		}
		if r.Pull != "" && r.Pull == repo { // a Lemonade registry model (engine models: the list's id is the registry name)
			out[""] = r.ID
		}
	}
	return out
}

// addedID is the models menu entry of a build, "" when the build is not in the models menu.
func (m *menu) addedID(repo, build string) string {
	a := m.added(repo)
	if id, ok := a[build]; ok {
		return id
	}
	return a[""]
}

// chosenBuild is a ticked build, added to the models menu when the Update menu is left.
type chosenBuild struct {
	d    *hubDetail
	b    hubBuild
	kind string
}

type hubState struct {
	screen  int
	homeCur int
	checked bool // the installed models were checked for changed files

	kind     string
	pub      string // the list shows only this publisher's models
	pubFrom  string // the list key before Enter on PUBLISHER (Enter again goes back to it)
	list     []hubModel
	listKey  string
	cur, top int // in the view
	col      int // the field of the row
	sortCol  int // the field the list is sorted by (0 = the default order)
	sortDir  int // 0 or 1: the order of sortOrders
	search   string

	pubs       []hubPublisher
	pubKey     string
	safe       bool // the publishers screen shows the safe list
	pcur, ptop int
	pubBack    int // the screen Esc on the publishers screen goes back to
	lBack      int // the screen Esc on the list goes back to

	detail *hubDetail
	dcur   int

	chosen  map[string]chosenBuild // buildKey(repo, build) -> a ticked build (several per model can be ticked)
	remove  map[string]bool        // models menu entries marked [-]: removed from the models menu when the Update menu is left
	loading string
	gen     int
	lists   map[string][]hubModel // loaded lists by key
}

type hubChangedMsg struct {
	changed []Changed
	warn    string // shown in the message line (printing would break the screen)
}
type hubListMsg struct {
	gen  int
	key  string
	list []hubModel
	err  error
	pubs bool // loaded for the publishers screen
}
type hubDetailMsg struct {
	gen int
	d   *hubDetail
	err error
}
type hubPubMsg struct{ name string }

// openHub opens the Update menu and checks the installed models in the background.
func (m *menu) openHub() (tea.Model, tea.Cmd) {
	if m.hub == nil {
		m.hub = &hubState{lists: map[string][]hubModel{}, chosen: map[string]chosenBuild{}}
	}
	m.hub.screen, m.hub.checked = uHome, false
	m.md = mdUpdate
	e := m.e
	return m, func() tea.Msg { c, w := ChangedModels(e); return hubChangedMsg{c, w} }
}

// closeHub leaves the Update menu: the ticked builds are added to the models menu.
func (m *menu) closeHub() {
	h := m.hub
	n := 0
	var ids []string
	var keys []string
	for k := range h.chosen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		c := h.chosen[k]
		if id, ok := m.addBuild(c.kind, c.d, c.b); ok {
			n++
			ids = append(ids, id)
		}
		delete(h.chosen, k)
	}
	m.md = mdNone
	var gone []string
	for id := range h.remove {
		if m.removeEntry(id) {
			gone = append(gone, id)
		}
	}
	h.remove = map[string]bool{}
	sort.Strings(gone)
	var msg []string
	if n > 0 {
		sort.Strings(ids)
		msg = append(msg, fmt.Sprintf("%d model(s) added to the models menu, not installed (tick them to install): %s", n, strings.Join(ids, ", ")))
	}
	if len(gone) > 0 {
		msg = append(msg, fmt.Sprintf("%d removed from the models menu: %s", len(gone), strings.Join(gone, ", ")))
	}
	if len(msg) > 0 {
		m.msg = strings.Join(msg, "; ")
	}
}

// whyKeep is why a models menu entry cannot be removed from the list ("" = it can): it (or one of its engine rows)
// is installed or ticked to install, or it comes with the tool.
func (m *menu) whyKeep(id string) string {
	for _, r := range m.rows {
		if r.ID != id && !(r.IsRow() && r.Base == id) {
			continue
		}
		if r.Install || m.orig[r.ID].Install || recordedDisk(r.ID) != "" {
			return r.ID + " is installed (or ticked to install): uninstall it first (models menu: INST to [ ], then a to apply), then remove it here"
		}
	}
	for _, t := range config.TemplateCatalog() {
		if t.ID == id {
			return id + " comes with the tool's catalog: it stays in the models menu (not installed)"
		}
	}
	return ""
}

// toggleRemove marks or unmarks a models menu entry for removal ([-]), when it can be removed.
func (m *menu) toggleRemove(id string) {
	h := m.hub
	if h.remove == nil {
		h.remove = map[string]bool{}
	}
	switch {
	case h.remove[id]:
		delete(h.remove, id)
		m.msg = id + " stays in the models menu"
	case m.whyKeep(id) != "":
		m.msg = m.whyKeep(id)
	default:
		h.remove[id] = true
		m.msg = id + " marked [-]: removed from the models menu when you leave the Update menu (Enter again keeps it)"
	}
}

// removeEntry takes a not-installed entry and its engine rows out of the models menu and the config file.
func (m *menu) removeEntry(id string) bool {
	if m.whyKeep(id) != "" {
		return false
	}
	drop := func(r config.Model) bool { return r.ID == id || (r.IsRow() && r.Base == id) }
	e := m.e
	var keep []config.Model
	for _, r := range e.O.ModelCatalog {
		if !drop(r) {
			keep = append(keep, r)
		}
	}
	if len(keep) == len(e.O.ModelCatalog) {
		return false
	}
	e.O.ModelCatalog = keep
	config.SaveQuiet(e.O)
	config.LoadCatalog(e.O)
	var rows []config.Model
	for _, r := range m.rows {
		if drop(r) {
			delete(m.orig, r.ID)
			continue
		}
		rows = append(rows, r)
	}
	m.rows = rows
	m.rebuild()
	return true
}

// homeItems are the lines of the first screen.
func (m *menu) homeItems() []string {
	l := []string{"changed"}
	for _, k := range hubKinds {
		l = append(l, k.key)
	}
	return append(l, "safe", "pubs")
}

// hubListKey names a list: the kind, and the publisher or the safe list it was loaded for.
func (m *menu) hubListKey(kind, pub string, forPubs bool) string {
	switch {
	case pub != "":
		return kind + "|pub:" + pub
	case forPubs || !m.e.O.PublisherSafeList:
		return kind + "|all"
	}
	return kind + "|safe:" + strings.Join(m.e.O.TrustedPublishers, ",")
}

// loadList shows a list, loading it from Hugging Face when it is not loaded yet.
func (m *menu) loadList(kind, pub string, forPubs bool) tea.Cmd {
	h := m.hub
	key := m.hubListKey(kind, pub, forPubs)
	if l, ok := h.lists[key]; ok {
		m.showList(key, l, forPubs)
		return m.pubInfoCmd()
	}
	var authors []string
	switch {
	case pub != "":
		authors = []string{pub}
	case kind == hubEngineKind: // Lemonade's registry: the safe list of Hugging Face publishers does not apply
	case !forPubs && m.e.O.PublisherSafeList:
		authors = m.e.O.TrustedPublishers
		if len(authors) == 0 {
			m.showList(key, nil, false)
			return nil
		}
	}
	h.gen++
	gen, e := h.gen, m.e
	h.loading = "reading the most downloaded " + hubKindLabel(kind) + " from Hugging Face ..."
	if kind == hubEngineKind {
		h.loading = "reading Lemonade's model registry ..."
	}
	return func() tea.Msg {
		l, err := hubList(e, kind, authors)
		return hubListMsg{gen: gen, key: key, list: l, err: err, pubs: forPubs}
	}
}

func (m *menu) showList(key string, l []hubModel, forPubs bool) {
	h := m.hub
	if forPubs {
		h.pubs, h.pubKey, h.pcur, h.ptop, h.screen = hubPublishers(m.e, l), key, 0, 0, uPubs
		return
	}
	h.list, h.listKey, h.cur, h.top, h.screen = l, key, 0, 0, uList
	if h.col == 0 && h.sortCol == 0 {
		h.col = ucCheck
	}
}

// view is the list as shown: the search applied, in the chosen order.
func (m *menu) view() []hubModel {
	h := m.hub
	q := strings.ToLower(strings.TrimSpace(h.search))
	var l []hubModel
	for _, x := range h.list {
		if q == "" || strings.Contains(strings.ToLower(x.ID), q) || strings.Contains(strings.ToLower(x.Author), q) {
			l = append(l, x)
		}
	}
	if h.sortCol == 0 {
		return l // hubList's order: the makers' repos first, then by downloads
	}
	less := map[int]func(a, b hubModel) bool{
		ucDown: func(a, b hubModel) bool { return a.Downloads > b.Downloads },
		ucSize: func(a, b hubModel) bool { return a.SizeGB > b.SizeGB },
		ucDate: func(a, b hubModel) bool { return a.Updated > b.Updated },
	}[h.sortCol]
	sort.SliceStable(l, func(i, j int) bool {
		if h.sortDir == 1 {
			return less(l[j], l[i])
		}
		return less(l[i], l[j])
	})
	return l
}

func (m *menu) curHub() (hubModel, bool) {
	v := m.view()
	if h := m.hub; h.cur < len(v) {
		return v[h.cur], true
	}
	return hubModel{}, false
}

// onHubMsg handles the answers of the background work.
func (m *menu) onHubMsg(msg tea.Msg) tea.Cmd {
	h := m.hub
	if h == nil {
		return nil
	}
	switch k := msg.(type) {
	case hubChangedMsg:
		h.checked = true
		if k.warn != "" {
			m.msg = k.warn
		}
		m.upd, m.updCur, m.updSel = nil, 0, map[int]bool{}
		for _, c := range k.changed {
			if !c.Unknown && c.Model.Recipe != "flm" { // the NPU model is not checked: a re-pull only when ticked
				m.updSel[len(m.upd)] = true
			}
			m.upd = append(m.upd, c)
		}
	case hubListMsg:
		if k.gen != h.gen {
			return nil
		}
		h.loading = ""
		if k.err != nil {
			m.msg = "Hugging Face: " + k.err.Error()
			return nil
		}
		h.lists[k.key] = k.list
		m.showList(k.key, k.list, k.pubs)
		return m.pubInfoCmd()
	case hubDetailMsg:
		if k.gen != h.gen {
			return nil
		}
		h.loading = ""
		if k.err != nil {
			m.msg = "Hugging Face: " + k.err.Error()
			return nil
		}
		h.detail, h.dcur, h.screen = k.d, 0, uDetail
		for i, b := range k.d.Builds {
			if b.Default {
				h.dcur = i
			}
		}
	case hubPubMsg:
		// the publisher's details arrived: the help panel shows them on the next draw
	}
	return nil
}

// curPublisher is the account the cursor is on (list, publishers or details screen).
func (m *menu) curPublisher() string {
	h := m.hub
	switch h.screen {
	case uList:
		if x, ok := m.curHub(); ok {
			return x.Author
		}
	case uPubs:
		if l := m.pubRows(); h.pcur < len(l) {
			return l[h.pcur].Name
		}
	case uDetail:
		if h.detail != nil {
			return h.detail.Model.Author
		}
	}
	return ""
}

// pubInfoCmd fetches the details of the publisher under the cursor when they are not known yet.
func (m *menu) pubInfoCmd() tea.Cmd {
	name := m.curPublisher()
	if name == "" || m.hub.kind == hubEngineKind { // engine models: the "publisher" is the engine, not a Hugging Face account
		return nil
	}
	pubCacheMu.Lock()
	_, ok := pubCache[name]
	pubCacheMu.Unlock()
	if ok {
		return nil
	}
	return func() tea.Msg {
		if _, err := publisherInfo(name); err != nil {
			pubCacheMu.Lock()
			pubCache[name] = nil
			pubCacheMu.Unlock()
		}
		return hubPubMsg{name}
	}
}

// pubRows are the lines of the publishers screen: the safe list (every publisher ever on it, ticked or not, then
// a blank line to add one), or the top publishers of a kind.
func (m *menu) pubRows() []hubPublisher {
	h := m.hub
	if !h.safe {
		for i := range h.pubs {
			h.pubs[i].Safe = safePublisher(m.e, h.pubs[i].Name)
		}
		return h.pubs
	}
	var l []hubPublisher
	for _, p := range m.e.O.TrustedPublishers {
		l = append(l, hubPublisher{Name: p, Safe: true})
	}
	for _, p := range m.e.O.OtherPublishers {
		l = append(l, hubPublisher{Name: p})
	}
	sort.SliceStable(l, func(i, j int) bool { return strings.ToLower(l[i].Name) < strings.ToLower(l[j].Name) })
	return append(l, hubPublisher{}) // the blank line
}

// setSafe ticks a publisher on the safe list or unticks it (it stays listed), and saves the config file.
func (m *menu) setSafe(name string, safe bool) {
	o := m.e.O
	drop := func(l []string) []string {
		var out []string
		for _, p := range l {
			if !strings.EqualFold(p, name) {
				out = append(out, p)
			}
		}
		return out
	}
	o.TrustedPublishers, o.OtherPublishers = drop(o.TrustedPublishers), drop(o.OtherPublishers)
	if safe {
		o.TrustedPublishers = append(o.TrustedPublishers, name)
		m.msg = name + " is on the safe list"
	} else {
		o.OtherPublishers = append(o.OtherPublishers, name)
		m.msg = name + " is off the safe list (still listed: tick it to put it back)"
	}
	config.SaveQuiet(o)
	for k := range m.hub.lists { // the lists loaded for the safe list changed
		if strings.Contains(k, "|safe:") {
			delete(m.hub.lists, k)
		}
	}
}

func (m *menu) keyHub(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	h := m.hub
	if h.loading != "" {
		if k.String() == "esc" {
			h.loading, h.gen = "", h.gen+1
		}
		return m, nil
	}
	m.msg = ""
	switch h.screen {
	case uHome:
		return m.keyHubHome(k)
	case uChanged:
		return m.keyUpdate(k)
	case uList:
		return m.keyHubList(k)
	case uPubs:
		return m.keyHubPubs(k)
	case uDetail:
		return m.keyHubDetail(k)
	}
	return m, nil
}

func (m *menu) keyHubHome(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	h := m.hub
	items := m.homeItems()
	switch k.String() {
	case "up", "k":
		if h.homeCur > 0 {
			h.homeCur--
		}
	case "down", "j":
		if h.homeCur < len(items)-1 {
			h.homeCur++
		}
	case "enter", " ":
		switch it := items[h.homeCur]; it {
		case "changed":
			if !h.checked {
				m.msg = "still checking the installed models ..."
				break
			}
			h.screen = uChanged
		case "safe":
			m.e.O.PublisherSafeList = !m.e.O.PublisherSafeList
			config.SaveQuiet(m.e.O)
			m.msg = map[bool]string{true: "safe list on: new models only from the ticked publishers", false: "safe list off: new models from every publisher"}[m.e.O.PublisherSafeList]
		case "pubs":
			h.safe, h.pcur, h.ptop, h.pubBack, h.screen = true, 0, 0, uHome, uPubs
			return m, m.pubInfoCmd()
		default:
			h.kind, h.pub, h.pubFrom, h.lBack, h.search, h.sortCol, h.col = it, "", "", uHome, "", 0, ucCheck
			return m, m.loadList(it, "", false)
		}
	case "esc", "q":
		m.closeHub()
	}
	return m, nil
}

// openDetail reads the model under the cursor (its builds and card) and shows the builds screen.
func (m *menu) openDetail() tea.Cmd {
	x, ok := m.curHub()
	if !ok {
		return nil
	}
	h := m.hub
	h.gen++
	gen, e, kind := h.gen, m.e, h.kind
	h.loading = "reading " + x.ID + " (its files and model card) ..."
	return func() tea.Msg {
		d, err := hubDetails(e, kind, x)
		return hubDetailMsg{gen: gen, d: d, err: err}
	}
}

func (m *menu) keyHubList(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	h := m.hub
	v := m.view()
	page := h.cur / hubPage
	pages := max((len(v)+hubPage-1)/hubPage, 1)
	switch k.String() {
	case "up", "k":
		if h.cur > 0 {
			h.cur--
		}
	case "down", "j":
		if h.cur < len(v)-1 {
			h.cur++
		}
	case "left":
		if h.col > 0 {
			h.col--
		}
	case "right", "l", "tab":
		if h.col < ucN-1 {
			h.col++
		}
	case ">", ".":
		if page+1 < pages {
			h.cur, h.top = (page+1)*hubPage, 0
		}
	case "<", ",":
		if page > 0 {
			h.cur, h.top = (page-1)*hubPage, 0
		}
	case "/":
		m.openInput("hubsearch", h.search)
		return m, nil
	case "enter", " ":
		switch h.col {
		case ucCheck, ucModel: // the builds and the model card
			return m, m.openDetail()
		case ucPub:
			if h.pub != "" { // back to the list it came from
				h.pub = ""
				l := h.lists[h.pubFrom]
				m.showList(h.pubFrom, l, false)
				return m, nil
			}
			if x, ok := m.curHub(); ok {
				h.pubFrom, h.pub = h.listKey, x.Author
				return m, m.loadList(h.kind, x.Author, false)
			}
		default:
			if h.sortCol != h.col {
				h.sortCol, h.sortDir = h.col, 0
			} else if h.sortDir == 0 {
				h.sortDir = 1
			} else {
				h.sortCol = 0
			}
			h.cur, h.top = 0, 0
			if h.sortCol == 0 {
				m.msg = "the default order: the makers' own repos first, then the most downloaded"
			} else {
				m.msg = "sorted " + sortOrders[h.sortCol][h.sortDir]
			}
		}
	case "p":
		h.safe, h.pubBack = false, uList
		return m, m.loadList(h.kind, "", true)
	case "esc", "q":
		switch {
		case h.search != "":
			h.search, h.cur, h.top = "", 0, 0
		case h.pub != "" && h.lBack == uPubs:
			h.pub, h.screen = "", uPubs
		case h.pub != "" && h.pubFrom != "":
			h.pub = ""
			m.showList(h.pubFrom, h.lists[h.pubFrom], false)
		default:
			h.screen = uHome
		}
		return m, nil
	}
	return m, m.pubInfoCmd()
}

func (m *menu) keyHubPubs(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	h := m.hub
	l := m.pubRows()
	blank := h.safe && h.pcur == len(l)-1
	switch k.String() {
	case "up", "k":
		if h.pcur > 0 {
			h.pcur--
		}
	case "down", "j":
		if h.pcur < len(l)-1 {
			h.pcur++
		}
	case " ", "x":
		if blank {
			m.openInput("publisher", "")
			return m, nil
		}
		if h.pcur < len(l) {
			m.setSafe(l[h.pcur].Name, !l[h.pcur].Safe)
		}
	case "enter":
		switch {
		case blank:
			m.openInput("publisher", "")
			return m, nil
		case h.safe && h.pcur < len(l):
			m.setSafe(l[h.pcur].Name, !l[h.pcur].Safe)
		case h.pcur < len(l):
			h.pub, h.lBack, h.pubFrom = l[h.pcur].Name, uPubs, ""
			return m, m.loadList(h.kind, l[h.pcur].Name, false)
		}
	case "t":
		if !h.safe { // the publishers of another kind
			for i, x := range hubKinds {
				if x.key == h.kind {
					h.kind = hubKinds[(i+1)%len(hubKinds)].key
					break
				}
			}
			return m, m.loadList(h.kind, "", true)
		}
	case "esc", "q":
		h.screen = h.pubBack
		return m, nil
	}
	return m, m.pubInfoCmd()
}

func (m *menu) keyHubDetail(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	h := m.hub
	d := h.detail
	switch k.String() {
	case "up", "k":
		if h.dcur > 0 {
			h.dcur--
		}
	case "down", "j":
		if h.dcur < len(d.Builds)-1 {
			h.dcur++
		}
	case "enter", " ", "x":
		if h.dcur < len(d.Builds) {
			b := d.Builds[h.dcur]
			if id := m.addedID(d.Model.ID, b.Name); id != "" {
				m.toggleRemove(id)
			} else if k := buildKey(d.Model.ID, b.Name); h.chosen[k].d != nil {
				delete(h.chosen, k)
				m.msg = b.Name + " unticked"
			} else {
				h.chosen[k] = chosenBuild{d: d, b: b, kind: h.kind}
				m.msg = b.Name + " ticked: added to the models menu (not installed) when you leave the Update menu"
			}
		}
	case "s":
		m.setSafe(d.Model.Author, !safePublisher(m.e, d.Model.Author))
	case "esc", "q":
		h.screen = uList
	}
	return m, nil
}

// addBuild adds a build of a model to the models menu (not installed) and to the config file.
func (m *menu) addBuild(kind string, d *hubDetail, b hubBuild) (string, bool) {
	taken := map[string]bool{}
	for _, r := range m.rows {
		taken[r.ID] = true
	}
	nm, err := hubAdd(m.e, kind, d, b, taken)
	if err != nil {
		m.msg = err.Error()
		return "", false
	}
	e := m.e
	e.O.ModelCatalog = append(e.O.ModelCatalog, nm)
	config.SaveQuiet(e.O)
	config.LoadCatalog(e.O)
	for _, c := range e.O.Catalog {
		if c.ID == nm.ID {
			m.rows = append(m.rows, c)
			m.orig[c.ID] = c
			m.fold["t:"+typeOf(c)] = false
			m.fold[famKey(typeOf(c), famOf(c))] = false
		}
	}
	m.rebuild()
	return nm.ID, true
}

// ---- the keys of each screen (footer and h) ------------------------------------------------------------------

func (m *menu) hubKeys() (string, []keyHint) {
	h := m.hub
	if h == nil || h.loading != "" {
		return "Update", []keyHint{{"Esc", "cancel", "stop reading Hugging Face"}}
	}
	switch h.screen {
	case uHome:
		return "Update menu", []keyHint{{"↑↓", "choose", "move between the entries"},
			{"Enter", "open", "open the entry; on Safe list: switch it on or off"},
			{"Esc", "back", "back to the models; the builds you ticked are added there (not installed)"}}
	case uChanged:
		return "Update installed models", []keyHint{{"↑↓", "move", "move between the models"}, {"space", "tick", "tick or untick a model"},
			{"Enter", "update", "download the changed files of the ticked models now"}, {"Esc", "back", "back to the Update menu"}}
	case uList:
		return "Model list", []keyHint{{"↑↓", "move", "move between the models"},
			{"←→ Tab", "field", "move between the fields: the checkbox, MODEL, PUBLISHER, DOWNLOADS, SIZE, UPDATED"},
			{"Enter", "act", "on the checkbox or MODEL: the model's details and builds (tick one there); on DOWNLOADS, SIZE, UPDATED: sort one way, the other way, back to the default; on PUBLISHER: only that publisher's models, Enter again goes back"},
			{"< >", "page", fmt.Sprintf("previous / next page (%d models per page)", hubPage)},
			{"/", "search", "show only the models whose name or publisher has the text"},
			{"p", "publishers", "the top publishers of this kind"},
			{"Esc", "back", "clear the search, leave the publisher's list, or go back to the Update menu"}}
	case uPubs:
		if h.safe {
			return "Safe list", []keyHint{{"↑↓", "move", "move between the publishers"},
				{"space/Enter", "tick", "tick (on the safe list) or untick (kept in the list); on the empty line: type a new publisher"},
				{"Esc", "back", "back to the Update menu"}}
		}
		return "Top publishers", []keyHint{{"↑↓", "move", "move between the publishers"}, {"space", "safe list", "put the publisher on the safe list or take it off"},
			{"Enter", "models", "all their models of this kind"}, {"t", "next kind", "the publishers of the next kind"}, {"Esc", "back", "back to the list"}}
	case uDetail:
		return "Builds", []keyHint{{"↑↓", "choose", "move between the builds that fit"},
			{"Enter", "tick", "tick the build or untick it (several builds of a model can be ticked); ticked builds are added to the models menu when you leave the Update menu"},
			{"s", "safe list", "put the publisher on the safe list or take it off"}, {"Esc", "back", "back to the list"}}
	}
	return "Update", nil
}

// ---- drawing ---------------------------------------------------------------------------------------------------

func short1(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.0fk", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

func (m *menu) hubTitle() string {
	h := m.hub
	switch {
	case h == nil:
		return "Update"
	case h.loading != "":
		return "Update · loading"
	}
	switch h.screen {
	case uChanged:
		return "Update · installed models with changed files"
	case uList:
		t := "Update · " + hubKindLabel(h.kind)
		if h.pub != "" {
			t += " by " + h.pub
		} else if m.e.O.PublisherSafeList {
			t += " · safe list"
		}
		if h.search != "" {
			t += fmt.Sprintf(" · search %q", h.search)
		}
		if h.sortCol != 0 {
			t += " · " + sortOrders[h.sortCol][h.sortDir]
		}
		v := m.view()
		pages := max((len(v)+hubPage-1)/hubPage, 1)
		return fmt.Sprintf("%s · page %d of %d (%d models)", t, h.cur/hubPage+1, pages, len(v))
	case uPubs:
		if h.safe {
			return "Update · the publisher safe list"
		}
		return "Update · top publishers of " + hubKindLabel(h.kind)
	case uDetail:
		return "Update · " + h.detail.Model.ID
	}
	return "Update"
}

// window cuts lines to h rows around the cursor (top is kept between calls).
func window(lines []string, cur int, top *int, h int) []string {
	if h < 1 {
		return nil
	}
	if cur < *top {
		*top = cur
	}
	if cur >= *top+h {
		*top = cur - h + 1
	}
	*top = max(min(*top, len(lines)-h), 0)
	end := min(*top+h, len(lines))
	return lines[*top:end]
}

func sel(on bool, t string) string {
	if on {
		return stKey.Render("  ▶ ") + stFocus.Render(ansi.Strip(t))
	}
	return "    " + t
}

func (m *menu) hubLines(w, hgt int) []string {
	h := m.hub
	if h == nil {
		return nil
	}
	if h.loading != "" {
		return []string{"", "  " + stWarn.Render(h.loading)}
	}
	switch h.screen {
	case uHome:
		return m.homeLines()
	case uChanged:
		return m.updateLines()
	case uList:
		return m.listHubLines(w, hgt)
	case uPubs:
		return m.pubLines(hgt)
	case uDetail:
		return m.detailLines(w, hgt)
	}
	return nil
}

func (m *menu) homeLines() []string {
	h := m.hub
	l := []string{""}
	for i, it := range m.homeItems() {
		var t string
		switch it {
		case "changed":
			t = "Update installed models"
			switch {
			case !h.checked:
				t += stDim.Render("   checking ...")
			case len(m.upd) == 0:
				t += stDim.Render("   no changed files")
			default:
				n := 0
				for _, c := range m.upd {
					if !c.Unknown && c.Model.Recipe != "flm" {
						n++
					}
				}
				t += stVal.Render(fmt.Sprintf("   %d with newer files", n))
			}
			l = append(l, sel(i == h.homeCur, t), "", "  "+stHead.Render("New models from Hugging Face")+stDim.Render("  (that fit this machine)"))
			continue
		case "safe":
			l = append(l, "", "  "+stHead.Render("Publishers"))
			t = "Safe list: " + map[bool]string{true: stOK.Render("on") + stDim.Render("  (new models only from the ticked publishers)"), false: stWarn.Render("off") + stDim.Render("  (new models from every publisher)")}[m.e.O.PublisherSafeList]
		case "pubs":
			t = fmt.Sprintf("The publishers on the safe list (%d ticked): %s", len(m.e.O.TrustedPublishers), stDim.Render(sys.OrStr(strings.Join(m.e.O.TrustedPublishers, ", "), "none")))
		default:
			if it == hubEngineKind {
				l = append(l, "", "  "+stHead.Render("New models from Lemonade's registry")+stDim.Render("  (for the installed engines, that fit the iGPU)"))
			}
			t = hubKindLabel(it)
			if it == "vllm" && !m.e.O.VLLM {
				t += stDim.Render("   (vLLM is off in setup: they can be added, not installed)")
			}
		}
		l = append(l, sel(i == h.homeCur, t))
	}
	if n := len(h.chosen); n > 0 {
		l = append(l, "", "  "+stOK.Render(fmt.Sprintf("%d build(s) ticked: added to the models menu when you leave (Esc)", n)))
	}
	return l
}

func (m *menu) listHubLines(w, hgt int) []string {
	h := m.hub
	v := m.view()
	if len(v) == 0 {
		msg := "  No model of this kind fits this machine"
		switch {
		case h.search != "":
			msg = "  No model matches the search (Esc clears it)"
		case h.kind == hubEngineKind:
			msg = "  No Lemonade engine model fits this machine (install engines in sudo llm-provision setup, Optional; they run on the iGPU)"
		case h.pub == "" && m.e.O.PublisherSafeList:
			msg += " from the ticked publishers of the safe list (switch the safe list off, or tick publishers)"
		}
		return []string{"", msg + "."}
	}
	h.cur = min(h.cur, len(v)-1)
	page := h.cur / hubPage
	from, to := page*hubPage, min(len(v), (page+1)*hubPage)
	mw := max(w-62, 20)
	widths := [ucN]int{3, mw, 16, 9, 7, 10}
	head := "      "
	for c := 0; c < ucN; c++ {
		t := ucNames[c]
		if h.sortCol == c && c != 0 {
			t += map[int]string{0: "▼", 1: "▲"}[h.sortDir]
		}
		cell := fmt.Sprintf("%-*s", widths[c], t)
		if c >= ucDown {
			cell = fmt.Sprintf("%*s", widths[c], t)
		}
		if c == h.col {
			cell = stWarn.Bold(true).Underline(true).Render(cell)
		} else {
			cell = stHead.Render(cell)
		}
		head += cell + " "
	}
	var rows []string
	for i := from; i < to; i++ {
		x := v[i]
		base := stText
		ticked := len(m.ticked(x.ID)) > 0
		switch {
		case ticked:
			base = stOK
		case isAbl(config.Model{ID: x.ID}):
			_, base = refusalMark(config.Model{ID: x.ID})
		}
		check := "[ ]"
		if ticked {
			check = "[x]"
		} else if a := m.added(x.ID); len(a) > 0 {
			check = "[+]"
			for _, id := range a {
				if h.remove[id] {
					check = "[-]"
				}
			}
		}
		mark := " "
		if x.Official {
			mark = "★"
		}
		if safePublisher(m.e, x.Author) {
			mark += "✓"
		} else {
			mark += " "
		}
		size := "?"
		if x.SizeGB >= 0.05 { // below that the repo's parameter count is wrong or missing
			size = fmt.Sprintf("%.0f GB", x.SizeGB)
			if x.SizeGB < 1 {
				size = fmt.Sprintf("%.1f GB", x.SizeGB)
			}
			if h.kind == "gguf" { // estimated from the parameter count
				size = "~" + size
			}
		}
		downloads := short1(x.Downloads)
		if h.kind == hubEngineKind { // Lemonade's registry has no download counts
			downloads = "-"
		}
		cells := [ucN]string{check, mark + " " + fitW(x.ID, mw-3), fitW(x.Author, 16), downloads, size, x.Updated}
		var b strings.Builder
		for c := 0; c < ucN; c++ {
			t := fmt.Sprintf("%-*s", widths[c], cells[c])
			if c >= ucDown {
				t = fmt.Sprintf("%*s", widths[c], cells[c])
			}
			if i == h.cur && c == h.col {
				b.WriteString(stFocus.Render(ansi.Strip(t)) + " ")
			} else {
				b.WriteString(base.Render(t) + " ")
			}
		}
		pre := "      "
		if i == h.cur {
			pre = stKey.Render("  ▶   ")
		}
		rows = append(rows, pre+b.String())
	}
	body := window(rows, h.cur-from, &h.top, hgt-3)
	return append(append([]string{head}, body...), "", stDim.Render("  ★ made by the model's maker   ✓ on the safe list   [x] ticked (added when you leave the Update menu)   [+] has a build in the models menu   [-] marked for removal"))
}

func (m *menu) pubLines(hgt int) []string {
	h := m.hub
	rows := m.pubRows()
	var l []string
	for i, p := range rows {
		var t string
		switch {
		case h.safe && p.Name == "":
			t = stDim.Render("[ ] ") + stDim.Render("+ add a publisher: press Enter and type its Hugging Face name")
		case h.safe:
			t = check(p.Safe) + " " + p.Name
		default:
			t = fmt.Sprintf("%s %-30s %8d %12s", check(p.Safe), fitW(p.Name, 30), p.Models, short1(p.Downloads))
		}
		l = append(l, sel(i == h.pcur, t))
	}
	head := stHead.Render("      SAFE  PUBLISHER")
	if !h.safe {
		head = stHead.Render(fmt.Sprintf("      %-4s %-30s %8s %12s", "SAFE", "PUBLISHER", "MODELS", "DOWNLOADS"))
	}
	return append([]string{head}, window(l, h.pcur, &h.ptop, hgt-2)...)
}

func (m *menu) detailLines(w, hgt int) []string {
	h := m.hub
	d := h.detail
	x := d.Model
	l := []string{"", "  " + stHead.Render(x.ID)}
	who := "by " + x.Author
	if x.Official {
		who += stOK.Render("  ★ made by the model's maker")
	}
	if safePublisher(m.e, x.Author) {
		who += stVal.Render("  ✓ safe list")
	}
	l = append(l, "  "+who, "")
	if len(d.Builds) == 0 {
		if len(d.TooBig) == 0 {
			l = append(l, "  "+stWarn.Render("No builds found: none of this repo's files is a model file the tool can tell the builds of."))
		} else {
			l = append(l, "  "+stWarn.Render("No build of this model fits this machine."))
		}
	} else {
		l = append(l, "  "+stHead.Render("Builds that fit this machine")+stDim.Render("  (Enter ticks or unticks; ticked builds are added to the models menu when you leave the Update menu)"))
		for i, b := range d.Builds {
			box := check(h.chosen[buildKey(x.ID, b.Name)].d != nil)
			id := m.addedID(x.ID, b.Name)
			if id != "" {
				box = stVal.Render("[+]")
				if h.remove[id] {
					box = stBad.Render("[-]")
				}
			}
			t := fmt.Sprintf("%s %-40s %8.1f GB", box, fitW(b.Name, 40), b.SizeGB)
			switch {
			case id != "" && h.remove[id]:
				t += stBad.Render("   " + id + ": removed from the models menu when you leave")
			case id != "":
				t += stDim.Render("   in the models menu as " + id + " (Enter removes it from there)")
			}
			if b.Default {
				t += stDim.Render("   the tool's usual pick")
			}
			l = append(l, sel(i == h.dcur, t))
		}
	}
	if len(d.TooBig) > 0 {
		var n []string
		for _, b := range d.TooBig {
			n = append(n, fmt.Sprintf("%s %.0f GB", b.Name, b.SizeGB))
		}
		for _, s := range wrap("Too big here: "+strings.Join(n, ", "), max(w-6, 20)) {
			l = append(l, "  "+stDim.Render(s))
		}
	}
	if d.Summary != "" {
		l = append(l, "", "  "+stHead.Render("From the model card"))
		for _, s := range wrap(d.Summary, max(w-6, 20)) {
			l = append(l, "  "+stText.Render(s))
		}
	}
	if len(l) > hgt {
		l = append(l[:hgt-1], stDim.Render("  … the rest of the card is on Hugging Face"))
	}
	return l
}

// ---- help --------------------------------------------------------------------------------------------------

func (m *menu) hubHelp() (string, string) {
	h := m.hub
	if h == nil || h.loading != "" {
		return "Help: UPDATE", "Hugging Face is being read. Esc cancels."
	}
	switch h.screen {
	case uHome:
		switch it := m.homeItems()[h.homeCur]; it {
		case "changed":
			return "Help: UPDATE INSTALLED", "The installed models with newer files: files changed on Hugging Face since they were downloaded, and, for the models Lemonade downloaded (speech, vLLM), a newer version in Lemonade's registry. Lemonade does not check the NPU model: it is listed unticked, so it can be pulled again (the whole model). Enter shows them (ticked); Enter there downloads the newer files of the ticked ones (a file is replaced only when its new copy is complete) and registers the models again. Apply never does this."
		case "safe":
			return "Help: SAFE LIST", "On: new models are listed only from the ticked publishers of the safe list. Off: from every publisher on Hugging Face. Enter switches it; it is saved in the config file (publisher_safe_list)."
		case "pubs":
			return "Help: SAFE LIST", "Every publisher on the safe list, ticked or not: space or Enter ticks or unticks one (an unticked publisher stays in the list, so it can be ticked again). The empty line at the bottom adds one: press Enter and type the publisher's Hugging Face account name, the part before the / in a model's name (for example bartowski in bartowski/Qwen_Qwen4-35B-A3B-GGUF). Saved in the config file (trusted_publishers, other_publishers)."
		default:
			for _, k := range hubKinds {
				if k.key == it {
					return "Help: " + strings.ToUpper(k.label), k.help + fmt.Sprintf("\n\nEnter lists the most downloaded ones that fit this machine, %d per page, up to %d; the repos of the model's maker (★) come first. In the list, ←→ move between the fields and Enter on a field sorts or filters by it; Enter on the checkbox shows the builds.", hubPage, hubMax)
				}
			}
		}
	case uChanged:
		return "Help: UPDATE", m.helpUpdateItem()
	case uList:
		x, ok := m.curHub()
		if !ok {
			return "Help: UPDATE", ""
		}
		fields := map[int]string{
			ucCheck: "The checkbox: Enter shows the builds of the model that fit this machine; tick one there. Ticked models are added to the models menu (not installed) when you leave the Update menu.",
			ucModel: "MODEL: Enter shows the model's details and the builds that fit this machine (the same screen as the checkbox); tick one there.",
			ucPub:   "PUBLISHER: Enter shows only this publisher's models; Enter again goes back.",
			ucDown:  "DOWNLOADS (last month): Enter sorts most downloaded first, then least first, then the default order.",
			ucSize:  "SIZE: Enter sorts largest first, then smallest first, then the default order.",
			ucDate:  "UPDATED: Enter sorts newest first, then oldest first, then the default order.",
		}
		s := fields[h.col] + "\n\n" + m.hubModelHelp(x)
		if t := m.ticked(x.ID); len(t) > 0 {
			s += "\n" + stOK.Render("Ticked builds: "+strings.Join(t, ", ")) + "\n"
		}
		return "Help: " + sys.OrStr(ucNames[h.col], "CHECKBOX"), s + "\n" + m.pubHelp(x.Author)
	case uPubs:
		l := m.pubRows()
		if h.pcur >= len(l) {
			return "Help: PUBLISHERS", ""
		}
		p := l[h.pcur]
		if h.safe && p.Name == "" {
			_, t := m.hubHelpPubs()
			return "Help: ADD A PUBLISHER", t
		}
		s := ""
		if !h.safe {
			s = fmt.Sprintf("In this list: %d %s that fit this machine, %s downloads", p.Models, hubKindLabel(h.kind), short1(p.Downloads))
			if p.Official > 0 {
				s += fmt.Sprintf(", %d made by the publisher itself", p.Official)
			}
			s += ".\n\n" + stKey.Render("Enter") + " lists all their models of this kind; " + stKey.Render("space") + " puts them on the safe list or takes them off.\n\n"
		}
		return "Help: PUBLISHER", s + m.pubHelp(p.Name)
	case uDetail:
		return "Help: MODEL", m.hubModelHelp(h.detail.Model) + m.detailHelp() + "\n\n" + m.pubHelp(h.detail.Model.Author)
	}
	return "Help: UPDATE", ""
}

func (m *menu) hubHelpPubs() (string, string) {
	return "Help: ADD A PUBLISHER", "Press Enter and type a publisher's Hugging Face account name: the part before the / in a model's name (for example bartowski in bartowski/Qwen_Qwen4-35B-A3B-GGUF, or unsloth in unsloth/Qwen4-35B-A3B-GGUF). It is added ticked; a new empty line appears for the next one."
}

func (m *menu) hubModelHelp(x hubModel) string {
	var b strings.Builder
	b.WriteString(hdr(x.ID) + "\n")
	if m.hub.kind == hubEngineKind { // Lemonade's registry: no Hugging Face numbers
		eng, _ := config.EngineOfRecipe(x.Recipe)
		fmt.Fprintf(&b, "Engine: %s (Lemonade downloads and runs it, on the iGPU)\nDownloads: %s\n", stVal.Render(eng.Label), stVal.Render(x.Checkpoint))
		if x.SizeGB > 0 {
			fmt.Fprintf(&b, "Size: %s, needs about %s\n", stVal.Render(fmt.Sprintf("%.1f GB", x.SizeGB)), stVal.Render(fmt.Sprintf("%d GiB", ramOf(x.SizeGB))))
		}
		if x.Ctx > 0 {
			fmt.Fprintf(&b, "Context: %s\n", stVal.Render(ctxStr(x.Ctx)))
		}
		if len(x.Labels) > 0 {
			fmt.Fprintf(&b, "Lemonade's labels: %s\n", stVal.Render(strings.Join(x.Labels, ", ")))
		}
		b.WriteString(stDim.Render("Enter shows its card; Enter there ticks it. A ticked model becomes a lemonade-* entry in the models menu (not installed); apply lets Lemonade download it.") + "\n")
		return b.String()
	}
	fmt.Fprintf(&b, "Publisher: %s", stVal.Render(x.Author))
	if x.Official {
		b.WriteString(stOK.Render("  ★ made by the model's maker"))
	}
	if safePublisher(m.e, x.Author) {
		b.WriteString(stVal.Render("  ✓ safe list"))
	}
	fmt.Fprintf(&b, "\nDownloads: %s (last month)   Likes: %s\nPublished: %s   Updated: %s\n", stVal.Render(short1(x.Downloads)), stVal.Render(short1(x.Likes)), stVal.Render(sys.OrStr(x.Created, "?")), stVal.Render(x.Updated))
	if x.Pipeline != "" {
		fmt.Fprintf(&b, "Task: %s\n", stVal.Render(x.Pipeline))
	}
	if x.License != "" {
		fmt.Fprintf(&b, "Licence: %s\n", stVal.Render(x.License))
	}
	if x.Params > 0 {
		fmt.Fprintf(&b, "Parameters: %s\n", stVal.Render(fmt.Sprintf("%.1f B", x.Params/1e9)))
	}
	if x.Arch != "" {
		fmt.Fprintf(&b, "Architecture: %s", stVal.Render(x.Arch))
		if x.Ctx > 0 {
			fmt.Fprintf(&b, "   native context %s", stVal.Render(ctxStr(x.Ctx)))
		}
		b.WriteString("\n")
	}
	if len(x.Base) > 0 {
		fmt.Fprintf(&b, "Built from: %s\n", stVal.Render(strings.Join(x.Base, ", ")))
	}
	if x.SizeGB > 0 && m.hub.kind == "gguf" {
		b.WriteString(stDim.Render(fmt.Sprintf("About %.0f GB for a 4-bit build (estimated from the parameter count); the builds screen lists the real sizes.", x.SizeGB)) + "\n")
	}
	if t := refusalText(config.Model{ID: x.ID}); t != "" {
		b.WriteString(t + "\n")
	}
	return b.String()
}

func (m *menu) detailHelp() string {
	h := m.hub
	d := h.detail
	var b strings.Builder
	if t := m.ticked(d.Model.ID); len(t) > 0 {
		b.WriteString("\n" + stOK.Render("Ticked builds: "+strings.Join(t, ", ")) + " (added to the models menu when you leave the Update menu)\n")
	} else {
		b.WriteString("\n" + stDim.Render("No build ticked.") + "\n")
	}
	if h.dcur < len(d.Builds) {
		x := d.Builds[h.dcur]
		fmt.Fprintf(&b, "\n%s %s: %.1f GB. Enter ticks it or unticks it; several builds of a model can be ticked.", hdr("Build"), stVal.Render(x.Name), x.SizeGB)
		switch h.kind {
		case "gguf":
			b.WriteString(" The tool downloads it when you install it in the models menu.")
		default:
			b.WriteString(" Lemonade downloads it when you install it in the models menu.")
		}
		if id := m.addedID(d.Model.ID, x.Name); id != "" {
			fmt.Fprintf(&b, "\n\nIt is in the models menu as %s. Enter marks it [-] to remove it from there (and from the config file) when you leave the Update menu", stVal.Render(id))
			if why := m.whyKeep(id); why != "" {
				b.WriteString(", but not now: " + why)
			}
			b.WriteString(".")
		}
	}
	return b.String()
}

func (m *menu) pubHelp(name string) string {
	if m.hub != nil && m.hub.kind == hubEngineKind {
		return ""
	}
	pubCacheMu.Lock()
	p, ok := pubCache[name]
	pubCacheMu.Unlock()
	var b strings.Builder
	b.WriteString(hdr("Publisher "+name) + "\n")
	switch {
	case !ok:
		b.WriteString(stDim.Render("reading its Hugging Face page ...") + "\n")
	case p == nil:
		b.WriteString(stDim.Render("Hugging Face has no details for this account.") + "\n")
	default:
		if p.FullName != "" && p.FullName != name {
			b.WriteString(p.FullName + "\n")
		}
		if p.Details != "" {
			b.WriteString(p.Details + "\n")
		}
		kind := "user"
		if p.Org {
			kind = "organisation"
		}
		fmt.Fprintf(&b, "%s, %s models on Hugging Face, %s followers", kind, short1(p.Models), short1(p.Followers))
		if p.Verified {
			b.WriteString(stOK.Render(", verified by Hugging Face"))
		}
		b.WriteString("\n")
	}
	if safePublisher(m.e, name) {
		b.WriteString(stVal.Render("Ticked on the safe list."))
	} else {
		b.WriteString(stDim.Render("Not ticked on the safe list."))
	}
	return b.String()
}
