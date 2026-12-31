// Package sys holds logging, command execution, file helpers, prompts and the dry-run mode.
package sys

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"llm-provisioner/internal/paths"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	CR, CG, CY, cB, C0 string
	Warnings           int
)

func InitColors() {
	if fi, err := os.Stdout.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		CR, CG, CY, cB, C0 = "\x1b[31m", "\x1b[32m", "\x1b[33m", "\x1b[34m", "\x1b[0m"
	}
}

func logfile(s string) {
	if runMode.dryRun || os.Geteuid() != 0 {
		return
	}
	f, err := os.OpenFile(paths.LogPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), s)
}

func Info(f string, a ...any) {
	s := fmt.Sprintf(f, a...)
	fmt.Printf("%s[info]%s  %s\n", cB, C0, s)
	logfile("INFO  " + s)
}
func OK(f string, a ...any) {
	s := fmt.Sprintf(f, a...)
	fmt.Printf("%s[ ok ]%s  %s\n", CG, C0, s)
	logfile("OK    " + s)
}
func Warn(f string, a ...any) {
	s := fmt.Sprintf(f, a...)
	fmt.Fprintf(os.Stderr, "%s[warn]%s  %s\n", CY, C0, s)
	logfile("WARN  " + s)
	Warnings++
}
func Errl(f string, a ...any) {
	s := fmt.Sprintf(f, a...)
	fmt.Fprintf(os.Stderr, "%s[fail]%s  %s\n", CR, C0, s)
	logfile("ERROR " + s)
}
func Die(f string, a ...any) { Errl(f, a...); os.Exit(1) }
func Step(f string, a ...any) {
	s := fmt.Sprintf(f, a...)
	fmt.Printf("\n%s== %s%s\n", cB, s, C0)
	logfile("STEP  " + s)
}
func Dry(f string, a ...any) { fmt.Printf("%s[dry-run]%s %s\n", CY, C0, fmt.Sprintf(f, a...)) }

func Have(name string) bool { _, err := exec.LookPath(name); return err == nil }

