// Package llamacpp builds, installs and rolls back llama.cpp.
package llamacpp

import (
	"debug/elf"
	"fmt"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/sys"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

const llamaRepo = "https://github.com/ggml-org/llama.cpp"

var llamaSrc = paths.StateDir + "/src/llama.cpp"
var tagRe = regexp.MustCompile(`refs/tags/(b\d+)$`)

func llamaLatestTag() string {
	var tags []string
	for _, l := range sys.Lines(sys.Out("git", "ls-remote", "--tags", "--refs", llamaRepo, "refs/tags/b*")) {
		if m := tagRe.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			tags = append(tags, m[1])
		}
	}
	if len(tags) == 0 {
		return ""
	}
	sys.SortVersions(tags)
	return tags[len(tags)-1]
}

func llamaInstalledTag() string {
	t, err := filepath.EvalSymlinks(paths.LlamaLink)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(filepath.Base(t), "llama.cpp-")
}

// InstalledTag is the llama.cpp build in use ("" when none).
func InstalledTag() string { return llamaInstalledTag() }

func Targets(e *env.Env) string {
	if e.O.HIPTargets != "auto" {
		return e.O.HIPTargets
	}
	t := []string{"gfx1151"}
	if e.HW.HaveDGPU {
		for _, g := range e.HW.DGPUGFX() {
			found := false
			for _, x := range t {
				if x == g {
					found = true
				}
			}
			if !found {
				t = append(t, g)
			}
		}
	}
	return strings.Join(t, ";")
}

func buildJobs(e *env.Env) string {
	if e.O.BuildJobs != "auto" {
		return e.O.BuildJobs
	}
	j, m := e.HW.CPUThreads, e.HW.MemGiBInt/3
	if m < j {
		j = m
	}
	if j < 2 {
		j = 2
	}
	return fmt.Sprint(j)
}

func Install(e *env.Env) {
	switch e.O.LlamaCpp {
	case "source":
		if e.LlamaForceRebuild {
			sys.StateSet("llamacpp_targets", "forced")
		}
		llamaInstallSource(e)
	case "aur", "system":
		if p := e.OS.LlamaCppAlt(); p != "" {
			e.LlamaBin = p
		}
	case "none":
		sys.Info("--llamacpp none: not installing llama.cpp (Lemonade will download its own backends)")
	}
}

