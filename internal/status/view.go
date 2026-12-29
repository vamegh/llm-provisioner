package status

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// ---- colours: the palette of the models menu (internal/services/models/menu.go), so it looks like the same tool --

var (
	cGreen  = lipgloss.Color("113")
	cYellow = lipgloss.Color("221")
	cRed    = lipgloss.Color("203")
	cCyan   = lipgloss.Color("81")
	cBlue   = lipgloss.Color("75")
	cTeal   = lipgloss.Color("73")
	cMag    = lipgloss.Color("177")
	cGrey   = lipgloss.Color("244")
	cBorder = lipgloss.Color("240")
	cText   = lipgloss.Color("252")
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
	stAbl    = fg(cMag)
	stKey    = fg(cYellow).Bold(true)
	stBusy   = fg(cYellow).Bold(true)
)

// staleLog: log lines older than this are dimmed, so an old error does not look like a current one.
const staleLog = 2 * time.Minute

// logShown is the number of journal lines in the Log panel.
const logShown = 14

// maxFrameW: wider terminals get a frame of this width (longer lines read badly).
const maxFrameW = 160

// restartWindow: lemond that started less than this ago and does not answer yet is still starting up.
const restartWindow = 60

// viewState is what the keys change.
type viewState struct {
	scroll int
	paused bool
	focus  string // the one model whose panels are shown; "" = all
}

// frame is one drawn screen: the text and the body size, for scrolling.
type frame struct {
	text    string
	bodyLen int // lines of the scrolling body
	bodyH   int // lines of the body that fit
}

// render draws one screen of width w and height h: the header (and the Models panel when it fits) pinned at the
// top, the key hints at the bottom, the panels between them scrolled to st.scroll. No line is wider than w.
func render(s *snapshot, hs *history, w, h int, st viewState) frame {
	if w < 20 || h < 6 {
		return frame{text: ansi.Truncate("Terminal too small (q quits)", max(w, 1), "")}
	}
	W := min(w, maxFrameW)
	var head, body []string
	head = append(head, headerLine(s, W), stBorder.Render(hl(W)))
	if s == nil {
		head = append(head, stDim.Render(" reading the first values ..."))
	} else {
		if s.Eval != "" {
			head = append(head, fitW(" "+stWarn.Render("eval / perplexity / bench running: ")+stText.Render(s.Eval), W))
		}
		focus := st.focus
		if focusIndex(s, focus) < 0 {
			focus = ""
		}
		models := panel(modelsTitle(s, focus), cBlue, modelLines(s, hs, W-4), W)
		if len(head)+len(models)+2+6 <= h { // pinned, as in llamacpp-top, while 6 body lines are left
			head = append(head, models...)
		} else {
			body = append(body, models...)
		}
		for _, m := range s.Models {
			if !m.Llama || (focus != "" && m.Name != focus) {
				continue
			}
			body = append(body, panel("Slots - "+m.Name, cBlue, slotLines(m, W-4), W)...)
			if m.Slots == nil && m.Metrics == nil {
				continue
			}
			body = append(body, panel("Throughput - "+m.Name, cGreen, throughputLines(m, hs, W-4), W)...)
			body = append(body, panel("Speculative decoding - "+m.Name, cTeal, specLines(m, s.Catalog, hs), W)...)
		}
		body = append(body, panel("Hardware", cYellow, hardwareLines(s, hs, W-4), W)...)
		body = append(body, panel("Hints", cYellow, hintLines(hints(s, hs)), W)...)
		body = append(body, panel(fmt.Sprintf("Log (journalctl -u lemond, last %d)", logShown), cGrey, logLines(s), W)...)
	}

	bodyH := max(h-len(head)-2, 1)
	scroll := min(max(st.scroll, 0), max(len(body)-bodyH, 0))
	shown := body[scroll:min(len(body), scroll+bodyH)]
	out := append(head, shown...)
	for i := len(shown); i < bodyH; i++ {
		out = append(out, "")
	}
	out = append(out, stBorder.Render(hl(W)), footer(st.paused, scroll, len(shown), len(body), bodyH, W))
	for i, l := range out { // never wider than the terminal: an over-wide line wraps and pushes the frame down
		if lipgloss.Width(l) > w {
			out[i] = ansi.Truncate(l, w, "")
		}
	}
	return frame{text: strings.Join(out, "\n"), bodyLen: len(body), bodyH: bodyH}
}

