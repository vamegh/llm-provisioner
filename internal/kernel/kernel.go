// Package kernel sets the GPU memory module options and the kernel command line.
package kernel

import (
	"fmt"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/sys"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	markBegin    = "# BEGIN llm-provisioner (managed, do not edit between the markers)"
	markEnd      = "# END llm-provisioner"
	modprobeFile = "/etc/modprobe.d/90-llm-provisioner.conf"
)

var managedKeys = []string{"amd_iommu", "iommu", "amdgpu.gttsize", "amdgpu.runpm", "ttm.pages_limit", "ttm.page_pool_size"}

// Only the IOMMU setting goes on the kernel command line (it is not a module option).
func CmdlineParams(e *env.Env) []string {
	switch e.O.IOMMU {
	case "off":
		return []string{"amd_iommu=off"}
	case "pt":
		return []string{"iommu=pt"}
	}
	return nil
}

// GPU memory limit and power management as module options (modprobe.d + initramfs).
func ModprobeLines(e *env.Env) []string {
	pages := e.HW.GTT * 262144 // 4 KiB pages per GiB
	l := []string{fmt.Sprintf("options ttm pages_limit=%d page_pool_size=%d", pages, pages)}
	if e.HW.HaveDGPU {
		// an OcuLink/Thunderbolt GPU that is runtime-suspended (D3cold) never wakes up again
		l = append(l, "options amdgpu runpm=0")
	}
	return l
}

var conflictRe = regexp.MustCompile(`^\s*options\s+(ttm\s.*(pages_limit|page_pool_size)|amdgpu\s.*(gttsize|runpm))`)

func ModprobeApply(e *env.Env) {
	ml := ModprobeLines(e)
	var files []string
	for _, g := range []string{"/etc/modprobe.d/*.conf", "/usr/lib/modprobe.d/*.conf", "/lib/modprobe.d/*.conf"} {
		m, _ := filepath.Glob(g)
		files = append(files, m...)
	}
	for _, f := range files {
		if f == modprobeFile {
			continue
		}
		for n, l := range strings.Split(sys.ReadFile(f), "\n") {
			if conflictRe.MatchString(l) {
				sys.Die("conflicting module option, not touching it: %s:%d: %s  (remove it or move it into %s)", f, n+1, l, modprobeFile)
			}
		}
	}
	sys.Info("Module options in %s:", modprobeFile)
	for _, l := range ml {
		fmt.Println("    " + l)
	}
	content := fmt.Sprintf("# Managed by llm-provisioner. GPU memory limit: %d GiB (31457280 pages = 120 GiB).\n%s\n", e.HW.GTT, strings.Join(ml, "\n"))
	if sys.WriteFile(modprobeFile, content, 0644, "") {
		e.OS.RebuildInitramfs()
		e.RebootNeeded = true
	} else {
		sys.OK("module options already up to date")
	}
	cl := sys.ReadFile("/proc/cmdline")
	for _, k := range []string{"ttm.pages_limit", "ttm.page_pool_size", "amdgpu.gttsize", "amdgpu.runpm"} {
		if hasWord(cl, k) {
			sys.Warn("'%s' is on the running kernel command line and overrides the modprobe option. Remove it from your boot loader configuration.", k)
		}
	}
}

func hasWord(s, key string) bool {
	for _, t := range strings.Fields(s) {
		if t == key || strings.HasPrefix(t, key+"=") {
			return true
		}
	}
	return false
}

// mergeOpts removes managed keys from an option string and appends the new ones.
func mergeOpts(cur string, add []string) string {
	keys := map[string]bool{}
	for _, k := range managedKeys {
		keys[k] = true
	}
	var keep []string
	for _, t := range strings.Fields(cur) {
		if !keys[strings.SplitN(t, "=", 2)[0]] {
			keep = append(keep, t)
		}
	}
	return strings.Join(append(keep, add...), " ")
}

// removeBlock deletes the managed block from text; returns new text and the block found.
func removeBlock(text string) (string, string) {
	i := strings.Index(text, markBegin)
	if i < 0 {
		return text, ""
	}
	j := strings.Index(text[i:], markEnd)
	if j < 0 {
		return text, ""
	}
	end := i + j + len(markEnd)
	block := text[i:end]
	if end < len(text) && text[end] == '\n' {
		end++
	}
	return text[:i] + text[end:], block
}

func backup(e *env.Env, f string) {
	if e.O.DryRun {
		sys.Dry("backup %s", f)
		return
	}
	_ = sys.CopyFile(f, f+".bak-llmprov-"+time.Now().Format("20060102150405"))
}

func writeRaw(e *env.Env, f, content string) {
	if e.O.DryRun {
		sys.Dry("write %s", f)
		return
	}
	fi, err := os.Stat(f)
	mode := os.FileMode(0644)
	if err == nil {
		mode = fi.Mode().Perm()
	}
	if err := os.WriteFile(f, []byte(content), mode); err != nil {
		sys.Die("cannot write %s: %v", f, err)
	}
}

