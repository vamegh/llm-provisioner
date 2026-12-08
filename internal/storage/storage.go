// Package storage sets up the model storage disks: the system disk only, or the system disk plus a second disk.
// The second disk is mounted at one mount point (data_mount, default /opt/llm) holding two folders: models
// (Lemonade's extra models folder) and containers (podman storage). Nothing is moved and nothing is bind-mounted.
package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"llm-provisioner/internal/env"
	"llm-provisioner/internal/hw"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/sys"
)

// ModelsDir and ContainersDir are the two folders on the second disk.
func ModelsDir(e *env.Env) string     { return filepath.Join(e.O.DataMount, "models") }
func ContainersDir(e *env.Env) string { return filepath.Join(e.O.DataMount, "containers") }

// ResolveDataDisk picks the second disk from data_disk (none | auto | /dev/disk/by-id/...). It sets e.DataDisk
// ("" = system disk only) and e.DataDiskReuse (the disk has a filesystem that is kept).
func ResolveDataDisk(e *env.Env) {
	e.DataDisk, e.DataDiskReuse = "", false
	var others []hw.Disk
	for _, d := range e.HW.Disks {
		if d.Role != "system" {
			others = append(others, d)
		}
	}
	switch {
	case e.O.DataDisk == "ask":
		if len(others) > 0 {
			sys.Info("A second disk is present (%s, %d GB), but it is not decided whether to use it: choose in sudo llm-provision setup (Storage).", others[0].ByID, others[0].SizeGB)
		}
		return
	case e.O.DataDisk == "none":
		if len(others) > 0 {
			sys.Info("A second disk is present (%s, %d GB). It is not used; set data_disk: auto in %s to use it.", others[0].ByID, others[0].SizeGB, e.O.ConfigFile)
		}
		return
	case e.O.DataDisk == "auto":
		if len(others) == 0 {
			sys.Info("Only one disk: everything stays on the system disk.")
			return
		}
		if len(others) > 1 {
			var l []string
			for _, d := range others {
				l = append(l, d.ByID)
			}
			sys.Die("data_disk auto: more than one other disk (%s); set data_disk to the one you want", strings.Join(l, ", "))
		}
		e.DataDisk = others[0].ByID
	case strings.HasPrefix(e.O.DataDisk, "/"):
		fi, err := os.Stat(e.O.DataDisk)
		if err != nil || fi.Mode()&os.ModeDevice == 0 {
			sys.Die("data_disk %s is not a block device", e.O.DataDisk)
		}
		if isSystemDisk(e, e.O.DataDisk) {
			sys.Die("data_disk %s is the system disk", e.O.DataDisk)
		}
		e.DataDisk = e.O.DataDisk
	default:
		sys.Die("data_disk must be none, auto or a /dev/disk/by-id/... path")
	}
	_, fs, _ := existingFS(e.DataDisk)
	e.DataDiskReuse = fs != "" && e.O.DataFormat != "format"
}

func isSystemDisk(e *env.Env, dev string) bool {
	real, _ := filepath.EvalSymlinks(dev)
	for _, r := range hw.DiskOf(e.HW.RootSrc) {
		if "/dev/"+r == real {
			return true
		}
	}
	return false
}

// existingFS finds the filesystem on a disk: the first partition that has one, or the whole disk.
func existingFS(disk string) (part, fs, uuid string) {
	real, err := filepath.EvalSymlinks(disk)
	if err != nil {
		real = disk
	}
	names := sys.Lines(sys.Out("lsblk", "-nrp", "-o", "NAME", real))
	for i := len(names) - 1; i >= 0; i-- { // partitions first, the disk itself last
		if t, _, u := hw.FsInfo(names[i]); t != "" {
			return names[i], t, u
		}
	}
	return "", "", ""
}

// Describe returns the filesystem, its label and how much of it is used (for the setup screen); fs is "" for a
// blank disk.
func Describe(disk string) (fs, label, used string) {
	part, fs, _ := existingFS(disk)
	if part == "" {
		return "", "", ""
	}
	label = sys.Out("lsblk", "-nro", "LABEL", part)
	if t := sys.Lines(sys.Out("findmnt", "-n", "-o", "TARGET", "-S", part)); len(t) > 0 {
		used = "mounted at " + t[0]
	}
	return fs, label, used
}

// RootFS is the filesystem type of / (ext4 when it is neither ext4 nor btrfs).
func RootFS() string { return rootFS() }

