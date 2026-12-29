package status

import (
	"strconv"
	"time"
)

// histLen is the number of points a sparkline keeps (one per refresh: 2 minutes at 2 s).
const histLen = 60

// rate is what a model wrote and read in the last refresh, in tokens per second.
type rate struct{ gen, prompt num }

type slotKey struct {
	model string
	id    int
}

type slotMark struct {
	task, decoded, processed int
	at                       time.Time
}

// history keeps what one snapshot cannot tell: GPU load over time and token rates, which come from the difference
// of llama-server's per-slot counters between two refreshes (its /metrics averages are reset by every reader).
type history struct {
	busy  map[string][]float64 // GPU PCI address -> load %
	mem   map[string][]float64 // GPU PCI address -> bytes used of the limiting pool (GTT on the iGPU, VRAM on a card)
	ctr   map[procKey]*counters
	gen   map[string][]float64 // model -> written tokens/s
	rates map[string]rate      // model -> last rate
	marks map[slotKey]slotMark // counters at the last refresh
}

func newHistory() *history {
	return &history{busy: map[string][]float64{}, mem: map[string][]float64{}, ctr: map[procKey]*counters{},
		gen: map[string][]float64{}, rates: map[string]rate{}, marks: map[slotKey]slotMark{}}
}

func push(l []float64, v float64) []float64 {
	l = append(l, v)
	if len(l) > histLen {
		l = l[len(l)-histLen:]
	}
	return l
}

func (h *history) add(s *snapshot) {
	for _, g := range s.GPUs {
		if g.Busy.ok {
			h.busy[g.PCI] = push(h.busy[g.PCI], g.Busy.v)
		}
		if u, _, _ := g.memUsed(); u.ok {
			h.mem[g.PCI] = push(h.mem[g.PCI], u.v)
		}
	}
	live := map[string]bool{}
	liveProc := map[procKey]bool{}
	for _, m := range s.Models {
		live[m.Name] = true
		if m.Metrics != nil {
			k := procKey{m.Name, m.PID}
			liveProc[k] = true
			if h.ctr[k] == nil {
				h.ctr[k] = &counters{last: map[string]float64{}, acc: map[string]float64{}}
			}
			h.ctr[k].add(counterValues(m))
		}
		if m.Slots == nil {
			delete(h.rates, m.Name)
			continue
		}
		var gen, prompt float64
		known := true
		for _, sl := range m.Slots {
			key := slotKey{m.Name, sl.ID}
			old, had := h.marks[key]
			cur := slotMark{sl.Task, sl.decoded(), sl.NProcessed, m.SlotsAt}
			h.marks[key] = cur
			if !sl.Processing {
				continue
			}
			dt := cur.at.Sub(old.at).Seconds()
			if !had || old.task != cur.task || dt <= 0 {
				known = false // a new request: its counters started between the two refreshes
				continue
			}
			gen += float64(max(cur.decoded-old.decoded, 0)) / dt
			prompt += float64(max(cur.processed-old.processed, 0)) / dt
		}
		if known {
			h.rates[m.Name] = rate{some(gen), some(prompt)}
			h.gen[m.Name] = push(h.gen[m.Name], gen)
		} else {
			h.rates[m.Name] = rate{}
		}
	}
	for k := range h.gen { // models that were unloaded
		if !live[k] {
			delete(h.gen, k)
			delete(h.rates, k)
		}
	}
	for k := range h.marks {
		if !live[k.model] {
			delete(h.marks, k)
		}
	}
	if len(s.Models) > 0 || s.LemonadeErr == "" { // while Lemonade is down the counters are kept
		for k := range h.ctr {
			if !liveProc[k] {
				delete(h.ctr, k)
			}
		}
	}
}

// The token counters of llama-server's /metrics. Its throughput gauges (prompt_tokens_seconds,
// predicted_tokens_seconds) cover only the time since the previous /metrics reader and are not used. The averages
// are the added-up increases of the token counters divided by those of the time counters (*_seconds_total).
var counterNames = []string{
	"prompt_tokens_total", "prompt_tokens_cached_total", "prompt_seconds_total",
	"tokens_predicted_total", "tokens_predicted_seconds_total",
	"spec_decode_num_draft_tokens_total", "spec_decode_num_accepted_tokens_total", "spec_decode_num_drafts_total",
}

// posKey is the counter name of the accepted tokens at one draft position.
func posKey(p int) string { return "pos/" + strconv.Itoa(p) }

func counterValues(m modelView) map[string]float64 {
	v := map[string]float64{}
	for _, n := range counterNames {
		if x, ok := m.Metrics[n]; ok {
			v[n] = x
		}
	}
	for p, x := range m.PerPos {
		v[posKey(p)] = x
	}
	return v
}

// counters adds up the increases of counters, the way Prometheus' increase() does: the first reading counts from
// zero (the process started with zero), and a reading below the last one is a reset, so it counts from zero again.
type counters struct {
	last, acc map[string]float64
}

func (c *counters) add(v map[string]float64) {
	for k, x := range v {
		old, had := c.last[k]
		switch {
		case !had || x < old:
			c.acc[k] += x
		default:
			c.acc[k] += x - old
		}
		c.last[k] = x
	}
}

// totals are the added-up counters of a model; without a history (or before the first refresh) the raw
// counters are used.
func (h *history) totals(m modelView) map[string]float64 {
	if h != nil {
		if c := h.ctr[procKey{m.Name, m.PID}]; c != nil {
			return c.acc
		}
	}
	return counterValues(m)
}
