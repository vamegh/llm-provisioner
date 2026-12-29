// Package rollback is `llm-provision rollback`: going back to an earlier llama.cpp build, Lemonade version or copy of
// a configuration file. The history is what the tool keeps anyway: the llama.cpp builds in /opt, the Lemonade
// packages setup saves before it installs a newer one, and the backups of the configuration files. Each is capped
// at the rollback_history setting (the oldest are deleted). Core system parts (kernel, apt packages, ROCm) have no
// rollback: apt cannot undo them cleanly.
package rollback

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/sys"
)

// Dir holds the saved Lemonade packages: lemonade/<version>/ with the package file and a copy of Lemonade's state
// files (config.json, user_models.json, recipe_options.json) as they were while that version ran.
const Dir = paths.StateDir + "/rollback"

// lemonadeDir is where the Lemonade versions are kept.
const lemonadeDir = Dir + "/lemonade"

// lemonadeStateFiles are Lemonade's files that a newer version may migrate: they go back with the version.
var lemonadeStateFiles = []string{"config.json", "user_models.json", "recipe_options.json"}

// ConfigFiles are the configuration files the rollback menu offers (their backups are made by sys.Backup whenever
// the tool writes them). System files the tool also backs up (fstab, modprobe, boot loader) are not offered: they are
// core system parts.
var ConfigFiles = []string{
	paths.ConfigFile,
	paths.LemonadeConfig,
	paths.LemonadeRecipes,
	paths.LemonadeState + "/user_models.json",
	paths.LemonadeEnv,
}

// Kind of an entry.
const (
	KindLlama    = "llama.cpp"
	KindLemonade = "Lemonade"
	KindConfig   = "config"
)

// Entry is one thing the menu can go back to.
type Entry struct {
	Kind   string
	Label  string    // what the menu shows: the build tag, the version, the backup time
	Path   string    // the build folder, the version folder, the backup file
	Target string    // KindConfig: the file the backup restores
	Time   time.Time // when it was made (newest first in the menu)
	Active bool      // the build / version in use (nothing to roll back to)
}

// LlamaEntries lists the kept llama.cpp builds (/opt/llama.cpp-<tag>), newest first; the one /opt/llama.cpp points
// at is Active.
func LlamaEntries() []Entry {
	builds, _ := filepath.Glob("/opt/llama.cpp-b*")
	active, _ := filepath.EvalSymlinks(paths.LlamaLink)
	var l []Entry
	for _, b := range builds {
		if !sys.IsDir(b) {
			continue
		}
		fi, _ := os.Stat(b)
		r, _ := filepath.EvalSymlinks(b)
		l = append(l, Entry{Kind: KindLlama, Label: strings.TrimPrefix(filepath.Base(b), "llama.cpp-"), Path: b,
			Time: fi.ModTime(), Active: r == active})
	}
	sort.Slice(l, func(i, j int) bool { return sys.VersionLess(l[j].Label, l[i].Label) })
	return l
}

// LemonadeEntries lists the saved Lemonade versions, newest first; the installed one is Active.
func LemonadeEntries() []Entry {
	inst := installedLemonade()
	dirs, _ := filepath.Glob(lemonadeDir + "/*")
	var l []Entry
	for _, d := range dirs {
		if packageFile(d) == "" {
			continue
		}
		fi, _ := os.Stat(d)
		v := filepath.Base(d)
		l = append(l, Entry{Kind: KindLemonade, Label: v, Path: d, Time: fi.ModTime(), Active: sameVersion(v, inst)})
	}
	sort.Slice(l, func(i, j int) bool { return sys.VersionLess(l[j].Label, l[i].Label) })
	return l
}

// ConfigEntries lists the backups of the configuration files, newest first per file.
func ConfigEntries() []Entry {
	var l []Entry
	for _, f := range ConfigFiles {
		baks, _ := filepath.Glob(f + ".bak-llmprov-*")
		sort.Sort(sort.Reverse(sort.StringSlice(baks))) // the time stamp sorts
		for _, b := range baks {
			ts := strings.TrimPrefix(b, f+".bak-llmprov-")
			t, err := time.ParseInLocation("20060102150405", ts, time.Local)
			if err != nil {
				continue
			}
			l = append(l, Entry{Kind: KindConfig, Label: t.Format("2006-01-02 15:04:05"), Path: b, Target: f, Time: t})
		}
	}
	return l
}

// installedLemonade is the installed Lemonade package version ("" when unknown).
func installedLemonade() string {
	if sys.Have("dpkg-query") {
		return sys.Out("dpkg-query", "-W", "-f=${Version}", "lemonade-server")
	}
	if sys.Have("pacman") {
		f := strings.Fields(sys.Out("pacman", "-Q", "lemonade-server"))
		if len(f) == 2 {
			return f[1]
		}
	}
	return ""
}