func footer(paused bool, scroll, shown, bodyLen, bodyH, W int) string {
	k := stKey.Render
	sep := stDim.Render(" · ")
	state := stDim.Render("refresh " + refreshStr())
	if paused {
		state = stWarn.Render("PAUSED")
	}
	pos, short := "", ""
	if bodyLen > bodyH {
		pos = stDim.Render(fmt.Sprintf("lines %d-%d of %d", scroll+1, scroll+shown, bodyLen)) + sep
		short = stDim.Render(fmt.Sprintf("%d-%d/%d", scroll+1, scroll+shown, bodyLen)) + " "
	}
	// the widest key hints that fit, then the position in the body and the refresh
	for _, c := range []struct{ keys, right string }{
		{" " + strings.Join([]string{k("↑↓") + " scroll", k("space/b") + " page", k("g/G") + " top/bottom", k("p") + " pause",
			k("r") + " reset", k("m") + " focus", k("esc") + " all", k("q") + " quit"}, sep), pos + state},
		{" " + strings.Join([]string{k("↑↓ space/b g/G") + " scroll", k("p") + " pause", k("r") + " reset", k("m") + " focus",
			k("esc") + " all", k("q") + " quit"}, sep), pos + state},
		{" " + strings.Join([]string{k("↑↓ space/b g/G") + " scroll", k("p") + " pause", k("r") + " reset", k("m") + " focus",
			k("esc") + " all", k("q") + " quit"}, sep), short + state},
	} {
		if lipgloss.Width(c.keys)+lipgloss.Width(c.right)+3 <= W {
			return spread(c.keys, c.right+" ", W)
		}
	}
	keys := " " + k("↑↓ spc b g G") + " " + k("p") + " " + k("r") + " " + k("m") + " " + k("q") // narrow
	return spread(keys, short+state+" ", W)
}

func refreshStr() string { return fmt.Sprintf("%.0f s", refresh.Seconds()) }

func headerLine(s *snapshot, W int) string {
	left := " " + stTitle.Render("llm-provision") + " " + stHead.Render("status")
	if s == nil {
		return left
	}
	sep := stDim.Render(" · ")
	parts := func(age bool) string {
		p := []string{stHead.Render(s.Host)}
		if s.Uptime.ok {
			p = append(p, "up "+stVal.Render(upStr(s.Uptime.v)))
		}
		if s.Version != "" {
			p = append(p, "Lemonade "+stVal.Render(s.Version))
		} else {
			p = append(p, "Lemonade "+stBad.Render("n/a"))
		}
		for _, u := range s.Units {
			st := stOK
			if u[1] != "active" {
				st = stBad
			}
			txt := u[0] + " " + st.Render(u[1])
			if age && u[0] == "lemond" && u[1] == "active" && s.LemondAge.ok {
				txt += stDim.Render(" (up " + durStr(s.LemondAge.v) + ")")
			}
			p = append(p, txt)
		}
		return strings.Join(append(p, stDim.Render(s.At.Format("15:04:05"))), sep) + " "
	}
	// with the title and lemond's age, else without the title, else without the age
	for _, c := range []struct {
		title, age bool
	}{{true, true}, {true, false}, {false, true}, {false, false}} {
		r := parts(c.age)
		if c.title && lipgloss.Width(left)+lipgloss.Width(r)+2 <= W {
			return spread(left, r, W)
		}
		if !c.title && lipgloss.Width(r)+1 <= W {
			return " " + r
		}
	}
	return fitW(" "+parts(false), W)
}

// focusIndex is the index of the model named focus in s.Models (-1 = not loaded, or no focus).
func focusIndex(s *snapshot, focus string) int {
	if s == nil || focus == "" {
		return -1
	}
	for i, m := range s.Models {
		if m.Name == focus && m.Llama {
			return i
		}
	}
	return -1
}

