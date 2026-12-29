// Package platform holds the distribution-specific steps (Debian 13, CachyOS).
package platform

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"llm-provisioner/internal/config"
	"llm-provisioner/internal/hw"
	"llm-provisioner/internal/rollback"
	"llm-provisioner/internal/sys"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

type Distro interface {
	Label() string
	Preflight()
	PkgInstall(pkgs ...string)
	PkgInstalled(p string) bool
	PrepareRepos()
	InstallBase()
	InstallKernelStack()
	InstallROCm() (rebuildLlama bool)
	InstallLemonade() (changed bool)
	SystemUpdate()
	RebootNeeded() bool
	RebuildInitramfs()
	LlamaCppAlt() (llamaServer string)
	ZramSetup()
}

// Pick returns the implementation for the running distribution.
func Pick(o *config.Options, h *hw.Machine) Distro {
	r := sys.OSRelease()
	id, like := r["ID"], r["ID_LIKE"]
	switch {
	case id == "debian" || strings.Contains(" "+like+" ", " debian "):
		return &Debian{O: o, HW: h}
	case id == "cachyos" || id == "arch" || strings.Contains(" "+like+" ", " arch "):
		return &CachyOS{O: o, HW: h}
	default:
		sys.Die("unsupported distribution '%s': this tool supports Debian 13 and CachyOS/Arch", id)
	}
	return nil
}

func preflightCommon(h *hw.Machine) {
	if h.Arch != "x86_64" {
		sys.Die("x86_64 only (found %s)", h.Arch)
	}
}

// ==== Debian 13 ==========================================================================================
// Debian implements Distro for Debian 13.
type Debian struct {
	O  *config.Options
	HW *hw.Machine
}

const (
	amdROCmList    = "/etc/apt/sources.list.d/amdrocm.list"
	amdROCmKeyring = "/etc/apt/keyrings/amdrocm.gpg"
	amdROCmURL     = "https://stable.repo.amd.com/rocm/core/packages/debian13"
	amdROCmKeyURL  = "https://stable.repo.amd.com/rocm/gpg/packages.gpg"
	backportsLine  = "deb http://deb.debian.org/debian trixie-backports main contrib non-free non-free-firmware\n"
)

func rocmKeyFpr() string {
	if v := os.Getenv("ROCM_KEY_FPR"); v != "" {
		return strings.ToUpper(v)
	}
	return "D0F004A0025A1145C7807FCD0701EAC4D5E02107" // the fingerprint of the key AMD serves
}

var AptEnv = []string{"DEBIAN_FRONTEND=noninteractive"}

func (d Debian) Label() string { return "Debian 13 (trixie)" }
func (d Debian) Preflight() {
	if d.HW.OSID == "debian" && d.HW.OSVersion != "13" {
		sys.Die("this tool targets Debian 13 (trixie); found %s %s.", d.HW.OSID, d.HW.OSVersion)
	}
	preflightCommon(d.HW)
	if !sys.Have("apt-get") {
		sys.Die("apt-get not found")
	}
}

// PkgInstall installs packages. Outside an update (setup Apply) installed packages are left at their version
// (apt-get install would upgrade them).
func (d Debian) PkgInstall(p ...string) {
	if !d.O.Updating {
		p = missingPkgs(d.PkgInstalled, p)
		if len(p) == 0 {
			return
		}
	}
	if err := sys.RunEnv(AptEnv, "apt-get", append([]string{"install", "-y"}, p...)...); err != nil {
		sys.Die("apt-get install %s failed", strings.Join(p, " "))
	}
}
func (d Debian) PkgInstalled(p string) bool { return sys.Quiet("dpkg", "-s", p) }

// missingPkgs are the packages of p that are not installed.
func missingPkgs(installed func(string) bool, p []string) []string {
	var out []string
	for _, x := range p {
		if !installed(x) {
			out = append(out, x)
		}
	}
	return out
}

func backportsEnabled() bool {
	files := []string{"/etc/apt/sources.list"}
	m, _ := filepath.Glob("/etc/apt/sources.list.d/*")
	files = append(files, m...)
	for _, f := range files {
		for _, l := range strings.Split(sys.ReadFile(f), "\n") {
			l = strings.TrimSpace(l)
			if !strings.HasPrefix(l, "#") && strings.Contains(l, "trixie-backports") {
				return true
			}
		}
	}
	return false
}

func aptUpdate() {
	if err := sys.RunEnv(AptEnv, "apt-get", "update", "-qq"); err != nil {
		sys.Die("apt-get update failed")
	}
}

