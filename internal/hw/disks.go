package hw

import (
	"llm-provisioner/internal/sys"
	"os"
	"path/filepath"
	"strings"
)

// FsInfo reads filesystem type, label and UUID. lsblk (udev database) first; as root, a direct probe of the
// device when udev has nothing (containers, early boot).
func FsInfo(dev string) (typ, label, uuid string) {
	f := strings.Split(sys.Out("lsblk", "-nr", "-o", "FSTYPE,LABEL,UUID", dev), " ")
	if len(f) >= 3 && f[0] != "" {
		return f[0], f[1], f[2]
	}
	if os.Geteuid() == 0 && sys.Have("blkid") {
		for _, l := range sys.Lines(sys.Out("blkid", "-p", "-o", "export", dev)) {
			switch kv := strings.SplitN(l, "=", 2); kv[0] {
			case "TYPE":
				typ = kv[1]
			case "LABEL":
				label = kv[1]
			case "UUID":
				uuid = kv[1]
			}
		}
	}
	return
}

// DataPartition finds an ext4 partition labelled "data" (the label this tool gives) on a disk, or the partition itself.
func DataPartition(dev string) (part, uuid string) {
	real, err := filepath.EvalSymlinks(dev)
	if err != nil {
		real = dev
	}
	for _, name := range sys.Lines(sys.Out("lsblk", "-nrp", "-o", "NAME", real)) {
		typ, label, uuid := FsInfo(name)
		if typ == "ext4" && label == "data" {
			return name, uuid
		}
	}
	return "", ""
}
