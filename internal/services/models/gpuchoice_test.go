package models

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"llm-provisioner/internal/config"
)

func TestSDCPPDevice(t *testing.T) {
	f := filepath.Join(t.TempDir(), "gpu-order.env")
	old := gpuOrderFile
	gpuOrderFile = f
	defer func() { gpuOrderFile = old }()
	os.WriteFile(f, []byte("MESA_VK_DEVICE_SELECT=1002:1586\nHIP_VISIBLE_DEVICES=1,0\n"), 0644)
	hip := map[string]int{"igpu": 1, "egpu": 0} // Lemonade's hip_index with the RX 9070 XT connected
	if d := sdcppDevice(hip, "igpu"); d != "ROCm0" {
		t.Errorf("igpu: %s (measured: ROCm0 ran on the iGPU)", d)
	}
	if d := sdcppDevice(hip, "egpu"); d != "ROCm1" {
		t.Errorf("egpu: %s (measured: ROCm1 ran on the RX 9070 XT)", d)
	}
}

func TestLimitGPU(t *testing.T) {
	mn := withDock(t)
	for _, c := range []struct {
		m    config.Model
		want string
	}{
		{config.Model{ID: "gufo@x", Engine: "gufo", Base: "x"}, "igpu"},
		{config.Model{ID: "l", Pull: "L", Recipe: "loom"}, "igpu"},
		{config.Model{ID: "s", Pull: "S", Recipe: "sd-cpp", Type: "image", RAMGiB: 11}, ""},
		{config.Model{ID: "big", Pull: "B", Recipe: "thenoise", Type: "video", RAMGiB: 44}, "igpu"},
		{config.Model{ID: "c", Recipe: "comfyui", Type: "image", RAMGiB: 15}, ""},
		{config.Model{ID: "ran", Recipe: "comfyui", Type: "image", RAMGiB: 20, Bench: &config.BenchResult{Media: []config.MediaBench{{Where: "egpu", Seconds: 7, VRAMGiB: 15.4}}}}, ""},
	} {
		if g, why := limitGPU(mn.e, c.m); g != c.want {
			t.Errorf("%s: %q (%s), want %q", c.m.ID, g, why, c.want)
		}
	}
}

func TestMediaBenchActs(t *testing.T) {
	mn := withDock(t)
	r := config.Model{ID: "c", Recipe: "comfyui", Type: "image", RAMGiB: 11}
	var labels []string
	for _, a := range mn.benchActs(&r) {
		labels = append(labels, a.label)
	}
	got := strings.Join(labels, "|")
	if !strings.Contains(got, "GPU: iGPU") || !strings.Contains(got, "GPU: external GPU") || !strings.Contains(got, "GPU: automatic") {
		t.Fatalf("acts: %s", got)
	}
	g := config.Model{ID: "gufo@x", Engine: "gufo", Base: "x"}
	got = ""
	for _, a := range mn.benchActs(&g) {
		got += a.label + "|"
	}
	if !strings.Contains(got, "iGPU only") {
		t.Fatalf("gufo acts: %s", got)
	}
}

// The default vision helper is the recommended helper when it has vision, also when a smaller vision model is
// installed (Nemotron Bolt once took over the -Vision routers after a test moved it to the external GPU).
func TestVisionDefaultIsRecommended(t *testing.T) {
	mn := withDock(t)
	main := config.Model{ID: "main", Type: "chat", Install: true, Source: "o/r:Q", RAMGiB: 40}
	rec := config.Model{ID: "rec", Type: "chat", Install: true, Source: "o/r:Q", RAMGiB: 8, Helper: true, MMProj: "mm.gguf"}
	small := config.Model{ID: "small", Type: "chat", Install: true, Source: "o/r:Q", RAMGiB: 5, MMProj: "mm.gguf", Options: config.ModelOptions{Device: "Vulkan1"}}
	rows := []config.Model{main, rec, small}
	for _, pk := range resolveHelpers(mn.e, rows, main) {
		if pk.Role == roleVision && pk.Model.ID != "rec" {
			t.Fatalf("vision helper %q (%s), want rec", pk.Model.ID, pk.Why)
		}
	}
}

// A model set to the external GPU is placed there on the CONTEXT screen and in the RAM column (it once said
// "iGPU alone").
func TestFitOnChosenEGPU(t *testing.T) {
	mn := withDock(t)
	_, eg := gpuDevices(mn.e)
	small := config.Model{ID: "s", Type: "chat", Source: "o/r:Q", RAMGiB: 8, Options: config.ModelOptions{Device: eg}}
	big := config.Model{ID: "b", Type: "chat", Source: "o/r:Q", RAMGiB: 40, Options: config.ModelOptions{Device: eg}}
	if got := mn.fit(small); got != setEGPU {
		t.Errorf("small: %s", got)
	}
	if got := mn.fit(big); got != setNever {
		t.Errorf("big: %s", got)
	}
}

// TestTheNoiseGPUBig: an installed TheNoise model that fits only the iGPU takes every TheNoise model there on
// automatic (Krea 2 and LTX 2.5 ran out of memory on the RX 9070 XT); a choice still wins.
func TestTheNoiseGPUBig(t *testing.T) {
	mn := withDock(t)
	small := config.Model{ID: "s", Pull: "S", Recipe: "thenoise", Type: "image", RAMGiB: 12, Install: true}
	big := config.Model{ID: "b", Pull: "B", Recipe: "thenoise", Type: "video", RAMGiB: 44, Install: true}
	mn.e.O.Catalog = []config.Model{small}
	if g := theNoiseGPU(mn.e); g != "egpu" {
		t.Errorf("small only: %s, want egpu", g)
	}
	mn.e.O.Catalog = []config.Model{small, big}
	if g := theNoiseGPU(mn.e); g != "igpu" {
		t.Errorf("with the big one: %s, want igpu", g)
	}
	small.Options.Device = "egpu"
	mn.e.O.Catalog = []config.Model{small, big}
	if g := theNoiseGPU(mn.e); g != "egpu" {
		t.Errorf("small set to egpu: %s, want egpu (the choice wins)", g)
	}
}