func (d Debian) PrepareRepos() {
	sys.Step("Package sources")
	aptUpdate()
	d.PkgInstall("ca-certificates")
	if d.O.KernelUpgrade {
		if !backportsEnabled() {
			sys.Info("enabling trixie-backports")
			sys.WriteFile("/etc/apt/sources.list.d/backports.list", backportsLine, 0644, "")
		} else {
			sys.OK("trixie-backports already enabled")
		}
		sys.WriteFile("/etc/apt/preferences.d/90-llm-provisioner", `# Managed by llm-provisioner. Newest kernel, Mesa and AMD GPU firmware from trixie-backports; everything else stays on stable.
Package: linux-image-amd64 linux-headers-amd64 linux-image-* linux-headers-* linux-libc-dev linux-base* linux-binary* linux-modules* linux-kbuild* firmware-amd-graphics mesa-* libgl1-mesa-dri libglx-mesa0 libegl-mesa0 libgbm1
Pin: release n=trixie-backports
Pin-Priority: 600

# linux-firmware 20251125 breaks ROCm on gfx1151 (reported on Strix Halo); never install that exact release.
Package: firmware-amd-graphics
Pin: version 20251125*
Pin-Priority: -1
`, 0644, "")
	}
	if d.O.ROCm {
		sys.EnsureDir(0755, "", "/etc/apt/keyrings")
		if d.O.DryRun {
			sys.Dry("fetch %s, verify fingerprint %s, install as %s", amdROCmKeyURL, rocmKeyFpr(), amdROCmKeyring)
		} else {
			raw, err := sys.HTTPGet(amdROCmKeyURL, nil)
			if err != nil {
				sys.Die("could not download AMD's ROCm key from %s: %v", amdROCmKeyURL, err)
			}
			bin, err := dearmor(raw)
			if err != nil {
				sys.Die("AMD ROCm key: %v", err)
			}
			fpr, err := pgpFingerprint(bin)
			if err != nil {
				sys.Die("AMD ROCm key: %v", err)
			}
			if fpr != rocmKeyFpr() {
				sys.Die("AMD ROCm key fingerprint is %s, expected %s. Not installing it. Check https://rocm.docs.amd.com and set ROCM_KEY_FPR if AMD rotated the key.", fpr, rocmKeyFpr())
			}
			sys.OK("AMD ROCm key fingerprint verified (%s)", fpr)
			sys.WriteFile(amdROCmKeyring, string(bin), 0644, "")
		}
		sys.WriteFile(amdROCmList, fmt.Sprintf("deb [arch=amd64 signed-by=%s] %s stable main\n", amdROCmKeyring, amdROCmURL), 0644, "")
	}
	aptUpdate()
}

// dearmor turns an ASCII-armored OpenPGP block into binary (binary input is returned as is).
func dearmor(b []byte) ([]byte, error) {
	s := string(b)
	if !strings.Contains(s, "-----BEGIN PGP") {
		return b, nil
	}
	var body []string
	in := false
	pastHeaders := false
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimRight(l, "\r")
		if strings.HasPrefix(l, "-----BEGIN PGP") {
			in = true
			continue
		}
		if strings.HasPrefix(l, "-----END PGP") {
			break
		}
		if !in {
			continue
		}
		if !pastHeaders {
			if l == "" {
				pastHeaders = true
			} else if !strings.Contains(l, ":") {
				pastHeaders = true
				body = append(body, l)
			}
			continue
		}
		if strings.HasPrefix(l, "=") { // checksum line
			continue
		}
		body = append(body, l)
	}
	return base64.StdEncoding.DecodeString(strings.Join(body, ""))
}