// Run executes a command with output to the terminal (or prints it in dry-Run mode).
func Run(name string, args ...string) error {
	logfile("+ " + name + " " + strings.Join(args, " "))
	if runMode.dryRun {
		Dry("%s %s", name, strings.Join(args, " "))
		return nil
	}
	cmd := exec.Command(name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// RunEnv is run with extra environment variables.
func RunEnv(env []string, name string, args ...string) error {
	logfile("+ " + strings.Join(env, " ") + " " + name + " " + strings.Join(args, " "))
	if runMode.dryRun {
		Dry("%s %s %s", strings.Join(env, " "), name, strings.Join(args, " "))
		return nil
	}
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// Must runs a command and stops the tool on failure.
func Must(name string, args ...string) {
	if err := Run(name, args...); err != nil {
		Die("%s %s failed: %v", name, strings.Join(args, " "), err)
	}
}

// Out runs a read-only command and returns trimmed stdout ("" on error). Runs in dry-run too.
func Out(name string, args ...string) string {
	b, err := exec.Command(name, args...).Output()
	if err != nil {
		return strings.TrimSpace(string(b))
	}
	return strings.TrimSpace(string(b))
}

func Quiet(name string, args ...string) bool { return exec.Command(name, args...).Run() == nil }

// BuilderUser is the unprivileged user that ran sudo (used for builds), or "".
func BuilderUser() string {
	u := os.Getenv("SUDO_USER")
	if u == "" || u == "root" || !Quiet("id", u) {
		return ""
	}
	return u
}

// RunAsBuilderIn runs a command as the build user (BuilderUser, else root) in dir, with its output on the terminal.
// It returns the command line as run and the last lines of its output (for the error message when it fails).
func RunAsBuilderIn(dir string, env []string, name string, args ...string) (cmdline, tail string, err error) {
	argv := append([]string{name}, args...)
	if u := BuilderUser(); u != "" {
		argv = append(append([]string{"runuser", "-u", u, "--", "env"}, env...), argv...)
	}
	cmdline = strings.Join(argv, " ")
	logfile("+ (in " + dir + ") " + cmdline)
	if runMode.dryRun {
		Dry("(in %s) %s", dir, cmdline)
		return cmdline, "", nil
	}
	t := &tailBuf{max: 40}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	w := io.MultiWriter(os.Stdout, t) // one writer for both: exec copies them in one stream, in order
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, w, w
	err = cmd.Run()
	return cmdline, t.String(), err
}

// tailBuf keeps the last max lines written to it.
type tailBuf struct {
	mu    sync.Mutex
	max   int
	lines []string
	part  string
}

func (t *tailBuf) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	l := strings.Split(strings.ReplaceAll(t.part+string(p), "\r", "\n"), "\n")
	t.part = l[len(l)-1]
	for _, x := range l[:len(l)-1] {
		if strings.TrimSpace(x) != "" {
			t.lines = append(t.lines, x)
		}
	}
	if len(t.lines) > t.max {
		t.lines = t.lines[len(t.lines)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuf) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	l := t.lines
	if strings.TrimSpace(t.part) != "" {
		l = append(l, t.part)
	}
	return strings.Join(l, "\n")
}

func Confirm(q string) bool {
	if runMode.yes || runMode.dryRun {
		return true
	}
	fmt.Printf("%s [y/N] ", q)
	r, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	r = strings.TrimSpace(r)
	return strings.HasPrefix(strings.ToLower(r), "y")
}

func ReadLine(prompt string) string {
	fmt.Print(prompt)
	r, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(r)
}

func ReadSecret(prompt string) string {
	fmt.Print(prompt)
	if Have("stty") {
		c := exec.Command("stty", "-echo")
		c.Stdin = os.Stdin
		_ = c.Run()
		defer func() { c := exec.Command("stty", "echo"); c.Stdin = os.Stdin; _ = c.Run(); fmt.Println() }()
	}
	r, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(r)
}

func IsTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func NeedRoot(cmd string) {
	if os.Geteuid() != 0 {
		Die("run as root (sudo %s %s)", ProgName(), cmd)
	}
}

func ProgName() string { return filepath.Base(os.Args[0]) }

func FileExists(p string) bool { _, err := os.Stat(p); return err == nil }
func IsDir(p string) bool      { fi, err := os.Stat(p); return err == nil && fi.IsDir() }
func ReadFile(p string) string { b, _ := os.ReadFile(p); return string(b) }
func ReadTrim(p string) string { return strings.TrimSpace(ReadFile(p)) }

// WriteFile writes content to path when it differs, backing up the old file. mode e.g. 0644; owner "user:group" or "".
// It returns true when the content changed (also in dry-run mode).
func WriteFile(path, content string, mode os.FileMode, owner string) bool {
	if old, err := os.ReadFile(path); err == nil && string(old) == content {
		return false
	}
	if runMode.dryRun {
		Dry("write %s (mode %o)", path, mode)
		return true
	}
	if FileExists(path) {
		Backup(path)
	}
	EnsureDirQuiet(filepath.Dir(path), 0755)
	tmp := path + ".tmp-llmprov"
	if err := os.WriteFile(tmp, []byte(content), mode); err != nil {
		Die("cannot write %s: %v", path, err)
	}
	_ = os.Chmod(tmp, mode)
	if err := os.Rename(tmp, path); err != nil {
		Die("cannot write %s: %v", path, err)
	}
	if owner != "" {
		ChownName(path, owner)
	}
	logfile("wrote " + path)
	return true
}

// KeepBackups is how many backups of a file the tool keeps (the newest): the rollback_history setting (main sets it).
var KeepBackups = 5

// Backup copies a file to <file>.bak-llmprov-<time> before the tool changes it, records the copy in the state
// file and deletes the older copies beyond KeepBackups. Copies of that name that are not recorded yet (made by
// earlier versions) are recorded first, so they count too.
func Backup(path string) {
	if runMode.dryRun {
		return
	}
	b := path + ".bak-llmprov-" + time.Now().Format("20060102150405")
	if err := CopyFile(path, b); err != nil {
		Warn("cannot back up %s: %v", path, err)
		return
	}
	key := "backups:" + path
	var l []string
	_ = json.Unmarshal([]byte(StateGet(key)), &l)
	old, _ := filepath.Glob(path + ".bak-llmprov-*")
	l = append(l, old...)
	sort.Strings(l) // the time stamp sorts
	var keep []string
	for i, f := range l {
		if (i > 0 && f == l[i-1]) || !FileExists(f) {
			continue
		}
		keep = append(keep, f)
	}
	for len(keep) > KeepBackups {
		if err := os.Remove(keep[0]); err != nil && !os.IsNotExist(err) {
			Warn("cannot delete the old backup %s: %v", keep[0], err)
			break
		}
		logfile("deleted old backup " + keep[0])
		keep = keep[1:]
	}
	j, _ := json.Marshal(keep)
	StateSet(key, string(j))
}

func CopyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	fi, _ := os.Stat(src)
	return os.WriteFile(dst, b, fi.Mode().Perm())
}

func ChownName(path, owner string) {
	if owner == "" {
		return
	}
	_ = exec.Command("chown", owner, path).Run()
}

// EnsureDir creates missing directories with mode (and owner). Existing directories are NEVER changed;
// a differing mode is only reported.
func EnsureDir(mode os.FileMode, owner string, dirs ...string) {
	for _, d := range dirs {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			if fi.Mode().Perm() != mode {
				Info("%s exists with mode %o (left unchanged; this tool would use %o)", d, fi.Mode().Perm(), mode)
			}
			continue
		}
		if runMode.dryRun {
			Dry("create directory %s (mode %o)", d, mode)
			continue
		}
		EnsureDirQuiet(filepath.Dir(d), 0755)
		if err := os.Mkdir(d, mode); err != nil && !os.IsExist(err) {
			Die("cannot create %s: %v", d, err)
		}
		_ = os.Chmod(d, mode)
		ChownName(d, owner)
	}
}

// EnsureDirQuiet creates missing parents (0755) without touching existing ones.
func EnsureDirQuiet(d string, mode os.FileMode) {
	if IsDir(d) || d == "/" || d == "." {
		return
	}
	EnsureDirQuiet(filepath.Dir(d), mode)
	if err := os.Mkdir(d, mode); err == nil {
		_ = os.Chmod(d, mode)
	}
}

// MakeReadable gives everyone read access to the FILES below p (directories untouched).
func MakeReadable(paths ...string) {
	for _, p := range paths {
		if runMode.dryRun {
			Dry("make files below %s world-readable", p)
			continue
		}
		_ = filepath.Walk(p, func(f string, fi os.FileInfo, err error) error {
			if err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0444 != 0444 {
				_ = os.Chmod(f, fi.Mode().Perm()|0444)
			}
			return nil
		})
	}
}

// FreeGiB: free GiB on the filesystem holding p (walks up to an existing directory).
func FreeGiB(p string) int {
	for !IsDir(p) && p != "/" {
		p = filepath.Dir(p)
	}
	var s syscall.Statfs_t
	if syscall.Statfs(p, &s) != nil {
		return 0
	}
	return int(uint64(s.Bavail) * uint64(s.Bsize) / (1 << 30))
}

// DiskGiB returns the size and the free GiB of the filesystem holding p (walks up to an existing directory).
func DiskGiB(p string) (total, free int) {
	for !IsDir(p) && p != "/" {
		p = filepath.Dir(p)
	}
	var s syscall.Statfs_t
	if syscall.Statfs(p, &s) != nil {
		return 0, 0
	}
	return int(uint64(s.Blocks) * uint64(s.Bsize) / (1 << 30)), int(uint64(s.Bavail) * uint64(s.Bsize) / (1 << 30))
}

// ---- state file ---------------------------------------------------------------------------------------
// The state file (paths.StateFile, JSON) is written only by the tool: small values (StateGet / StateSet) and the
// settings of the last successful run (StateApplied / SetStateApplied), used to show what changed.

// StatePath is the state file; a variable so tests can use a temporary file.
var StatePath = paths.StateFile

type stateDoc struct {
	Values  map[string]string `json:"values"`
	Applied json.RawMessage   `json:"applied,omitempty"`
}

// parseState reads the state file text. An empty or missing file is an empty state; damaged JSON is an error.
func parseState(b []byte) (stateDoc, error) {
	var d stateDoc
	if len(strings.TrimSpace(string(b))) > 0 {
		if err := json.Unmarshal(b, &d); err != nil {
			return stateDoc{Values: map[string]string{}}, err
		}
	}
	if d.Values == nil {
		d.Values = map[string]string{}
	}
	return d, nil
}

// readState stops when the file is damaged: it records which models and files the tool owns, so carrying on with
// an empty state (and overwriting it at the next write) would leave files nobody can find or delete.
func readState() stateDoc {
	b, _ := os.ReadFile(StatePath)
	d, err := parseState(b)
	if err != nil {
		Die("%s is damaged (%v). It records which models and files this tool owns, so it is not reset automatically. Repair it, or move it away (models stay on disk, but the tool no longer knows them), then run again.", StatePath, err)
	}
	return d
}

func writeState(d stateDoc) {
	if runMode.dryRun {
		return
	}
	EnsureDirQuiet(filepath.Dir(StatePath), 0755)
	b, _ := json.MarshalIndent(d, "", "  ")
	tmp := StatePath + ".tmp"
	if os.WriteFile(tmp, append(b, '\n'), 0644) == nil {
		_ = os.Rename(tmp, StatePath)
	}
	stateCache.Lock()
	stateCache.path = "" // read again on the next StateGet
	stateCache.Unlock()
}

// StateGet returns a saved value ("" if none).
func StateGet(k string) string { return stateCached().Values[k] }

// stateCache is the parsed state file for the readers, kept while the file's path, size and modification time stay
// the same. The models menu asks for a value per row on every key (recordedDisk); the file has grown to a few hundred
// KB, and parsing it each time made a key take about 0.3 s. Writers parse the file again (readState).
var stateCache struct {
	sync.Mutex
	path  string
	size  int64
	mtime time.Time
	doc   stateDoc
}

func stateCached() stateDoc {
	st, err := os.Stat(StatePath)
	if err != nil {
		return readState()
	}
	stateCache.Lock()
	defer stateCache.Unlock()
	if stateCache.path == StatePath && stateCache.size == st.Size() && stateCache.mtime.Equal(st.ModTime()) {
		return stateCache.doc
	}
	d := readState()
	stateCache.path, stateCache.size, stateCache.mtime, stateCache.doc = StatePath, st.Size(), st.ModTime(), d
	return d
}

// StateSet saves a value (not in dry-run mode).
func StateSet(k, v string) {
	d := readState()
	d.Values[k] = v
	writeState(d)
}

// StateApplied returns the settings of the last successful run (JSON), or nil.
func StateApplied() []byte { return stateCached().Applied }

// SetStateApplied saves the settings of this run (JSON).
func SetStateApplied(b []byte) {
	d := readState()
	d.Applied = b
	writeState(d)
}

// ---- HTTP ---------------------------------------------------------------------------------------------
var httpClient = &http.Client{Timeout: 60 * time.Second}

func HTTPGet(url string, headers map[string]string) ([]byte, error) {
	b, wait, err := httpGetOnce(url, headers)
	if wait > 0 && wait <= rateLimitWaitMax { // rate limited (Hugging Face: 500 API requests per 5 minutes without a token): wait for the window, once
		time.Sleep(wait)
		b, _, err = httpGetOnce(url, headers)
	}
	if err != nil && wait > rateLimitWaitMax {
		err = fmt.Errorf("%v (rate limited: try again in %s, or set HF_TOKEN for Hugging Face's higher limit)", err, wait.Round(time.Second))
	}
	return b, err
}

// rateLimitWaitMax is the longest HTTPGet waits for a rate limit window before it gives up.
var rateLimitWaitMax = 60 * time.Second

// retryAfter is how long an HTTP 429 answer asks to wait: Retry-After (seconds), else the t= of Hugging Face's
// RateLimit header ("api";r=0;t=42); 0 when it says nothing (then 5 s).
func retryAfter(h http.Header) time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(h.Get("Retry-After"))); err == nil && n >= 0 {
		return time.Duration(n+1) * time.Second
	}
	for _, part := range strings.Split(h.Get("RateLimit"), ";") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(part), "t="); ok {
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				return time.Duration(n+1) * time.Second
			}
		}
	}
	return 5 * time.Second
}

