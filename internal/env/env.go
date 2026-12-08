// Package env holds what one run of llm-provision works with: the options, the detected machine, the
// distribution, and state that one step hands to a later one.
package env

import (
	"llm-provisioner/internal/config"
	"llm-provisioner/internal/hw"
	"llm-provisioner/internal/platform"
)

type Env struct {
	O  *config.Options
	HW *hw.Machine
	OS platform.Distro

	RebootNeeded      bool   // a step changed something that needs a reboot
	LemonadeChanged   bool   // Lemonade was installed or updated in this run
	LlamaForceRebuild bool   // ROCm series changed: rebuild llama.cpp
	LlamaBin          string // llama-server from the distribution (CachyOS aur/system), "" = our build
	DataDisk          string // resolved data disk (by-id path), "" = none
	DataDiskReuse     bool   // the data disk already holds our "data" filesystem
	Selected          []int  // indexes into O.Catalog chosen by models.Select
}