// pgpFingerprint returns the v4 fingerprint of the first public-key packet.
func pgpFingerprint(b []byte) (string, error) {
	if len(b) < 2 || b[0]&0x80 == 0 {
		return "", fmt.Errorf("not an OpenPGP packet")
	}
	var tag int
	var body []byte
	if b[0]&0x40 != 0 { // new format
		tag = int(b[0] & 0x3f)
		l, n := 0, 0
		switch o := b[1]; {
		case o < 192:
			l, n = int(o), 1
		case o < 224:
			l, n = (int(o)-192)<<8+int(b[2])+192, 2
		case o == 255:
			l, n = int(b[2])<<24|int(b[3])<<16|int(b[4])<<8|int(b[5]), 5
		default:
			return "", fmt.Errorf("partial packet length not supported")
		}
		body = b[1+n : 1+n+l]
	} else { // old format
		tag = int(b[0]>>2) & 0x0f
		var l, n int
		switch b[0] & 3 {
		case 0:
			l, n = int(b[1]), 1
		case 1:
			l, n = int(b[1])<<8|int(b[2]), 2
		case 2:
			l, n = int(b[1])<<24|int(b[2])<<16|int(b[3])<<8|int(b[4]), 4
		default:
			return "", fmt.Errorf("indeterminate packet length")
		}
		body = b[1+n : 1+n+l]
	}
	if tag != 6 {
		return "", fmt.Errorf("first packet is not a public key (tag %d)", tag)
	}
	if len(body) == 0 || body[0] != 4 {
		return "", fmt.Errorf("only v4 keys are supported")
	}
	h := sha1.New()
	h.Write([]byte{0x99, byte(len(body) >> 8), byte(len(body))})
	h.Write(body)
	return strings.ToUpper(hex.EncodeToString(h.Sum(nil))), nil
}

func (d Debian) InstallBase() {
	sys.Step("Base packages")
	d.PkgInstall("build-essential", "cmake", "ninja-build", "git", "ca-certificates", "pkg-config", "patchelf",
		"openssl", "libssl-dev", "libcurl4-openssl-dev", "libvulkan-dev", "glslc", "spirv-headers", "vulkan-tools",
		"pciutils", "usbutils", "rsync", "fdisk", "e2fsprogs", "util-linux", "nftables")
}

func (d Debian) InstallKernelStack() {
	if !d.O.KernelUpgrade {
		sys.Info("--no-kernel-upgrade: keeping the distro kernel, Mesa and firmware")
		return
	}
	sys.Step("Kernel, Mesa and GPU firmware (trixie-backports)")
	if v := sys.Out("dpkg-query", "-W", "-f=${Version}", "linux-image-amd64"); !d.O.Updating && strings.Contains(v, "bpo") {
		sys.OK("backports kernel %s installed (newer ones: setup --update)", v)
		return
	}
	if err := sys.RunEnv(AptEnv, "apt-get", "install", "-y", "-t", "trixie-backports",
		"linux-image-amd64", "linux-headers-amd64", "firmware-amd-graphics",
		"mesa-vulkan-drivers", "libgl1-mesa-dri", "libglx-mesa0", "libegl-mesa0", "libgbm1", "mesa-libgallium", "mesa-va-drivers"); err != nil {
		sys.Die("installing the backports kernel stack failed")
	}
	if d.PkgInstalled("amdgpu-dkms") {
		sys.Warn("amdgpu-dkms is installed. It shadows the in-kernel driver and breaks ROCm on Strix Halo: apt remove --purge amdgpu-dkms")
	}
	if !d.O.DryRun && strings.HasPrefix(sys.Out("dpkg-query", "-W", "-f=${Version}", "firmware-amd-graphics"), "20251125") {
		sys.Warn("firmware-amd-graphics 20251125 is installed (breaks ROCm on gfx1151). Upgrade it.")
	}
}

var rocmPkgRe = regexp.MustCompile(`^amdrocm-core-sdk(\d+\.\d+)-gfx1151$`)

func rocmLatestSeries() string {
	var s []string
	for _, l := range sys.Lines(sys.Out("apt-cache", "pkgnames", "amdrocm-core-sdk")) {
		if m := rocmPkgRe.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			s = append(s, m[1])
		}
	}
	if len(s) == 0 {
		return ""
	}
	sys.SortVersions(s)
	return s[len(s)-1]
}

func rocmSeriesInstalled() string {
	var s []string
	for _, l := range sys.Lines(sys.Out("dpkg-query", "-W", "-f=${Package} ${Status}\n", "amdrocm-core-sdk*-gfx1151")) {
		f := strings.Fields(l)
		if len(f) > 1 && strings.Contains(l, "installed") && !strings.Contains(l, "not-installed") {
			if m := rocmPkgRe.FindStringSubmatch(f[0]); m != nil {
				s = append(s, m[1])
			}
		}
	}
	if len(s) == 0 {
		return ""
	}
	sys.SortVersions(s)
	return s[len(s)-1]
}