// httpGetOnce is one GET; wait > 0 when the server answered 429 (how long it asks to wait).
func httpGetOnce(url string, headers map[string]string) ([]byte, time.Duration, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "llm-provisioner/"+Version)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusTooManyRequests {
		return b, retryAfter(resp.Header), fmt.Errorf("HTTP 429 from %s", url)
	}
	if resp.StatusCode >= 300 {
		return b, 0, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	return b, 0, err
}

// Download fetches url to dest with retries and resume (Range). Returns the sha256 of the file.
func Download(url, dest string, headers map[string]string) (string, error) {
	if runMode.dryRun {
		Dry("download %s -> %s", url, dest)
		return "", nil
	}
	EnsureDirQuiet(filepath.Dir(dest), 0755)
	part := dest + ".part"
	var lastErr error
	for attempt := 1; attempt <= 6; attempt++ {
		var off int64
		if fi, err := os.Stat(part); err == nil {
			off = fi.Size()
		}
		req, _ := http.NewRequest("GET", url, nil)
		req.Header.Set("User-Agent", "llm-provisioner/"+Version)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if off > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", off))
		}
		cl := &http.Client{Timeout: 0}
		resp, err := cl.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt*3) * time.Second)
			continue
		}
		flag := os.O_CREATE | os.O_WRONLY
		switch {
		case resp.StatusCode == 206:
			flag |= os.O_APPEND
		case resp.StatusCode == 200:
			flag |= os.O_TRUNC
			off = 0
		case resp.StatusCode == 416:
			resp.Body.Close()
			lastErr = nil
			goto done
		default:
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
			if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 {
				return "", lastErr
			}
			time.Sleep(time.Duration(attempt*3) * time.Second)
			continue
		}
		{
			f, err := os.OpenFile(part, flag, 0644)
			if err != nil {
				resp.Body.Close()
				return "", err
			}
			total := off + resp.ContentLength
			pw := &progress{name: filepath.Base(dest), done: off, total: total, last: time.Now()}
			_, err = io.Copy(io.MultiWriter(f, pw), resp.Body)
			resp.Body.Close()
			f.Close()
			pw.finish()
			if err != nil {
				lastErr = err
				time.Sleep(time.Duration(attempt*3) * time.Second)
				continue
			}
			lastErr = nil
		}
	done:
		if lastErr == nil {
			if err := os.Rename(part, dest); err != nil {
				return "", err
			}
			if fi, err := os.Stat(dest); err == nil && fi.Size() > 1<<30 {
				return "", nil // no checksum for model files: hashing 100 GB takes minutes and nobody reads it
			}
			return sha256File(dest)
		}
	}
	return "", lastErr
}

