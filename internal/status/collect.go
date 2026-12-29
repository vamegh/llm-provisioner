package status

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/sys"
)

// modelView is one loaded model with what the view needs about it.
type modelView struct {
	loaded
	GPU      string             // PCI address of the GPU holding its memory (fdinfo); "" = none or unknown
	WantGPU  string             // PCI address of the device it was started on (ROCm0, Vulkan1 via the GPU order)
	GPUMem   float64            // bytes on GPUs, all of them (fdinfo)
	GPUMemBy map[string]float64 // bytes per GPU PCI address (fdinfo)
	Weights  num                // size of the GGUF files it loaded (model shards, projector, draft model)
	MemOK    bool               // fdinfo was readable
	RSS      num                // resident memory, for models on the CPU

	Llama    bool // a llama-server on this machine: Slots and Metrics apply
	Slots    []slot
	SlotsAt  time.Time // when /slots answered: the token rates divide by the time between two answers
	Metrics  map[string]float64
	PerPos   map[int]float64 // accepted draft tokens per draft position (/metrics)
	SlotsErr string          // why /slots could not be read
	Props    *props          // llama-server /props (nil = not readable)
}

// spec is the speculative decoding type in force ("none" = off).
func (m modelView) spec() string { return m.specType(m.Props.specTypes()) }

// vision: /props lists the vision modality, or the command loads a projector.
func (m modelView) vision() bool {
	if m.Props != nil && m.Props.Modalities.Vision {
		return true
	}
	return launchArg(m.Launch, "--mmproj", "-mm") != ""
}

// snapshot is one refresh.
type snapshot struct {
	At     time.Time
	Host   string
	Uptime num // seconds since boot
	Units  [][2]string
	Eval   string // what eval / perplexity / bench is doing ("" = not running)

	Version     string
	LemonadeErr string
	LemondAge   num // seconds since lemond started (/proc)
	Routes      routes
	RoutesErr   string
	Catalog     []catModel // registered models (GET /api/v1/models, every routesEvery refresh)

	GPUs    []GPU
	Machine host // CPU, load, RAM
	Models  []modelView

	// Lemonade did not answer: the models of the last good answer and when it came
	Stale   []modelView
	StaleAt time.Time

	Log    []logLine
	LogErr string
}

// collector reads everything for one snapshot. Only one collect runs at a time (the next one is started after the
// previous result arrived), so its fields need no lock.
type collector struct {
	e         *env.Env
	sysRoot   string
	procRoot  string
	http      *http.Client
	n         int // collects so far
	routes    routes
	routesErr string
	catalog   []catModel
	props     map[procKey]*props // read once per llama-server process
	weights   map[procKey]num
	good      []modelView // the models of the last good health answer
	goodAt    time.Time
}

// procKey is one model process: a reload is a new process with new counters and maybe other files.
type procKey struct {
	name string
	pid  int
}

func newCollector(e *env.Env) *collector {
	return &collector{e: e, sysRoot: "/sys", procRoot: "/proc", http: &http.Client{Timeout: 1500 * time.Millisecond},
		props: map[procKey]*props{}, weights: map[procKey]num{}}
}

// routesEvery: GET /api/v1/models is ~50 KB and the routers change rarely, so it is read every 5th refresh.
const routesEvery = 5

func (c *collector) collect() *snapshot {
	s := &snapshot{At: time.Now(), Host: sys.Hostname()}
	if f := strings.Fields(readTrim(c.procRoot + "/uptime")); len(f) > 0 {
		s.Uptime = parseNum(f[0])
	}
	s.Units = unitStates("lemond", "llm-helper")
	s.Eval = evalRunning(c.procRoot)
	s.GPUs = readGPUs(c.sysRoot)
	s.Machine = readHost(c.sysRoot, c.procRoot)
	s.LemondAge = procAge(c.procRoot, "lemond", s.Uptime)
	vk, hip := parseOrderEnv(sys.ReadFile(paths.GPUOrderEnv))
	dmap := deviceMap(s.GPUs, kfdGPUs(c.sysRoot), vk, hip)

	b, err := lemonade.Get(c.e, "/api/v1/health")
	var h health
	if err == nil {
		h, err = parseHealth(b)
	}
	if err != nil {
		s.LemonadeErr = err.Error()
	}
	s.Version = h.Version
	if c.n%routesEvery == 0 || c.routesErr != "" {
		if b, err := lemonade.Get(c.e, "/api/v1/models"); err != nil {
			c.routesErr = err.Error()
		} else if r, err := parseRoutes(b); err != nil {
			c.routesErr = err.Error()
		} else {
			c.routes, c.routesErr = r, ""
			c.catalog, _ = parseCatalog(b)
		}
	}
	c.n++
	s.Routes, s.RoutesErr, s.Catalog = c.routes, c.routesErr, c.catalog
	for _, l := range h.Loaded {
		s.Models = append(s.Models, c.model(l, s.GPUs, dmap))
	}
	if s.LemonadeErr == "" {
		c.good, c.goodAt = s.Models, s.At
		live := map[procKey]bool{}
		for _, m := range s.Models {
			live[procKey{m.Name, m.PID}] = true
		}
		for k := range c.props { // models that were unloaded
			if !live[k] {
				delete(c.props, k)
				delete(c.weights, k)
			}
		}
	} else {
		s.Stale, s.StaleAt = c.good, c.goodAt
	}
	out, err := runQuiet("journalctl", "-u", "lemond", "-n", "40", "--no-pager", "-o", "short-unix")
	if err != nil && out == "" {
		s.LogErr = err.Error()
	}
	s.Log = parseJournal(out)
	return s
}