func (d Debian) InstallROCm() (rebuildLlama bool) {
	if !d.O.ROCm {
		sys.Info("rocm: false: skipping ROCm (Vulkan only)")
		return
	}
	sys.Step("ROCm (AMD stable apt repo)")
	series := d.O.ROCmSeries
	if series == "latest" {
		series = rocmLatestSeries()
		if have := rocmSeriesInstalled(); have != "" && !d.O.Updating { // Apply keeps the installed series
			series = have
		}
	}
	if series == "" && d.O.DryRun {
		series = "10.2"
	}
	if series == "" {
		sys.Die("no ROCm packages found in %s (apt-cache pkgnames amdrocm-core-sdk)", amdROCmURL)
	}
	haveSeries := rocmSeriesInstalled()
	pkgs := []string{"amdrocm-core-sdk" + series + "-gfx1151"}
	if d.HW.HaveDGPU {
		for _, g := range d.HW.DGPUGFX() {
			if sys.Quiet("apt-cache", "show", "amdrocm-core-sdk"+series+"-"+g) {
				pkgs = append(pkgs, "amdrocm-core-sdk"+series+"-"+g)
			} else {
				sys.Warn("no ROCm %s package for the external GPU target %s; it will only be usable through Vulkan", series, g)
			}
		}
	}
	if !d.O.Updating && len(missingPkgs(d.PkgInstalled, pkgs)) == 0 {
		sys.OK("ROCm %s installed (newer releases of the series: setup --update)", series)
	} else {
		sys.Info("installing ROCm %s: %s (about 10 GB)", series, strings.Join(pkgs, " "))
		d.PkgInstall(pkgs...)
	}
	sys.WriteFile("/etc/ld.so.conf.d/rocm.conf", "/opt/rocm/lib\n/opt/rocm/lib/llvm/lib\n", 0644, "")
	sys.WriteFile("/etc/profile.d/rocm.sh", "case \":$PATH:\" in *:/opt/rocm/bin:*) ;; *) export PATH=\"$PATH:/opt/rocm/bin\";; esac\n", 0644, "")
	_ = sys.Run("ldconfig")
	if haveSeries != "" && haveSeries != series {
		sys.Warn("ROCm %s is still installed next to %s. llama.cpp is rebuilt against %s; remove the old series with: apt-get remove 'amdrocm*%s*'", haveSeries, series, series, haveSeries)
		rebuildLlama = true
	}
	sys.StateSet("rocm_series", series)
	return
}

type GHRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

func (d Debian) InstallLemonade() (changed bool) {
	sys.Step("Lemonade server (upstream .deb)")
	// The upstream package needs libcpp-httplib0.41, which Debian 13 only has in backports.
	if !backportsEnabled() {
		sys.WriteFile("/etc/apt/sources.list.d/backports.list", backportsLine, 0644, "")
		aptUpdate()
	}
	if inst := sys.Out("dpkg-query", "-W", "-f=${Version}", "lemonade-server"); inst != "" && !d.O.Updating {
		sys.OK("Lemonade %s installed (newer releases: setup --update)", inst)
		return
	}
	if d.O.Updating || !d.PkgInstalled("libcpp-httplib0.41") {
		if err := sys.RunEnv(AptEnv, "apt-get", "install", "-y", "-t", "trixie-backports", "libcpp-httplib0.41"); err != nil {
			sys.Die("installing libcpp-httplib0.41 from trixie-backports failed")
		}
	}
	b, err := sys.HTTPGet("https://api.github.com/repos/lemonade-sdk/lemonade/releases/latest", nil)
	if err != nil {
		sys.Warn("could not reach the GitHub API (%v); Lemonade not updated", err)
		return
	}
	var r GHRelease
	if json.Unmarshal(b, &r) != nil {
		sys.Warn("could not read the Lemonade release list")
		return
	}
	tag := strings.TrimPrefix(r.TagName, "v")
	var url, digest, name string
	for _, a := range r.Assets {
		if strings.HasPrefix(a.Name, "lemonade-server_") && strings.HasSuffix(a.Name, "-debian13_amd64.deb") {
			url, digest, name = a.URL, a.Digest, a.Name
			break
		}
	}
	if url == "" {
		sys.Warn("no debian13 .deb in the latest Lemonade release")
		return
	}
	inst := sys.Out("dpkg-query", "-W", "-f=${Version}", "lemonade-server")
	if inst != "" && strings.HasPrefix(inst, tag) {
		sys.OK("Lemonade %s already installed", tag)
		return
	}
	sys.Info("installing Lemonade %s (installed: %s)", tag, sys.OrNone(inst))
	if inst != "" && !d.O.DryRun {
		rollback.KeepInstalled(inst, d.O.RollbackHistory) // so llm-provision rollback can go back to it
	}
	f := "/var/tmp/" + name
	sum, err := sys.Download(url, f, nil)
	if err != nil {
		sys.Die("downloading %s failed: %v", url, err)
	}
	if !d.O.DryRun && digest != "" {
		if want := strings.TrimPrefix(digest, "sha256:"); sum != want {
			os.Remove(f)
			sys.Die("sha256 mismatch for %s (got %s, expected %s)", name, sum, want)
		}
		sys.OK("sha256 verified")
	}
	if err := sys.RunEnv(AptEnv, "apt-get", "install", "-y", "-o", "Dpkg::Options::=--force-confold", f); err != nil {
		sys.Die("installing %s failed", name)
	}
	if !d.O.DryRun {
		rollback.SaveLemonade(tag, f, d.O.RollbackHistory) // the new version too: a later rollback can return to it
		os.Remove(f)
	}
	changed = true
	return
}