// rootFS is the filesystem type of / (the default for a new second disk).
func rootFS() string {
	t := sys.Out("findmnt", "-no", "FSTYPE", "/")
	if t == "btrfs" || t == "ext4" {
		return t
	}
	return "ext4"
}

// Setup mounts (and if chosen, formats) the second disk. The choices made are written back into the settings
// (data_disk = the disk, data_fs = its filesystem, data_format = keep) so a later run never formats again.
func Setup(e *env.Env) {
	sys.Step("Model storage")
	ResolveDataDisk(e)
	if e.DataDisk == "" {
		sys.EnsureDir(0755, "", paths.ModelsDir)
		sys.OK("models on the system disk (%d GiB free)", sys.FreeGiB("/"))
		return
	}
	mnt := e.O.DataMount
	part, fs, uuid := existingFS(e.DataDisk)
	// already set up by an earlier run: mounted here from this disk
	if src := sys.Out("findmnt", "-n", "-o", "SOURCE", mnt); src != "" && part != "" {
		if r, _ := filepath.EvalSymlinks(part); r == src || part == src {
			sys.OK("%s is already mounted at %s (%s)", e.DataDisk, mnt, fs)
			finish(e, fs)
			return
		}
	}
	// set up earlier but not mounted now (e.g. after a boot without the disk): mount it again
	if uuid != "" && strings.Contains(sys.ReadFile("/etc/fstab"), "UUID="+uuid+" "+mnt+" ") {
		sys.Info("%s is in /etc/fstab for %s but not mounted: mounting it", e.DataDisk, mnt)
		sys.Must("mount", mnt)
		finish(e, fs)
		return
	}
	if sys.FileExists(mnt) {
		sys.Die("%s already exists. The second disk is mounted on a new folder: remove %s, or set data_mount to another path in %s", mnt, mnt, e.O.ConfigFile)
	}
	if part != "" {
		if t := sys.Lines(sys.Out("findmnt", "-n", "-o", "TARGET", "-S", part)); len(t) > 0 {
			sys.Die("%s is mounted at %s. Unmount it (and remove it from /etc/fstab) first, then run again", part, t[0])
		}
	}
	format := fs == ""
	if fs != "" {
		used := sys.Out("lsblk", "-nro", "LABEL,SIZE", part)
		switch e.O.DataFormat {
		case "keep":
			sys.Info("%s has a %s filesystem (%s): it is kept and mounted at %s", e.DataDisk, fs, used, mnt)
		case "format":
			format = true
		default: // ask
			if !sys.IsTerminal(os.Stdin) {
				sys.Warn("%s has a %s filesystem and data_format is ask: the second disk is skipped. Set data_format: keep or format in %s.", e.DataDisk, fs, e.O.ConfigFile)
				sys.EnsureDir(0755, "", paths.ModelsDir)
				return
			}
			if e.O.DryRun {
				sys.Dry("ask: %s has a %s filesystem (%s): keep it, or format it (ext4 | btrfs)?", e.DataDisk, fs, used)
				break
			}
			if !sys.IsTerminal(os.Stdin) {
				sys.Die("%s has a %s filesystem. Set data_format: keep or format in %s", e.DataDisk, fs, e.O.ConfigFile)
			}
			fmt.Printf("\n  %s has a %s filesystem (label / size: %s).\n", e.DataDisk, fs, used)
			ans := strings.ToLower(sys.ReadLine("  Keep it (k) or format it (f)? [k] "))
			format = strings.HasPrefix(ans, "f")
		}
	}
	if format && !sys.IsTerminal(os.Stdin) && !strings.HasPrefix(e.O.DataDisk, "/dev/disk/by-id/") {
		// without a terminal nobody can answer y/n: format only a disk named by its id
		sys.Warn("not formatting %s without a terminal: data_disk must name the disk by its /dev/disk/by-id path (it is %q). The second disk is skipped.", e.DataDisk, e.O.DataDisk)
		sys.EnsureDir(0755, "", paths.ModelsDir)
		return
	}
	if format {
		fs = e.O.DataFS
		if fs == "" || fs == "auto" {
			fs = rootFS()
		}
		if e.O.DataFormat != "format" && !e.O.DryRun && sys.IsTerminal(os.Stdin) {
			if a := sys.ReadLine(fmt.Sprintf("  Filesystem for the new disk: ext4 or btrfs? [%s] ", fs)); a == "ext4" || a == "btrfs" {
				fs = a
			}
		}
		part, uuid = formatDisk(e, fs)
	}
	mountDisk(e, part, uuid, fs)
	finish(e, fs)
}