// nextFocus is the focus after pressing m: the next llama.cpp model after cur, wrapping to the first.
func nextFocus(s *snapshot, cur string) string {
	if s == nil {
		return ""
	}
	var names []string
	for _, m := range s.Models {
		if m.Llama {
			names = append(names, m.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	for i, n := range names {
		if n == cur {
			return names[(i+1)%len(names)]
		}
	}
	return names[0]
}

// ---- panels ---------------------------------------------------------------------------------------------------

// panel is a titled box W columns wide: "┌─ Title ───┐", the lines (cut or padded to W-4), "└───┘".
func panel(title string, col lipgloss.Color, lines []string, W int) []string {
	b := fg(col).Render
	inner := W - 2
	t := " " + title + " "
	if lipgloss.Width(t) > inner-2 {
		t = ansi.Truncate(t, max(inner-3, 0), "…") + " "
	}
	out := []string{b("┌─") + fg(col).Bold(true).Render(t) + b(hl(inner-1-lipgloss.Width(t))+"┐")}
	for _, l := range lines {
		out = append(out, b("│")+" "+fitW(l, inner-2)+" "+b("│"))
	}
	return append(out, b("└"+hl(inner)+"┘"))
}

// ---- drawing helpers (as in the models menu) ------------------------------------------------------------------

// fitW pads or cuts s (which may hold colour codes) to exactly n columns.
func fitW(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if lipgloss.Width(s) > n {
		s = ansi.Truncate(s, n, "…")
	}
	return s + strings.Repeat(" ", n-lipgloss.Width(s))
}

// cell pads or cuts plain text to w columns.
func cell(s string, w int) string {
	if lipgloss.Width(s) > w {
		return ansi.Truncate(s, w, "…")
	}
	return s + strings.Repeat(" ", w-lipgloss.Width(s))
}

func cellR(s string, w int) string {
	if lipgloss.Width(s) > w {
		return ansi.Truncate(s, w, "…")
	}
	return strings.Repeat(" ", w-lipgloss.Width(s)) + s
}

// spread puts left and right on one line of n columns; right is dropped when both do not fit.
func spread(left, right string, n int) string {
	gap := n - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 2 {
		return left
	}
	return left + strings.Repeat(" ", gap) + right
}

func hl(n int) string { return strings.Repeat("─", max(n, 0)) }

func bar(f float64, n int, st lipgloss.Style) string {
	k := min(max(int(f*float64(n)+0.5), 0), n)
	return st.Render(strings.Repeat("█", k)) + stBorder.Render(strings.Repeat("░", n-k))
}

// fillStyle: green below 75 %, yellow below 90 %, red above.
func fillStyle(f float64) lipgloss.Style {
	switch {
	case f >= 0.9:
		return stBad
	case f >= 0.75:
		return stWarn
	}
	return stOK
}

var sparkChars = []rune("▁▂▃▄▅▆▇█")

// spark draws the last n values (right-aligned, padded with spaces). top is the value of a full block; 0 = the
// largest value shown.
func spark(v []float64, n int, top float64) string {
	if len(v) > n {
		v = v[len(v)-n:]
	}
	if top <= 0 {
		for _, x := range v {
			top = max(top, x)
		}
	}
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", n-len(v)))
	for _, x := range v {
		i := 0
		if top > 0 {
			i = min(max(int(x/top*float64(len(sparkChars)-1)+0.5), 0), len(sparkChars)-1)
		}
		b.WriteRune(sparkChars[i])
	}
	return b.String()
}

func optStr(v num, f string) string {
	if !v.ok {
		return stDim.Render("n/a")
	}
	return stVal.Render(fmt.Sprintf(f, v.v))
}

func gib(b float64) float64 { return b / (1 << 30) }

func gibStr(b float64) string { return fmt.Sprintf("%.1f GiB", gib(b)) }

// kTok is a token count in short form: 950, 388k, 1.0M.
func kTok(n int) string {
	switch {
	case n >= 1000000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprint(n)
}

// human is a count with thousands separators: 1,048,576.
func human(v float64) string {
	n := int64(v + 0.5)
	if n < 0 {
		return "-" + human(-v)
	}
	s := fmt.Sprint(n)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func upStr(sec float64) string {
	d := time.Duration(sec) * time.Second
	days := int(d.Hours()) / 24
	if days > 0 {
		return fmt.Sprintf("%dd %02d:%02d", days, int(d.Hours())%24, int(d.Minutes())%60)
	}
	return fmt.Sprintf("%02d:%02d", int(d.Hours()), int(d.Minutes())%60)
}

// durStr is a short age: 42s, 7m, 3h, 2d.
func durStr(sec float64) string {
	switch {
	case sec < 60:
		return fmt.Sprintf("%.0fs", sec)
	case sec < 3600:
		return fmt.Sprintf("%.0fm", sec/60)
	case sec < 86400:
		return fmt.Sprintf("%.0fh", sec/3600)
	}
	return fmt.Sprintf("%.0fd", sec/86400)
}

func pct(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b * 100
}
