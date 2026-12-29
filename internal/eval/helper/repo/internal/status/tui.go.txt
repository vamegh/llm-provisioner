package status

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"llm-provisioner/internal/env"
	"llm-provisioner/internal/sys"
)

// refresh is the time between two snapshots.
const refresh = 2 * time.Second

type (
	snapMsg *snapshot
	tickMsg struct{}
)

type view struct {
	c    *collector
	snap *snapshot
	hist *history
	w, h int
	st   viewState
	last frame // the last drawn frame: its body size bounds scrolling
}

// Run shows the live status until q or Ctrl+C.
func Run(e *env.Env) {
	v := &view{c: newCollector(e), hist: newHistory()}
	if _, err := tea.NewProgram(v, tea.WithAltScreen()).Run(); err != nil {
		sys.Die("status: %v", err)
	}
}

// collect reads one snapshot off the UI goroutine; the next tick is only scheduled when it arrived, so a slow
// Lemonade never piles up requests.
func (v *view) collect() tea.Cmd {
	c := v.c
	return func() tea.Msg { return snapMsg(c.collect()) }
}

func tick() tea.Cmd { return tea.Tick(refresh, func(time.Time) tea.Msg { return tickMsg{} }) }

func (v *view) Init() tea.Cmd { return v.collect() }

func (v *view) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		v.w, v.h = msg.Width, msg.Height
	case snapMsg:
		if !v.st.paused {
			v.snap = msg
			v.hist.add(msg)
		}
		return v, tick()
	case tickMsg:
		if v.st.paused {
			return v, tick()
		}
		return v, v.collect()
	case tea.KeyMsg:
		page := max(v.last.bodyH-1, 1)
		switch msg.String() {
		case "q", "ctrl+c":
			return v, tea.Quit
		case "p":
			v.st.paused = !v.st.paused
		case "r": // sparklines and live rates start again; the totals are read anew from the counters
			v.hist = newHistory()
			if v.snap != nil {
				v.hist.add(v.snap)
			}
		case "m": // one model's panels; m again takes the next one
			v.st.focus, v.st.scroll = nextFocus(v.snap, v.st.focus), 0
		case "esc":
			v.st.focus = ""
		case "up":
			v.st.scroll--
		case "down":
			v.st.scroll++
		case "pgup", "b":
			v.st.scroll -= page
		case "pgdown", " ", "space":
			v.st.scroll += page
		case "g":
			v.st.scroll = 0
		case "G":
			v.st.scroll = v.last.bodyLen
		}
		v.st.scroll = min(max(v.st.scroll, 0), max(v.last.bodyLen-v.last.bodyH, 0))
	}
	return v, nil
}

func (v *view) View() string {
	w, h := v.w, v.h
	if w == 0 {
		w, h = 120, 40
	}
	v.last = render(v.snap, v.hist, w, h, v.st)
	return v.last.text
}
