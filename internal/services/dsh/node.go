// Package dsh installs DeepSeek Harness (dsh) as a service on the LAN: Node.js 24 from
// the official nodejs.org tarball and dsh from the newest GitHub release tag, both in /opt; the service runs as the
// sudo user with one dsh directory in that user's home.
package dsh

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"llm-provisioner/internal/env"
	"llm-provisioner/internal/platform"
	"llm-provisioner/internal/sys"
)

const (
	nodeIndex = "https://nodejs.org/dist/index.json"
	nodeDist  = "https://nodejs.org/dist/"
	NodeLink  = "/opt/node" // symlink to the active /opt/node-vX.Y.Z-linux-<arch>
)

// nodeRelease is one entry of nodejs.org/dist/index.json.
type nodeRelease struct {
	Version string          `json:"version"` // v24.23.0
	LTS     json.RawMessage `json:"lts"`     // false or the LTS name
	Files   []string        `json:"files"`
}

// semver is major.minor.patch.
type semver [3]int

var semRe = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

func parseSem(s string) (semver, bool) {
	m := semRe.FindStringSubmatch(s)
	if m == nil {
		return semver{}, false
	}
	return semver{sys.Atoi(m[1]), sys.Atoi(m[2]), sys.Atoi(m[3])}, true
}

