package imagemcp

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestOnGPU(t *testing.T) {
	d := t.TempDir()
	GPUFile = filepath.Join(d, "comfyui.gpu")
	log := filepath.Join(d, "calls")
	SwitchCmd = []string{"sh", "-c", `echo "$0" >> ` + log + `; echo "$0" > ` + GPUFile}
	os.WriteFile(GPUFile, []byte("egpu\n"), 0644)
	ctx := context.Background()
	if err := onGPU(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if err := onGPU(ctx, "egpu"); err != nil { // already there: no move
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(log); len(b) != 0 {
		t.Fatalf("moved although on the right GPU: %q", b)
	}
	if err := onGPU(ctx, "igpu"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(log); string(b) != "igpu\n" {
		t.Fatalf("calls %q", b)
	}
	if err := onGPU(ctx, "gpu7"); err == nil {
		t.Fatal("no error for an unknown GPU")
	}
}