// finish creates the two folders and records the choices in the settings.
func finish(e *env.Env, fs string) {
	sys.EnsureDir(0755, "", ModelsDir(e), ContainersDir(e))
	e.O.DataDisk, e.O.DataFS, e.O.DataFormat = e.DataDisk, fs, "keep"
	sys.OK("second disk: %s at %s (%s, %d GiB free): %s and %s", e.DataDisk, e.O.DataMount, fs, sys.FreeGiB(e.O.DataMount), ModelsDir(e), ContainersDir(e))
}

// formatDisk erases the disk and makes one partition with fs. The confirmation is the choice in setup (Storage)
// plus y on its review; nothing asks again here.
func formatDisk(e *env.Env, fs string) (part, uuid string) {
	d := e.DataDisk
	real, _ := filepath.EvalSymlinks(d)
	if isSystemDisk(e, d) {
		sys.Die("refusing to format %s: it holds the running system", d)
	}
	if sys.Quiet("findmnt", "-S", real) {
		sys.Die("refusing to format %s: it is mounted", d)
	}
	fmt.Printf("\n  Formatting %s (%s, %d GB) as %s.\n", d, real, sys.Atoi(sys.Out("blockdev", "--getsize64", real))/1e9, fs)
	sys.Must("wipefs", "-a", real)
	if e.O.DryRun {
		sys.Dry("sfdisk %s  (GPT, one Linux partition named llm)", d)
	} else if err := sys.CmdWithStdin("label: gpt\ntype=linux, name=llm\n", "sfdisk", "-q", "--wipe", "always", "--wipe-partitions", "always", d).Run(); err != nil {
		sys.Die("sfdisk failed: %v", err)
	}
	_ = sys.Run("udevadm", "settle")
	part = d + "-part1" // shown in dry-run; the real name is read from lsblk below
	for t := 0; !e.O.DryRun && t < 20; t++ {
		if p := firstPartition(real); p != "" {
			part = p
			break
		}
		time.Sleep(time.Second)
	}
	switch fs {
	case "btrfs":
		if !sys.Have("mkfs.btrfs") {
			e.OS.PkgInstall("btrfs-progs")
		}
		sys.Must("mkfs.btrfs", "-q", "-f", "-L", "llm", part)
	default:
		sys.Must("mkfs.ext4", "-F", "-q", "-L", "llm", "-m", "0", part) // -F: no "proceed anyway?" for an old signature
	}
	uuid = "<new>"
	if !e.O.DryRun {
		uuid = sys.Out("blkid", "-s", "UUID", "-o", "value", part)
	}
	return part, uuid
}

// mountDisk adds the fstab line (by UUID, nofail so a missing disk does not stop the boot) and mounts it.
func mountDisk(e *env.Env, part, uuid, fs string) {
	mnt := e.O.DataMount
	sys.EnsureDir(0755, "", mnt)
	if !strings.Contains(sys.ReadFile("/etc/fstab"), "UUID="+uuid) {
		pass := "2"
		if fs == "btrfs" {
			pass = "0"
		}
		appendFstab(e, fmt.Sprintf("UUID=%s %s %s defaults,noatime,nofail 0 %s", uuid, mnt, fs, pass))
	}
	_ = sys.Run("systemctl", "daemon-reload")
	sys.Must("mount", mnt)
}

func appendFstab(e *env.Env, line string) {
	if e.O.DryRun {
		sys.Dry("add to /etc/fstab: %s", line)
		return
	}
	_ = sys.CopyFile("/etc/fstab", "/etc/fstab.bak-llmprov-"+sys.NowStamp())
	f, err := os.OpenFile("/etc/fstab", os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		sys.Die("cannot write /etc/fstab: %v", err)
	}
	defer f.Close()
	fmt.Fprintln(f, line)
}

// firstPartition returns the first partition of a disk (e.g. /dev/nvme1n1p1, /dev/loop0p1), or "".
func firstPartition(disk string) string {
	for _, l := range sys.Lines(sys.Out("lsblk", "-nrp", "-o", "NAME,TYPE", disk)) {
		if f := strings.Fields(l); len(f) == 2 && f[1] == "part" {
			return f[0]
		}
	}
	return ""
}