type progress struct {
	name        string
	done, total int64
	last        time.Time
}

func (p *progress) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	if time.Since(p.last) > 10*time.Second {
		p.last = time.Now()
		if p.total > 0 {
			fmt.Printf("    %s: %.1f / %.1f GB (%d%%)\n", p.name, float64(p.done)/1e9, float64(p.total)/1e9, p.done*100/p.total)
		} else {
			fmt.Printf("    %s: %.1f GB\n", p.name, float64(p.done)/1e9)
		}
	}
	return len(b), nil
}
func (p *progress) finish() {}

func sha256File(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ---- misc ---------------------------------------------------------------------------------------------
var numRe = regexp.MustCompile(`\d+|\D+`)

// versionLess compares version-like strings naturally (b12805 < b12900, 10.2 > 10.10 is false).
func versionLess(a, b string) bool {
	pa, pb := numRe.FindAllString(a, -1), numRe.FindAllString(b, -1)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		if ea == nil && eb == nil {
			return na < nb
		}
		return pa[i] < pb[i]
	}
	return len(pa) < len(pb)
}

// VersionLess reports whether version a is older than b.
func VersionLess(a, b string) bool { return versionLess(a, b) }

func SortVersions(v []string) { sort.Slice(v, func(i, j int) bool { return versionLess(v[i], v[j]) }) }