func CmdlineApply(e *env.Env) {
	p := CmdlineParams(e)
	ps := strings.Join(p, " ")
	if len(p) == 0 {
		sys.Info("no kernel command-line parameters needed (--iommu default)")
		if e.HW.Bootloader == "grub" {
			t := sys.ReadFile("/etc/default/grub")
			if nt, blk := removeBlock(t); blk != "" {
				backup(e, "/etc/default/grub")
				writeRaw(e, "/etc/default/grub", nt)
				grubUpdate()
				e.RebootNeeded = true
			}
		}
		return
	}
	sys.Info("Kernel command line: %s", ps)
	if e.O.SkipCmdline {
		sys.Warn("skip_cmdline is set: not touching the boot loader. Add these to your kernel command line yourself:")
		fmt.Println("    " + ps)
		return
	}
	changed := false
	switch e.HW.Bootloader {
	case "grub":
		block := markBegin + "\nGRUB_CMDLINE_LINUX_DEFAULT=\"$GRUB_CMDLINE_LINUX_DEFAULT " + ps + "\"\n" + markEnd
		f := "/etc/default/grub"
		t := sys.ReadFile(f)
		nt, cur := removeBlock(t)
		if cur == block {
			sys.OK("GRUB already has the managed block")
			break
		}
		backup(e, f)
		if e.O.DryRun {
			sys.Dry("append managed block to %s:\n%s", f, block)
		} else {
			writeRaw(e, f, strings.TrimRight(nt, "\n")+"\n\n"+block+"\n")
		}
		grubUpdate()
		changed = true
	case "sdboot-manage":
		f := "/etc/sdboot-manage.conf"
		re := regexp.MustCompile(`(?m)^LINUX_OPTIONS *= *"(.*)".*$`)
		t := sys.ReadFile(f)
		cur := ""
		if m := re.FindAllStringSubmatch(t, -1); len(m) > 0 {
			cur = m[len(m)-1][1]
		}
		nw := mergeOpts(cur, p)
		if cur == nw {
			sys.OK("sdboot-manage already has the parameters")
			break
		}
		backup(e, f)
		line := `LINUX_OPTIONS="` + nw + `"`
		if re.MatchString(t) {
			t = re.ReplaceAllLiteralString(t, line)
		} else {
			t = strings.TrimRight(t, "\n") + "\n" + line + "\n"
		}
		writeRaw(e, f, t)
		sys.Must("sdboot-manage", "gen")
		changed = true
	case "limine":
		f := "/etc/default/limine"
		block := markBegin + "\nKERNEL_CMDLINE[default]+=\" " + ps + "\"\n" + markEnd
		nt, cur := removeBlock(sys.ReadFile(f))
		if cur == block {
			sys.OK("Limine already has the managed block")
			break
		}
		if sys.FileExists(f) {
			backup(e, f)
		}
		writeRaw(e, f, strings.TrimRight(nt, "\n")+"\n\n"+block+"\n")
		if sys.Have("limine-update") {
			sys.Must("limine-update")
		} else {
			sys.Warn("limine-update not found: regenerate your Limine entries")
		}
		changed = true
		sys.Warn("Limine support is best effort and untested; check /boot/limine.conf after the run.")
	case "refind":
		f := "/boot/refind_linux.conf"
		re := regexp.MustCompile(`^(\s*"[^"]*"\s+")([^"]*)(".*)$`)
		var outl []string
		for _, l := range strings.Split(sys.ReadFile(f), "\n") {
			if m := re.FindStringSubmatch(l); m != nil {
				l = m[1] + mergeOpts(m[2], p) + m[3]
			}
			outl = append(outl, l)
		}
		nw := strings.Join(outl, "\n")
		if nw == sys.ReadFile(f) {
			sys.OK("rEFInd already has the parameters")
			break
		}
		backup(e, f)
		writeRaw(e, f, nw)
		changed = true
		sys.Warn("rEFInd support is best effort and untested.")
	case "kernel-cmdline":
		f := "/etc/kernel/cmdline"
		cur := sys.ReadTrim(f)
		nw := mergeOpts(cur, p)
		if cur == nw {
			sys.OK("/etc/kernel/cmdline already up to date")
			break
		}
		backup(e, f)
		writeRaw(e, f, nw+"\n")
		sys.Warn("/etc/kernel/cmdline changed: regenerate your boot entries (reinstall the kernel or run your UKI/loader tool).")
		changed = true
	default:
		sys.Warn("Boot loader not recognised (%s). Add this to your kernel command line manually:", e.HW.Bootloader)
		fmt.Println("    " + ps)
		return
	}
	if changed {
		e.RebootNeeded = true
	}
	// Parameters already in a hand-written GRUB line would be overridden or duplicated.
	inBlock := false
	for _, l := range strings.Split(sys.ReadFile("/etc/default/grub"), "\n") {
		switch { // the tool's own block is not an "old copy"
		case strings.HasPrefix(l, markBegin):
			inBlock = true
			continue
		case strings.HasPrefix(l, markEnd):
			inBlock = false
			continue
		case inBlock:
			continue
		}
		if strings.HasPrefix(l, "GRUB_CMDLINE_LINUX") {
			for _, k := range managedKeys {
				if hasWord(strings.Trim(strings.SplitN(l, "=", 2)[1], `"`), k) {
					sys.Warn("/etc/default/grub already contains '%s' outside the block this tool manages; remove it there so the two do not conflict.", k)
				}
			}
		}
	}
}

func grubUpdate() {
	switch {
	case sys.Have("update-grub"):
		sys.Must("update-grub")
	case sys.IsDir("/boot/grub"):
		sys.Must("grub-mkconfig", "-o", "/boot/grub/grub.cfg")
	default:
		sys.Warn("no /boot/grub: run grub-mkconfig -o <your grub.cfg> yourself")
	}
}

// CmdlineMissing lists wanted parameters missing from the running kernel.
func CmdlineMissing(e *env.Env) []string {
	cl := strings.Fields(sys.ReadFile("/proc/cmdline"))
	var miss []string
	for _, p := range CmdlineParams(e) {
		found := false
		for _, t := range cl {
			if t == p {
				found = true
			}
		}
		if !found {
			miss = append(miss, p)
		}
	}
	return miss
}