// debSuffix is the Debian packaging suffix sameVersion strips: 2026.50.10-debian13 and 2026.50.10 are the same release.
var debSuffix = regexp.MustCompile(`[-~+].*$`)

func sameVersion(a, b string) bool {
	return a != "" && b != "" && debSuffix.ReplaceAllString(a, "") == debSuffix.ReplaceAllString(b, "")
}

// packageFile is the Lemonade package kept in a version folder ("" when there is none).
func packageFile(dir string) string {
	for _, pat := range []string{"*.deb", "*.pkg.tar.*"} {
		if m, _ := filepath.Glob(filepath.Join(dir, pat)); len(m) > 0 {
			return m[0]
		}
	}
	return ""
}

// SaveLemonade keeps a Lemonade package and Lemonade's state files under its version, then deletes the oldest
// versions beyond keep (never the installed one). Setup calls it with the package of the version that is about to
// be replaced, before it installs the newer one, so the state files are the ones that version wrote.
func SaveLemonade(version, pkg string, keep int) {
	if version == "" || pkg == "" || !sys.FileExists(pkg) {
		return
	}
	d := filepath.Join(lemonadeDir, debSuffix.ReplaceAllString(version, ""))
	sys.EnsureDirQuiet(d, 0700)
	dst := filepath.Join(d, filepath.Base(pkg))
	if !sys.FileExists(dst) {
		if err := sys.CopyFile(pkg, dst); err != nil {
			sys.Warn("cannot keep %s for rollback: %v", pkg, err)
			return
		}
	}
	for _, f := range lemonadeStateFiles {
		if src := filepath.Join(paths.LemonadeState, f); sys.FileExists(src) {
			_ = sys.CopyFile(src, filepath.Join(d, f))
		}
	}
	_ = os.Chtimes(d, time.Now(), time.Now())
	sys.OK("Lemonade %s kept for rollback (%s)", version, d)
	PruneLemonade(keep)
}

// PruneLemonade deletes the oldest saved Lemonade versions beyond keep. The installed version is never deleted.
func PruneLemonade(keep int) {
	l := LemonadeEntries()
	for _, old := range pruneList(l, keep) {
		sys.Info("removing the old Lemonade version %s kept for rollback", old.Label)
		_ = os.RemoveAll(old.Path)
	}
}

// pruneList is what goes beyond keep (l newest first): the oldest first, never the active one. keep < 1 = no limit.
func pruneList(l []Entry, keep int) []Entry {
	if keep < 1 {
		return nil
	}
	var out []Entry
	n := len(l)
	for i := len(l) - 1; i >= 0 && n > keep; i-- {
		if l[i].Active {
			continue
		}
		out = append(out, l[i])
		n--
	}
	return out
}

// KeepInstalled keeps the installed Lemonade version for rollback before setup replaces it: its package (downloaded
// again from its GitHub release when the tool did not keep it, as for versions installed before rollback existed)
// and its state files.
func KeepInstalled(version string, keep int) {
	if version == "" {
		return
	}
	pkg := CurrentPackage(version)
	tmp := ""
	if pkg == "" && sys.Have("dpkg-query") {
		tmp = FetchLemonadeDeb(version, "/var/tmp")
		pkg = tmp
	}
	if pkg == "" {
		sys.Warn("Lemonade %s cannot be kept for rollback (no package file found)", version)
		return
	}
	SaveLemonade(version, pkg, keep)
	if tmp != "" {
		os.Remove(tmp)
	}
}