func llamaInstallSource(e *env.Env) {
	sys.Step("llama.cpp (build from source)")
	want := e.O.LlamaCppRef
	if want == "latest" {
		want = llamaLatestTag()
		if want == "" {
			sys.Warn("could not read llama.cpp tags from GitHub; keeping the current build")
			return
		}
	}
	targets := Targets(e)
	if llamaInstalledTag() == want && sys.StateGet("llamacpp_targets") == targets && sys.FileExists(paths.LlamaLink+"/llama-server") {
		sys.OK("llama.cpp %s already installed (targets: %s)", want, targets)
		return
	}
	sys.Info("building llama.cpp %s for HIP targets [%s] + Vulkan (this takes 20-40 minutes)", want, targets)
	srcDir := paths.StateDir + "/src"
	builder := sys.BuilderUser()
	if !sys.IsDir(srcDir) {
		if !e.O.DryRun {
			sys.EnsureDirQuiet(paths.StateDir, 0755)
		}
		sys.EnsureDir(0755, "", srcDir)
		if builder != "" {
			_ = sys.Run("chown", builder, srcDir)
		}
	} else if builder != "" {
		if owner := sys.Out("stat", "-c", "%U", srcDir); owner != builder {
			sys.Die("%s belongs to %s, not %s; this tool does not change existing directories. Run it as that user (sudo from their account) or fix the owner yourself.", srcDir, owner, builder)
		}
	}
	if !sys.IsDir(llamaSrc + "/.git") {
		if err := sys.RunAsBuilder(nil, "git", "clone", "--filter=blob:none", llamaRepo, llamaSrc); err != nil {
			sys.Die("git clone failed")
		}
	}
	if err := sys.RunAsBuilder(nil, "git", "-C", llamaSrc, "fetch", "-q", "--tags", "origin"); err != nil {
		sys.Die("git fetch failed")
	}
	if err := sys.RunAsBuilder(nil, "git", "-C", llamaSrc, "checkout", "-q", "-f", want); err != nil {
		sys.Die("git checkout %s failed", want)
	}
	_ = sys.RunAsBuilder(nil, "rm", "-rf", llamaSrc+"/build")
	hipcxx, hippath := "", ""
	if e.O.ROCm && sys.FileExists("/opt/rocm/bin/hipconfig") {
		hipcxx = sys.Out("/opt/rocm/bin/hipconfig", "-l") + "/clang"
		hippath = sys.Out("/opt/rocm/bin/hipconfig", "-R")
	}
	args := []string{"-S", llamaSrc, "-B", llamaSrc + "/build", "-G", "Ninja", "-DCMAKE_BUILD_TYPE=Release",
		"-DGGML_VULKAN=ON", "-DGGML_NATIVE=ON", "-DLLAMA_BUILD_TESTS=OFF"}
	if hipcxx != "" {
		args = append(args, "-DGGML_HIP=ON", "-DAMDGPU_TARGETS="+targets)
	} else {
		sys.Warn("ROCm not available: building Vulkan only")
	}
	env := []string{"PATH=/opt/rocm/bin:" + os.Getenv("PATH"), "HIPCXX=" + hipcxx, "HIP_PATH=" + hippath}
	if err := sys.RunAsBuilder(env, "cmake", args...); err != nil {
		sys.Die("cmake configure failed")
	}
	if err := sys.RunAsBuilder(env, "cmake", "--build", llamaSrc+"/build", "-j"+buildJobs(e)); err != nil {
		sys.Die("llama.cpp build failed")
	}
	dest := "/opt/llama.cpp-" + want
	_ = sys.Run("rm", "-rf", dest)
	if !e.O.DryRun {
		if err := os.Mkdir(dest, 0755); err != nil { // new directory (removed just above)
			sys.Die("cannot create %s: %v", dest, err)
		}
	}
	sys.Must("cp", "-a", llamaSrc+"/build/bin/.", dest+"/")
	// ELF files must find their sibling libraries; the lemonade user cannot read the build tree.
	if sys.Have("patchelf") {
		if !e.O.DryRun {
			ents, _ := os.ReadDir(dest)
			for _, ent := range ents {
				p := filepath.Join(dest, ent.Name())
				if f, err := elf.Open(p); err == nil {
					f.Close()
					_ = exec.Command("patchelf", "--set-rpath", "$ORIGIN", p).Run()
				}
			}
		}
	} else {
		sys.Warn("patchelf missing: libraries may not resolve")
	}
	if !e.O.DryRun {
		_ = filepath.Walk(dest, func(p string, fi os.FileInfo, err error) error { // only the dir this function created
			if err == nil {
				m := fi.Mode().Perm() | 0444
				if fi.IsDir() || fi.Mode().Perm()&0100 != 0 {
					m |= 0111
				}
				_ = os.Chmod(p, m)
			}
			return nil
		})
	}
	sys.Must("ln", "-sfn", dest, paths.LlamaLink)
	sys.StateSet("llamacpp_tag", want)
	sys.StateSet("llamacpp_targets", targets)
	if !e.O.DryRun {
		fmt.Print(sys.Indent(sys.FirstLines(sys.Out(dest+"/llama-server", "--version"), 3), "    "))
		sys.Info("devices llama.cpp can see:")
		for _, l := range sys.Lines(sys.OutBoth(dest+"/llama-server", "--list-devices")) {
			if strings.Contains(l, "Vulkan") || strings.Contains(l, "ROCm") || strings.HasPrefix(l, "Available") {
				fmt.Println("    " + l)
			}
		}
	}
	llamaPrune(e)
	sys.OK("llama.cpp %s installed at %s (active: %s)", want, dest, paths.LlamaLink)
}

func llamaBuilds() []string {
	m, _ := filepath.Glob("/opt/llama.cpp-b*")
	sys.SortVersions(m)
	return m
}

func llamaPrune(e *env.Env) {
	if e.O.KeepBuilds < 1 {
		return
	}
	active, _ := filepath.EvalSymlinks(paths.LlamaLink)
	b := llamaBuilds()
	if len(b) <= e.O.KeepBuilds {
		return
	}
	for _, old := range b[:len(b)-e.O.KeepBuilds] {
		if r, _ := filepath.EvalSymlinks(old); r == active {
			continue
		}
		sys.Info("removing old build %s", old)
		_ = sys.Run("rm", "-rf", old)
	}
}