func Atoi(s string) int { n, _ := strconv.Atoi(strings.TrimSpace(s)); return n }

func Hostname() string {
	h, _ := os.Hostname()
	if f := Out("hostname", "-f"); f != "" {
		return f
	}
	return h
}

func Lines(s string) []string {
	var r []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			r = append(r, l)
		}
	}
	return r
}

func Indent(s, pre string) string {
	var b bytes.Buffer
	for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		b.WriteString(pre + l + "\n")
	}
	return b.String()
}

// runMode is how this run executes commands: set once by the command line (SetMode).
var runMode struct{ dryRun, yes bool }

// SetMode sets dry-run (print instead of change) and yes (do not ask) for this run.
func SetMode(dryRun, yes bool) { runMode.dryRun, runMode.yes = dryRun, yes }

// OSRelease reads /etc/os-release into a map (ID, ID_LIKE, VERSION_ID, ...).
func OSRelease() map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(ReadFile("/etc/os-release"), "\n") {
		p := strings.SplitN(l, "=", 2)
		if len(p) == 2 {
			m[p[0]] = strings.Trim(p[1], `"'`)
		}
	}
	return m
}

// StateRenameModels moves the per-model records (keys "<prefix>:<id>") of renamed models to their new id and drops
// the records of dropped models (their files stay on disk). A record that exists under the new id already is kept.
func StateRenameModels(prefixes []string, ren map[string]string, drop map[string]bool) {
	d := readState()
	changed := false
	for k, v := range d.Values {
		p, id, ok := strings.Cut(k, ":")
		if !ok || !ContainsStr(prefixes, p) {
			continue
		}
		if drop[id] {
			delete(d.Values, k)
			changed = true
			continue
		}
		if n, ok := ren[id]; ok && n != id {
			if _, has := d.Values[p+":"+n]; !has {
				d.Values[p+":"+n] = v
			}
			delete(d.Values, k)
			changed = true
		}
	}
	if changed {
		writeState(d)
	}
}

// StateValues returns the saved values whose key starts with prefix, keyed by the rest of the key.
func StateValues(prefix string) map[string]string {
	out := map[string]string{}
	for k, v := range readState().Values {
		if r, ok := strings.CutPrefix(k, prefix); ok {
			out[r] = v
		}
	}
	return out
}