// FetchLemonadeDeb downloads the Debian package of a Lemonade release into dir (for the version that was installed
// before the tool kept packages) and returns its path, or "" when the release has none.
func FetchLemonadeDeb(version, dir string) string {
	v := debSuffix.ReplaceAllString(version, "")
	b, err := sys.HTTPGet("https://api.github.com/repos/lemonade-sdk/lemonade/releases/tags/v"+v, nil)
	if err != nil {
		sys.Warn("cannot fetch the Lemonade %s release for rollback: %v", v, err)
		return ""
	}
	var r struct {
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if json.Unmarshal(b, &r) != nil {
		return ""
	}
	for _, a := range r.Assets {
		if strings.HasPrefix(a.Name, "lemonade-server_") && strings.HasSuffix(a.Name, "-debian13_amd64.deb") {
			f := filepath.Join(dir, a.Name)
			if _, err := sys.Download(a.URL, f, nil); err != nil {
				sys.Warn("cannot download %s for rollback: %v", a.Name, err)
				return ""
			}
			return f
		}
	}
	return ""
}

// Restore goes back to an entry. It returns a short description of what was done.
func Restore(e Entry) (string, error) {
	switch e.Kind {
	case KindLlama:
		return restoreLlama(e)
	case KindLemonade:
		return restoreLemonade(e)
	case KindConfig:
		return restoreConfig(e)
	}
	return "", fmt.Errorf("unknown entry kind %q", e.Kind)
}

// restoreLlama points /opt/llama.cpp at the build and restarts Lemonade so the models use it.
func restoreLlama(e Entry) (string, error) {
	if e.Active {
		return "", fmt.Errorf("%s is the build in use", e.Label)
	}
	if !sys.FileExists(filepath.Join(e.Path, "llama-server")) {
		return "", fmt.Errorf("%s has no llama-server", e.Path)
	}
	if err := sys.Run("ln", "-sfn", e.Path, paths.LlamaLink); err != nil {
		return "", fmt.Errorf("cannot point %s at %s: %v", paths.LlamaLink, e.Path, err)
	}
	sys.StateSet("llamacpp_tag", e.Label)
	if err := restartLemonade(); err != nil {
		return "", err
	}
	return fmt.Sprintf("llama.cpp %s is active again (%s); Lemonade restarted", e.Label, paths.LlamaLink), nil
}

// restoreLemonade installs the saved package (a downgrade) and puts back the state files of that version.
func restoreLemonade(e Entry) (string, error) {
	if e.Active {
		return "", fmt.Errorf("Lemonade %s is installed", e.Label)
	}
	pkg := packageFile(e.Path)
	if pkg == "" {
		return "", fmt.Errorf("no package in %s", e.Path)
	}
	// keep the version being replaced, so this can be undone
	if cur := installedLemonade(); cur != "" && CurrentPackage(cur) != "" {
		SaveLemonade(cur, CurrentPackage(cur), 0)
	}
	_ = sys.Run("systemctl", "stop", "lemond")
	var err error
	if strings.HasSuffix(pkg, ".deb") {
		err = sys.RunEnv([]string{"DEBIAN_FRONTEND=noninteractive"}, "apt-get", "install", "-y", "--allow-downgrades",
			"-o", "Dpkg::Options::=--force-confold", pkg)
	} else {
		err = sys.Run("pacman", "-U", "--noconfirm", pkg)
	}
	if err != nil {
		_ = sys.Run("systemctl", "start", "lemond")
		return "", fmt.Errorf("installing %s failed: %v", filepath.Base(pkg), err)
	}
	for _, f := range lemonadeStateFiles {
		if src := filepath.Join(e.Path, f); sys.FileExists(src) {
			dst := filepath.Join(paths.LemonadeState, f)
			if sys.FileExists(dst) {
				sys.Backup(dst)
			}
			if err := sys.CopyFile(src, dst); err != nil {
				sys.Warn("cannot restore %s: %v", dst, err)
			}
			sys.ChownName(dst, "lemonade:lemonade")
		}
	}
	if err := restartLemonade(); err != nil {
		return "", err
	}
	return fmt.Sprintf("Lemonade %s is installed again with its settings; its container engines are the versions it pins", e.Label), nil
}

// CurrentPackage is the kept package of the installed version ("" when it was not kept).
func CurrentPackage(version string) string {
	return packageFile(filepath.Join(lemonadeDir, debSuffix.ReplaceAllString(version, "")))
}

// restoreConfig copies a backup over its file (backing up the current file first, so this can be undone too).
func restoreConfig(e Entry) (string, error) {
	if !sys.FileExists(e.Path) {
		return "", fmt.Errorf("%s is gone", e.Path)
	}
	fi, err := os.Stat(e.Target)
	if err == nil {
		sys.Backup(e.Target)
	}
	b, err := os.ReadFile(e.Path)
	if err != nil {
		return "", err
	}
	mode := os.FileMode(0644)
	if fi != nil {
		mode = fi.Mode().Perm()
	}
	if err := os.WriteFile(e.Target, b, mode); err != nil {
		return "", err
	}
	if strings.HasPrefix(e.Target, paths.LemonadeState) || e.Target == paths.LemonadeEnv {
		if strings.HasPrefix(e.Target, paths.LemonadeState) {
			sys.ChownName(e.Target, "lemonade:lemonade")
		}
		if err := restartLemonade(); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s restored from %s; Lemonade restarted", e.Target, e.Label), nil
	}
	return fmt.Sprintf("%s restored from %s. Apply it: sudo llm-provision setup --apply and models --apply", e.Target, e.Label), nil
}

// restartLemonade restarts lemond and llm-helper (the helper re-pins the models after the restart).
func restartLemonade() error {
	if out, err := exec.Command("systemctl", "restart", "lemond").CombinedOutput(); err != nil {
		return fmt.Errorf("restarting lemond failed: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if sys.Quiet("systemctl", "is-enabled", "--quiet", "llm-helper") {
		_ = sys.Run("systemctl", "restart", "llm-helper")
	}
	return nil
}
