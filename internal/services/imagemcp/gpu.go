package imagemcp

// Restart on demand: a ComfyUI model set to a GPU moves ComfyUI there before its job is queued.
// ComfyUI holds one GPU per process, so the move is a restart of comfyui (a few seconds, after the jobs ComfyUI is
// running). This server runs as the comfyui user: it asks root through sudo for exactly
// `llm-provision comfyui use igpu|egpu` (the sudoers rule Install writes).

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// GPUFile and SwitchCmd: where ComfyUI runs now, and the command that moves it (variables for the tests).
var (
	GPUFile   = "/run/llm-provisioner/comfyui.gpu"
	SwitchCmd = []string{"sudo", "-n", "/usr/local/sbin/llm-provision", "comfyui", "use"}
)

var gpuMu sync.Mutex // one move at a time; a job for the other GPU waits for it

// onGPU makes ComfyUI run on gpu ("" = leave it where it is).
func onGPU(ctx context.Context, gpu string) error {
	if gpu == "" {
		return nil
	}
	if gpu != "igpu" && gpu != "egpu" {
		return fmt.Errorf("unknown GPU %q", gpu)
	}
	gpuMu.Lock()
	defer gpuMu.Unlock()
	if b, _ := os.ReadFile(GPUFile); strings.TrimSpace(string(b)) == gpu {
		return nil
	}
	cmd := exec.CommandContext(ctx, SwitchCmd[0], append(SwitchCmd[1:], gpu)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("moving ComfyUI: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