func (a semver) less(b semver) bool {
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// satisfies reports whether version v meets an npm engines range such as "^24.22.3 || >=26.13.1". Supported
// comparators: ^X.Y.Z, ~X.Y.Z, >=X.Y.Z, >X.Y.Z, <=X.Y.Z, <X.Y.Z, =X.Y.Z / X.Y.Z, X / X.x; parts joined by spaces are
// all required, || separates alternatives. An empty range accepts anything.
func satisfies(v, rng string) bool {
	ver, ok := parseSem(v)
	if !ok {
		return false
	}
	if strings.TrimSpace(rng) == "" || strings.TrimSpace(rng) == "*" {
		return true
	}
	for _, alt := range strings.Split(rng, "||") {
		all := true
		for _, c := range strings.Fields(alt) {
			if !comparator(ver, c) {
				all = false
				break
			}
		}
		if all && strings.TrimSpace(alt) != "" {
			return true
		}
	}
	return false
}

func comparator(v semver, c string) bool {
	op := ""
	for _, p := range []string{">=", "<=", ">", "<", "^", "~", "="} {
		if strings.HasPrefix(c, p) {
			op, c = p, strings.TrimPrefix(c, p)
			break
		}
	}
	c = strings.TrimPrefix(c, "v")
	if !strings.Contains(c, ".") || strings.HasSuffix(c, ".x") { // "24" or "24.x": the major only
		return v[0] == sys.Atoi(strings.TrimSuffix(c, ".x"))
	}
	w, ok := parseSem(c)
	if !ok {
		return false
	}
	switch op {
	case ">=":
		return !v.less(w)
	case ">":
		return w.less(v)
	case "<=":
		return !w.less(v)
	case "<":
		return v.less(w)
	case "^":
		return v[0] == w[0] && !v.less(w)
	case "~":
		return v[0] == w[0] && v[1] == w[1] && !v.less(w)
	}
	return v == w
}

// nodeArch is the nodejs.org name of this machine's architecture.
func nodeArch() string {
	if runtime.GOARCH == "arm64" {
		return "arm64"
	}
	return "x64"
}

// pickNode chooses the newest Node 24 release that meets the engines range (Node 24 is the preferred line), else
// the newest LTS release that meets it.
func pickNode(list []nodeRelease, engines string) (string, error) {
	var best, bestLTS string
	var bv, blv semver
	for _, r := range list {
		v, ok := parseSem(r.Version)
		if !ok || !satisfies(r.Version, engines) {
			continue
		}
		if v[0] == 24 && (best == "" || bv.less(v)) {
			best, bv = r.Version, v
		}
		if string(r.LTS) != "false" && len(r.LTS) > 0 && (bestLTS == "" || blv.less(v)) {
			bestLTS, blv = r.Version, v
		}
	}
	if best != "" {
		return best, nil
	}
	if bestLTS != "" {
		return bestLTS, nil
	}
	return "", fmt.Errorf("no Node.js release on nodejs.org meets dsh's requirement %q", engines)
}

// NodeVersion is the Node.js in use ("" when none): the folder /opt/node points at.
func NodeVersion() string {
	t, err := filepath.EvalSymlinks(NodeLink)
	if err != nil {
		return ""
	}
	if m := regexp.MustCompile(`node-(v\d+\.\d+\.\d+)`).FindStringSubmatch(filepath.Base(t)); m != nil {
		return m[1]
	}
	return ""
}

// ensureNode installs the Node.js release dsh needs into /opt (sha256 from SHASUMS256.txt) and points /opt/node at it.
func ensureNode(e *env.Env, engines string) error {
	cur := NodeVersion()
	if cur != "" && satisfies(cur, engines) {
		b, err := sys.HTTPGet(nodeIndex, nil)
		if err != nil { // offline: the installed one is good enough
			sys.OK("Node.js %s (meets %s)", cur, engines)
			return nil
		}
		var list []nodeRelease
		if json.Unmarshal(b, &list) == nil {
			if want, err := pickNode(list, engines); err == nil && want == cur {
				sys.OK("Node.js %s already installed (%s)", cur, NodeLink)
				return nil
			}
		}
	}
	b, err := sys.HTTPGet(nodeIndex, nil)
	if err != nil {
		return fmt.Errorf("cannot read %s: %v", nodeIndex, err)
	}
	var list []nodeRelease
	if err := json.Unmarshal(b, &list); err != nil {
		return fmt.Errorf("cannot parse %s: %v", nodeIndex, err)
	}
	want, err := pickNode(list, engines)
	if err != nil {
		return err
	}
	base := "node-" + want + "-linux-" + nodeArch()
	dest := "/opt/" + base
	if sys.FileExists(dest + "/bin/node") {
		sys.Must("ln", "-sfn", dest, NodeLink)
		sys.OK("Node.js %s (already in %s)", want, dest)
		return nil
	}
	sums, err := sys.HTTPGet(nodeDist+want+"/SHASUMS256.txt", nil)
	if err != nil {
		return fmt.Errorf("cannot read the checksums of Node.js %s: %v", want, err)
	}
	file := base + ".tar.xz"
	expect := ""
	sc := bufio.NewScanner(strings.NewReader(string(sums)))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 && f[1] == file {
			expect = f[0]
		}
	}
	if expect == "" {
		return fmt.Errorf("SHASUMS256.txt of Node.js %s lists no %s", want, file)
	}
	sys.Info("downloading Node.js %s (%s)", want, file)
	tmp := "/var/tmp/" + file
	sum, err := sys.Download(nodeDist+want+"/"+file, tmp, nil)
	if err != nil {
		return fmt.Errorf("download %s: %v", file, err)
	}
	if !e.O.DryRun && sum != expect {
		os.Remove(tmp)
		return fmt.Errorf("%s: sha256 %s, expected %s (not installed)", file, sum, expect)
	}
	if !sys.Have("xz") { // tar needs xz for .tar.xz
		if _, deb := e.OS.(*platform.Debian); deb {
			e.OS.PkgInstall("xz-utils")
		} else {
			e.OS.PkgInstall("xz")
		}
	}
	if err := sys.Run("tar", "-xJf", tmp, "-C", "/opt"); err != nil {
		return fmt.Errorf("unpack %s: %v", file, err)
	}
	if !e.O.DryRun {
		os.Remove(tmp)
	}
	sys.Must("ln", "-sfn", dest, NodeLink)
	sys.StateSet("node_version", want)
	pruneOld(e, "/opt/node-v*-linux-*", NodeLink)
	sys.OK("Node.js %s installed in %s (active: %s)", want, dest, NodeLink)
	return nil
}

// pruneOld removes old versions matching glob, keeping rollback_history of them besides the active one.
func pruneOld(e *env.Env, glob, link string) {
	if e.O.RollbackHistory < 1 || e.O.DryRun {
		return
	}
	active, _ := filepath.EvalSymlinks(link)
	m, _ := filepath.Glob(glob)
	sort.Slice(m, func(i, j int) bool {
		a, _ := parseSem(filepath.Base(m[i]))
		b, _ := parseSem(filepath.Base(m[j]))
		return a.less(b)
	})
	var old []string
	for _, d := range m {
		if d != active {
			old = append(old, d)
		}
	}
	for len(old) > e.O.RollbackHistory {
		sys.Info("removing old version %s", old[0])
		_ = sys.Run("rm", "-rf", old[0])
		old = old[1:]
	}
}

// itoa is strconv.Itoa (short name for the unit text).
func itoa(n int) string { return strconv.Itoa(n) }
