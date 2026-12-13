// Package vllm sets up Lemonade's vLLM backend (setup, Optional).
//
// vLLM serves Hugging Face models in their own format (safetensors: FP16, FP8, AWQ, ...), not GGUF. Lemonade ships
// it as the experimental vllm:rocm backend: AMD's self-contained bundle (Python, PyTorch for ROCm, Triton, vLLM;
// about 10 GB to download, 25 GB on disk), validated on gfx1151. vLLM models are catalog entries with
// recipe: vllm; Lemonade downloads and loads them like its other models, behind the same API.
package vllm

import (
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/sys"
)

// Backend is Lemonade's name of the vLLM backend.
const Backend = "vllm:rocm"

// Install installs (or updates to Lemonade's pinned version) the vLLM backend. lemond must be running.
func Install(e *env.Env) {
	if !e.O.VLLM {
		return
	}
	sys.Step("vLLM (Lemonade backend " + Backend + ")")
	e.OS.PkgInstall("gcc") // PyTorch loads libgomp and Triton links its kernel launchers with the C toolchain
	if !e.O.Updating && lemonade.BackendInstalled(e, Backend) {
		sys.OK("Lemonade's %s backend installed (newer versions: setup --update)", Backend)
		return
	}
	if e.O.DryRun {
		sys.Dry("lemonade backends install %s (about 10 GB)", Backend)
		return
	}
	if !lemonade.WaitReady(e) {
		sys.Warn("Lemonade does not answer: vLLM not installed (run setup again)")
		return
	}
	sys.Info("installing Lemonade's %s backend (about 10 GB, 25 GB on disk)", Backend)
	if err := lemonade.CLI("backends", "install", Backend); err != nil {
		sys.Warn("lemonade backends install %s failed (%v); journalctl -u lemond shows why", Backend, err)
		return
	}
	sys.OK("vLLM ready: tick a vLLM model in the models menu")
}

// Verify checks that the backend is installed when vLLM is on.
func Verify(e *env.Env, v *sys.Checker) {
	if !e.O.VLLM {
		v.Pass("vLLM not enabled (opt-in: setup, Optional)")
		return
	}
	if lemonade.BackendInstalled(e, Backend) {
		v.Pass("Lemonade's %s backend is installed", Backend)
	} else {
		v.Fail("vLLM is on but Lemonade's %s backend is not installed (sudo llm-provision setup)", Backend)
	}
}
