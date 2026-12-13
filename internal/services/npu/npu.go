// Package npu sets up the NPU (XDNA 2) through Lemonade's FastFlowLM backend (setup, Optional).
//
// The kernel's amdxdna driver (Linux 6.14 and later) exposes the NPU as /dev/accel/accel0. Lemonade's flm:npu
// backend brings FastFlowLM and its own NPU runtime (XRT), so no distribution packages are needed. The driver
// does not work with amd_iommu=off, so npu: true sets iommu=pt (needs a reboot).
package npu

import (
	"path/filepath"
	"strconv"
	"strings"

	"llm-provisioner/internal/env"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/sys"
)

const (
	// Backend is Lemonade's name of the NPU backend.
	Backend = "flm:npu"
	device  = "/dev/accel/accel0"
	// minFirmware is the oldest NPU firmware FastFlowLM supports.
	minFirmware = "1.1"
)

// Install installs Lemonade's NPU backend once the driver is up (after the reboot that sets iommu=pt). lemond must
// be running.
func Install(e *env.Env) {
	if !e.O.NPU {
		return
	}
	sys.Step("NPU (Lemonade backend " + Backend + ")")
	for _, l := range strings.Split(sys.ReadFile("/etc/default/grub"), "\n") {
		if strings.HasPrefix(l, "GRUB_CMDLINE_LINUX") && strings.Contains(l, "amd_iommu=off") {
			sys.Warn("/etc/default/grub still has amd_iommu=off in %s: the NPU does not work until you remove it there (this tool only edits its own block), then run update-grub", strings.SplitN(l, "=", 2)[0])
		}
	}
	if !sys.FileExists(device) {
		sys.Info("%s appears after the reboot (iommu=pt); run setup again after it to install the NPU backend", device)
		return
	}
	if fw := firmware(); fw != "" && sys.VersionLess(fw, minFirmware) {
		sys.Warn("NPU firmware %s is older than %s, which FastFlowLM needs: update the firmware (setup, Packages), then reboot", fw, minFirmware)
	}
	if !e.O.Updating && lemonade.BackendInstalled(e, Backend) {
		sys.OK("Lemonade's %s backend installed (newer versions: setup --update)", Backend)
		return
	}
	if e.O.DryRun {
		sys.Dry("lemonade backends install %s", Backend)
		return
	}
	if !lemonade.WaitReady(e) {
		sys.Warn("Lemonade does not answer: NPU backend not installed (run setup again)")
		return
	}
	if err := lemonade.CLI("backends", "install", Backend); err != nil {
		sys.Warn("lemonade backends install %s failed (%v); journalctl -u lemond shows why", Backend, err)
		return
	}
	sys.OK("NPU ready: tick an NPU model in the models menu")
}

// firmware is the NPU firmware version the driver reports ("" when unknown).
func firmware() string {
	l, _ := filepath.Glob("/sys/bus/pci/drivers/amdxdna/*/fw_version")
	if len(l) == 0 {
		return ""
	}
	return strings.TrimSpace(sys.ReadFile(l[0]))
}

// memlockOK: lemond may lock all the memory it needs (FastFlowLM keeps the weights in locked memory).
func memlockOK() bool {
	v := strings.TrimSpace(strings.TrimPrefix(sys.Out("systemctl", "show", "lemond", "-p", "LimitMEMLOCK"), "LimitMEMLOCK="))
	if v == "infinity" {
		return true
	}
	n, err := strconv.ParseUint(v, 10, 64)
	return err == nil && n >= 64<<30
}

func Verify(e *env.Env, v *sys.Checker) {
	if !e.O.NPU {
		v.Pass("NPU not enabled (opt-in: setup, Optional)")
		return
	}
	if !sys.FileExists(device) {
		v.Fail("NPU enabled but %s is missing (reboot? dmesg | grep amdxdna)", device)
		return
	}
	v.Pass("NPU device %s present", device)
	switch fw := firmware(); {
	case fw == "":
		v.Warn("NPU firmware version unknown")
	case sys.VersionLess(fw, minFirmware):
		v.Fail("NPU firmware %s is older than %s (FastFlowLM needs it)", fw, minFirmware)
	default:
		v.Pass("NPU firmware %s", fw)
	}
	if memlockOK() {
		v.Pass("lemond may lock the memory FastFlowLM needs")
	} else {
		v.Fail("lemond's locked-memory limit is too low for FastFlowLM (sudo llm-provision setup sets LimitMEMLOCK=infinity)")
	}
	if lemonade.BackendInstalled(e, Backend) {
		v.Pass("Lemonade's %s backend is installed", Backend)
	} else {
		v.Fail("Lemonade's %s backend is not installed (sudo llm-provision setup, after the reboot)", Backend)
	}
}