func (d Debian) SystemUpdate() {
	sys.Step("System packages")
	aptUpdate()
	if err := sys.RunEnv(AptEnv, "apt-get", "-y", "-o", "Dpkg::Options::=--force-confold", "full-upgrade"); err != nil {
		sys.Die("apt-get full-upgrade failed")
	}
}

func (d Debian) RebootNeeded() bool {
	running := sys.Out("uname", "-r")
	k, _ := filepath.Glob("/boot/vmlinuz-*")
	var v []string
	for _, x := range k {
		v = append(v, strings.TrimPrefix(x, "/boot/vmlinuz-"))
	}
	if len(v) > 0 {
		sys.SortVersions(v)
		if v[len(v)-1] != running {
			return true
		}
	}
	return sys.FileExists("/var/run/reboot-required")
}

func (d Debian) RebuildInitramfs() { sys.Must("update-initramfs", "-u", "-k", "all") }
func (d Debian) LlamaCppAlt() (llamaServer string) {
	sys.Die("llamacpp: aur/system does not exist on Debian (trixie has no current llama.cpp package); use the default 'source'")
	return
}
func (d Debian) ZramSetup() {
	d.PkgInstall("zram-tools")
	sys.WriteFile("/etc/default/zramswap", "ALGO=zstd\nPERCENT=6\n", 0644, "")
	_ = sys.Run("systemctl", "enable", "--now", "zramswap")
}

// ==== CachyOS / Arch =====================================================================================
// CachyOS implements Distro for CachyOS / Arch.
type CachyOS struct {
	O  *config.Options
	HW *hw.Machine
}

