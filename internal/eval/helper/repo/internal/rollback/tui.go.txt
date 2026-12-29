package rollback

// The rollback menu: the history of llama.cpp builds, Lemonade versions and configuration file copies, newest first.
// Enter picks an entry; the caller confirms and restores it outside the menu (so the output of the restore stays on
// the screen).

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func fg(c string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(c)) }

// colours as in the setup and models menus
var (
	stTitle = fg("81").Bold(true)
	stHead  = fg("255").Bold(true)
	stText  = fg("252")
	stDim   = fg("244")
	stOK    = fg("113")
	stKey   = fg("221").Bold(true)
	stWarn  = fg("221")
	curBG   = lipgloss.Color("237")
)

// row is one line of the menu: a section heading (entry nil) or an entry.
type row struct {
	head  string
	entry *Entry
}

type menu struct {
	rows     []row
	cur      int // index into rows (always an entry row when there is one)
	top      int // first row shown
	w, h     int
	keep     int
	picked   *Entry
	quitting bool
}

// rowsFor groups the entries: llama.cpp builds, Lemonade versions, then each configuration file.
func rowsFor(llama, lem, conf []Entry) []row {
	var r []row
	add := func(head string, l []Entry) {
		r = append(r, row{head: head})
		if len(l) == 0 {
			r = append(r, row{head: "  (nothing kept yet)"})
		}
		for i := range l {
			r = append(r, row{entry: &l[i]})
		}
	}
	add("llama.cpp builds", llama)
	add("Lemonade versions", lem)
	byFile := map[string][]Entry{}
	var files []string
	for _, e := range conf {
		if _, ok := byFile[e.Target]; !ok {
			files = append(files, e.Target)
		}
		byFile[e.Target] = append(byFile[e.Target], e)
	}
	if len(files) == 0 {
		add("Configuration files", nil)
	}
	for _, f := range files {
		add("Configuration: "+f, byFile[f])
	}
	return r
}

// Menu shows the history and returns the entry picked (nil when the user quit).
func Menu(keep int) (*Entry, error) {
	m := &menu{rows: rowsFor(LlamaEntries(), LemonadeEntries(), ConfigEntries()), keep: keep, w: 100, h: 30}
	m.cur = m.next(-1, 1)
	res, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	if err != nil {
		return nil, err
	}
	return res.(*menu).picked, nil
}

func (m *menu) Init() tea.Cmd { return nil }

// next is the next entry row from i in direction d (i when there is none).
func (m *menu) next(i, d int) int {
	for j := i + d; j >= 0 && j < len(m.rows); j += d {
		if m.rows[j].entry != nil {
			return j
		}
	}
	if i < 0 {
		return 0
	}
	return i
}

func (m *menu) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "esc", "ctrl+c":
			m.quitting = true
			return m, tea.Quit
		case "up", "k":
			m.cur = m.next(m.cur, -1)
		case "down", "j":
			m.cur = m.next(m.cur, 1)
		case "pgup":
			for i := 0; i < m.bodyHeight(); i++ {
				m.cur = m.next(m.cur, -1)
			}
		case "pgdown", " ":
			for i := 0; i < m.bodyHeight(); i++ {
				m.cur = m.next(m.cur, 1)
			}
		case "home", "g":
			m.cur = m.next(-1, 1)
		case "end", "G":
			m.cur = m.next(len(m.rows), -1)
		case "enter":
			if e := m.selected(); e != nil && !e.Active {
				m.picked = e
				return m, tea.Quit
			}
		}
	}
	return m, nil
}

func (m *menu) selected() *Entry {
	if m.cur >= 0 && m.cur < len(m.rows) {
		return m.rows[m.cur].entry
	}
	return nil
}

// bodyHeight is the number of rows between the title and the help lines.
func (m *menu) bodyHeight() int {
	if h := m.h - 7; h > 3 {
		return h
	}
	return 3
}

func (m *menu) View() string {
	if m.quitting {
		return ""
	}
	return m.render(time.Now())
}

// render draws the menu (now: for the ages; a parameter so tests get a fixed frame).
func (m *menu) render(now time.Time) string {
	var b strings.Builder
	line := func(s string) { b.WriteString(ansi.Truncate(s, m.w, "…") + "\n") }
	line(stTitle.Render("llm-provision rollback") + stDim.Render(fmt.Sprintf("   history kept: %d per part (rollback_history)", m.keep)))
	line("")
	bh := m.bodyHeight()
	if m.cur < m.top {
		m.top = m.cur
	}
	if m.cur >= m.top+bh {
		m.top = m.cur - bh + 1
	}
	if m.top > 0 && m.rows[m.top-1].entry == nil && m.cur-m.top+1 < bh { // keep the heading of the first section in view
		m.top--
	}
	for i := m.top; i < len(m.rows) && i < m.top+bh; i++ {
		r := m.rows[i]
		if r.entry == nil {
			if strings.HasPrefix(r.head, "  ") {
				line(stDim.Render(r.head))
			} else {
				line(stHead.Render(r.head))
			}
			continue
		}
		e := r.entry
		mark, st := "  ", stText
		if e.Active {
			mark, st = stOK.Render("● "), stOK
		}
		s := fmt.Sprintf("  %s%s  %s", mark, st.Render(fmt.Sprintf("%-28s", e.Label)), stDim.Render(age(now, e.Time)))
		if e.Active {
			s += stDim.Render("  in use")
		}
		if i == m.cur {
			s = lipgloss.NewStyle().Background(curBG).Render(ansi.Truncate(s, m.w, "") + strings.Repeat(" ", max(0, m.w-ansi.StringWidth(s))))
		}
		line(s)
	}
	for i := len(m.rows) - m.top; i < bh; i++ {
		line("")
	}
	line("")
	line(m.help())
	line(stKey.Render("↑↓") + stDim.Render(" move  ") + stKey.Render("Enter") + stDim.Render(" go back to this  ") + stKey.Render("q") + stDim.Render(" quit"))
	return strings.TrimSuffix(b.String(), "\n")
}

// help says what Enter does for the selected entry.
func (m *menu) help() string {
	e := m.selected()
	switch {
	case e == nil:
		return stDim.Render("Nothing to roll back to yet.")
	case e.Active:
		return stDim.Render("This is the one in use.")
	case e.Kind == KindLlama:
		return stWarn.Render("Enter: ") + stText.Render("point /opt/llama.cpp at "+e.Label+" and restart Lemonade (the loaded models reload).")
	case e.Kind == KindLemonade:
		return stWarn.Render("Enter: ") + stText.Render("install Lemonade "+e.Label+" again with its settings (and the container engine versions it pins).")
	default:
		return stWarn.Render("Enter: ") + stText.Render("restore "+e.Target+" as it was at "+e.Label+" (the current file is backed up first).")
	}
}

// age is how long ago t was, short.
func age(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case t.IsZero():
		return ""
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days ago (%s)", int(d.Hours()/24), t.Format("2006-01-02"))
	}
}
