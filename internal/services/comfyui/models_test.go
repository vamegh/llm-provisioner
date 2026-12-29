package comfyui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"llm-provisioner/internal/config"
)

// The template's ComfyUI models render into complete workflows: every file placeholder filled, and every request
// placeholder filled by the values the bench and the MCP server send.
func TestTemplateWorkflowsRender(t *testing.T) {
	o := config.Defaults()
	n := 0
	for _, m := range config.TemplateCatalog() {
		if !m.Comfy() {
			continue
		}
		n++
		files := map[string][]string{}
		for _, f := range m.HF.Files {
			files[f.Dir] = append(files[f.Dir], f.Include...)
		}
		w, err := Render(m.Workflow, files)
		if err != nil {
			t.Fatalf("%s: %v", m.ID, err)
		}
		if strings.Contains(string(w), "{{file:") {
			t.Fatalf("%s: file placeholder left", m.ID)
		}
		w = Fill(w, map[string]any{"prompt": `a "quoted" cat`, "negative": "blur", "seed": 42, "width": 1024, "height": 1024,
			"steps": 8, "cfg": 1.0, "frames": 49, "fps": 24, "prefix": "bench/x"})
		if l := Missing(w); len(l) > 0 {
			t.Fatalf("%s: placeholders left: %v", m.ID, l)
		}
		var v map[string]map[string]any
		if err := json.Unmarshal(w, &v); err != nil {
			t.Fatalf("%s: not JSON: %v", m.ID, err)
		}
		for id, node := range v {
			if node["class_type"] == nil {
				t.Fatalf("%s: node %s has no class_type", m.ID, id)
			}
		}
	}
	_ = o
	if n < 3 {
		t.Fatalf("only %d ComfyUI models in the template", n)
	}
}

func TestRenderMissingFile(t *testing.T) {
	if _, err := Render("z-image-turbo", map[string][]string{"vae": {"ae.safetensors"}}); err == nil {
		t.Fatal("no error for missing files")
	}
	if _, err := Render("nope", nil); err == nil {
		t.Fatal("no error for an unknown workflow")
	}
}

func TestQueueWait(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/prompt":
			w.Write([]byte(`{"prompt_id":"p1"}`))
		case r.URL.Path == "/history/p1":
			w.Write([]byte(`{"p1":{"status":{"status_str":"success","completed":true},"outputs":{"9":{"images":[{"filename":"a.png","subfolder":"bench","type":"output"},{"filename":"t.png","subfolder":"","type":"temp"}]}}}}`))
		case r.URL.Path == "/queue":
			w.Write([]byte(`{"queue_running":[["x"]],"queue_pending":[]}`))
		}
	}))
	defer srv.Close()
	API, OutputDir = srv.URL, "/out"
	id, err := Queue([]byte(`{"1":{"class_type":"X","inputs":{}}}`))
	if err != nil || id != "p1" {
		t.Fatalf("queue: %v %q", err, id)
	}
	out, err := Wait(id, 5*time.Second)
	if err != nil || len(out) != 1 || out[0].Path != "/out/bench/a.png" {
		t.Fatalf("wait: %v %+v", err, out)
	}
	if !Busy() {
		t.Fatal("busy")
	}
}