func (c *collector) model(l loaded, gpus []GPU, dmap map[string]string) modelView {
	m := modelView{loaded: l, WantGPU: dmap[l.gpuDevice()]}
	if l.PID > 0 {
		if mem, ok := procGPUMem(c.procRoot, l.PID); ok {
			m.MemOK = true
			m.GPU, _ = mainGPU(mem, gpus)
			m.GPUMemBy = mem
			for _, g := range gpus {
				m.GPUMem += mem[g.PCI]
			}
		}
		m.RSS = procRSS(c.procRoot, l.PID)
	}
	key := procKey{l.Name, l.PID}
	if w, ok := c.weights[key]; ok {
		m.Weights = w
	} else if n, ok := filesSize(l.weightFiles()); ok {
		m.Weights = some(n)
		c.weights[key] = m.Weights
	}
	if base := l.llamaBase(); base != "" {
		m.Llama = true
		if p, ok := c.props[key]; ok {
			m.Props = p
		} else if b, err := c.get(base + "/props"); err == nil {
			if p, err := parseProps(b); err == nil {
				m.Props, c.props[key] = p, p
			}
		}
		if b, err := c.get(base + "/slots"); err != nil {
			m.SlotsErr = err.Error()
		} else if sl, err := parseSlots(b); err != nil {
			m.SlotsErr = "unreadable answer: " + err.Error()
		} else {
			m.Slots, m.SlotsAt = sl, time.Now()
		}
		if b, err := c.get(base + "/metrics"); err == nil { // needs --metrics; lemond passes it
			m.Metrics, m.PerPos = parseMetrics(string(b)), parsePerPos(string(b))
		}
	}
	return m
}

// get is a GET to a llama-server on this machine (no key: it listens on loopback only).
func (c *collector) get(u string) ([]byte, error) {
	r, err := c.http.Get(u)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", r.StatusCode)
	}
	return b, err
}

// unitStates is `systemctl is-active` of each unit (active, inactive, failed, ...).
func unitStates(units ...string) [][2]string {
	out, _ := runQuiet("systemctl", append([]string{"is-active"}, units...)...)
	l := strings.Split(strings.TrimSpace(out), "\n")
	var r [][2]string
	for i, u := range units {
		st := "unknown"
		if i < len(l) && strings.TrimSpace(l[i]) != "" {
			st = strings.TrimSpace(l[i])
		}
		r = append(r, [2]string{u, st})
	}
	return r
}

// evalRunning reads paths.EvalProgress (pid, then what it does); a file left by a process that is gone is ignored.
func evalRunning(procRoot string) string {
	b, err := os.ReadFile(paths.EvalProgress)
	if err != nil {
		return ""
	}
	return parseProgress(string(b), func(pid string) bool { _, err := os.Stat(procRoot + "/" + pid); return err == nil })
}

func parseProgress(s string, alive func(pid string) bool) string {
	l := strings.SplitN(strings.TrimSpace(s), "\n", 2)
	pid := strings.TrimSpace(l[0])
	if pid == "" || !alive(pid) {
		return ""
	}
	if len(l) < 2 || strings.TrimSpace(l[1]) == "" {
		return "running (pid " + pid + ")"
	}
	return strings.TrimSpace(l[1])
}

// runQuiet runs a read-only command with a time limit and returns its output.
func runQuiet(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, name, args...).Output()
	return string(b), err
}