func (d CachyOS) Label() string { return "CachyOS (Arch)" }
func (d CachyOS) Preflight() {
	preflightCommon(d.HW)
	if !sys.Have("pacman") {
		sys.Die("pacman not found")
	}
}
func (d CachyOS) PkgInstall(p ...string) {
	if !d.O.Updating {
		p = missingPkgs(d.PkgInstalled, p)
		if len(p) == 0 {
			return
		}
	}
	if err := sys.Run("pacman", append([]string{"-S", "--needed", "--noconfirm"}, p...)...); err != nil {
		sys.Die("pacman -S %s failed", strings.Join(p, " "))
	}
}
func (d CachyOS) PkgInstalled(p string) bool { return sys.Quiet("pacman", "-Qi", p) }
func (d CachyOS) PrepareRepos() {
	sys.Step("Package sources")
	sys.Info("CachyOS repositories are already configured; refreshing the package databases")
	sys.Must("pacman", "-Sy", "--noconfirm")
}
func (c CachyOS) InstallBase() {
	sys.Step("Base packages")
	c.PkgInstall("base-devel", "git", "cmake", "ninja", "ca-certificates", "pkgconf", "patchelf", "openssl",
		"vulkan-icd-loader", "vulkan-headers", "shaderc", "spirv-headers", "vulkan-tools", "pciutils", "usbutils",
		"rsync", "e2fsprogs", "util-linux", "nftables")
}
func (c CachyOS) InstallKernelStack() {
	if !c.O.KernelUpgrade {
		sys.Info("--no-kernel-upgrade: leaving kernel, Mesa and firmware alone")
		return
	}
	sys.Step("Kernel, Mesa and GPU firmware (rolling repos)")
	c.PkgInstall("mesa", "vulkan-radeon", "linux-firmware")
	if !regexp.MustCompile(`(?m)^linux(-cachyos[a-z0-9-]*)? `).MatchString(sys.Out("pacman", "-Q")) {
		sys.Info("no linux-cachyos kernel found; installing linux-cachyos")
		c.PkgInstall("linux-cachyos", "linux-cachyos-headers")
	}
	if c.PkgInstalled("amdgpu-dkms") {
		sys.Warn("amdgpu-dkms is installed. It shadows the in-kernel driver and breaks ROCm on Strix Halo: remove it.")
	}
}
func (c CachyOS) InstallROCm() (rebuildLlama bool) {
	if !c.O.ROCm {
		sys.Info("rocm: false: skipping ROCm (Vulkan only)")
		return
	}
	sys.Step("ROCm (Arch repo)")
	if c.O.ROCmSeries != "latest" {
		sys.Warn("--rocm-series is ignored on CachyOS: Arch ships one ROCm version at a time")
	}
	c.PkgInstall("rocm-hip-sdk", "rocm-hip-runtime", "rocminfo", "rocm-smi-lib", "hipblas", "rocblas", "hipblaslt")
	if !sys.IsDir("/opt/rocm") {
		sys.Warn("/opt/rocm not found after installing rocm-hip-sdk")
	}
	if !c.O.DryRun && sys.IsDir("/opt/rocm/lib/rocblas/library") {
		for _, g := range append([]string{"gfx1151"}, c.HW.DGPUGFX()...) {
			if m, _ := filepath.Glob("/opt/rocm/lib/rocblas/library/*" + g + "*"); len(m) > 0 {
				sys.OK("rocBLAS has kernels for %s", g)
			} else {
				sys.Warn("rocBLAS in the Arch package has no kernels for %s: ROCm will not work on that GPU. Vulkan still does.", g)
			}
		}
	}
	_ = sys.Run("ldconfig")
	return
}
func (c CachyOS) InstallLemonade() (changed bool) {
	sys.Step("Lemonade server (Arch extra)")
	if inst := strings.Fields(sys.Out("pacman", "-Q", "lemonade-server")); len(inst) == 2 && !c.O.DryRun {
		// pacman keeps the packages it installed in its cache: keep the installed one for llm-provision rollback
		if m, _ := filepath.Glob("/var/cache/pacman/pkg/lemonade-server-" + inst[1] + "-*.pkg.tar.*"); len(m) > 0 {
			rollback.SaveLemonade(inst[1], m[0], c.O.RollbackHistory)
		}
	}
	c.PkgInstall("lemonade-server")
	changed = true
	return
}
func (d CachyOS) SystemUpdate() {
	sys.Step("System packages")
	sys.Must("pacman", "-Syu", "--noconfirm")
}
func (d CachyOS) RebootNeeded() bool { return !sys.IsDir("/usr/lib/modules/" + sys.Out("uname", "-r")) }
func (d CachyOS) RebuildInitramfs() {
	switch {
	case sys.Have("mkinitcpio"):
		sys.Must("mkinitcpio", "-P")
	case sys.Have("dracut"):
		sys.Must("dracut", "--regenerate-all", "--force")
	default:
		sys.Warn("no mkinitcpio/dracut found: rebuild your initramfs so the module options apply")
	}
}
func (c CachyOS) LlamaCppAlt() (llamaServer string) {
	switch c.O.LlamaCpp {
	case "aur":
		u := sys.BuilderUser()
		if u == "" {
			sys.Die("llamacpp: aur needs to run through sudo from a normal user (AUR packages must not be built as root)")
		}
		helper := ""
		for _, h := range []string{"paru", "yay"} {
			if sys.Have(h) {
				helper = h
				break
			}
		}
		if helper == "" {
			sys.Die("no AUR helper (paru/yay) found; install one or set llamacpp: source")
		}
		sys.Warn("AUR llama.cpp-gfx1151 builds for gfx1151 only (no external GPU kernels) and moves at the maintainer's pace.")
		sys.Must("runuser", "-u", u, "--", helper, "-S", "--needed", "--noconfirm", "llama.cpp-gfx1151")
		llamaServer = "/usr/bin/llama-server"
		if p, err := exec.LookPath("llama-server"); err == nil {
			llamaServer = p
		}
	case "system":
		c.PkgInstall("llama-cpp")
		sys.Warn("Arch's llama-cpp package lags upstream; models needing newer architectures (e.g. hy_v4_flash) may not load.")
		llamaServer = "/usr/bin/llama-server"
	}
	return
}
func (d CachyOS) ZramSetup() {
	sys.Info("CachyOS already enables zram (zram-generator); nothing to do")
}
