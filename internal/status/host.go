package status

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// The host beside the GPUs: CPU temperature, load average and RAM, and how long ago lemond started.

// host is one reading of the machine.
type host struct {
	CPUTempC num
	Load     [3]num // 1, 5 and 15 minute load average
	RAMTotal num    // MemTotal
	RAMAvail num    // MemAvailable: what can still be used without swapping
}

func readHost(sysRoot, procRoot string) host {
	h := host{CPUTempC: cpuTemp(sysRoot)}
	h.Load = parseLoadavg(readTrim(filepath.Join(procRoot, "loadavg")))
	b, _ := os.ReadFile(filepath.Join(procRoot, "meminfo"))
	h.RAMTotal, h.RAMAvail = parseMeminfo(string(b))
	return h
}

// cpuTemp is temp1_input of the CPU's hwmon: k10temp (AMD, Tctl), else zenpower or coretemp.
func cpuTemp(sysRoot string) num {
	dirs, _ := filepath.Glob(filepath.Join(sysRoot, "class/hwmon/hwmon*"))
	sort.Strings(dirs)
	for _, want := range []string{"k10temp", "zenpower", "coretemp"} {
		for _, d := range dirs {
			if readTrim(filepath.Join(d, "name")) != want {
				continue
			}
			if t := readNum(filepath.Join(d, "temp1_input")); t.ok {
				return some(t.v / 1000)
			}
		}
	}
	return num{}
}

func parseLoadavg(s string) [3]num {
	var out [3]num
	f := strings.Fields(s)
	for i := 0; i < 3 && i < len(f); i++ {
		out[i] = parseNum(f[i])
	}
	return out
}

// parseMeminfo returns MemTotal and MemAvailable in bytes.
func parseMeminfo(s string) (total, avail num) {
	for _, l := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		n, err := strconv.ParseFloat(f[0], 64)
		if err != nil {
			continue
		}
		if len(f) > 1 && f[1] == "kB" {
			n *= 1024
		}
		switch k {
		case "MemTotal":
			total = some(n)
		case "MemAvailable":
			avail = some(n)
		}
	}
	return total, avail
}

// userHZ is the unit of the start time in /proc/<pid>/stat (USER_HZ; 100 on every Linux this tool runs on).
const userHZ = 100

// procAge is how many seconds ago the oldest process named comm whose parent is init (systemd) started; ok =
// false when none runs. It is how long lemond has been up, read from /proc so no systemctl call is needed.
func procAge(procRoot, comm string, uptime num) num {
	if !uptime.ok {
		return num{}
	}
	ents, _ := os.ReadDir(procRoot)
	best := -1.0
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join(procRoot, e.Name(), "stat"))
		if err != nil {
			continue
		}
		name, ppid, start, ok := parseStat(string(b))
		if !ok || name != comm || ppid != 1 {
			continue
		}
		if best < 0 || start < best {
			best = start
		}
	}
	if best < 0 {
		return num{}
	}
	return some(max(uptime.v-best/userHZ, 0))
}

// parseStat reads the name, parent pid and start time (in USER_HZ ticks since boot) of /proc/<pid>/stat. The name
// is in parentheses and may hold spaces, so the fields are counted after the last ")".
func parseStat(s string) (comm string, ppid int, start float64, ok bool) {
	i, j := strings.Index(s, "("), strings.LastIndex(s, ")")
	if i < 0 || j < i {
		return "", 0, 0, false
	}
	f := strings.Fields(s[j+1:]) // f[0] is field 3 (state)
	if len(f) < 20 {
		return "", 0, 0, false
	}
	ppid, err1 := strconv.Atoi(f[1])
	st, err2 := strconv.ParseFloat(f[19], 64) // field 22
	if err1 != nil || err2 != nil {
		return "", 0, 0, false
	}
	return s[i+1 : j], ppid, st, true
}

// filesSize is the total size of the files; ok = false when one is missing (a size that is too small would make
// the KV cache look bigger than it is).
func filesSize(paths []string) (float64, bool) {
	if len(paths) == 0 {
		return 0, false
	}
	var n float64
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			return 0, false
		}
		n += float64(fi.Size())
	}
	return n, true
}
