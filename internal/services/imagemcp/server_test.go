package imagemcp

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testWorkflow = `{
 "3": {"class_type": "KSampler", "inputs": {"seed": "{{seed}}", "steps": "{{steps}}", "cfg": "{{cfg}}"}},
 "5": {"class_type": "EmptyLatentImage", "inputs": {"width": "{{width}}", "height": "{{height}}", "batch_size": 1}},
 "6": {"class_type": "CLIPTextEncode", "inputs": {"text": "{{prompt}}"}},
 "7": {"class_type": "CLIPTextEncode", "inputs": {"text": "{{negative}}"}},
 "9": {"class_type": "SaveImage", "inputs": {"filename_prefix": "{{prefix}}"}}
}`

var testIndex = []Entry{
	{ID: "vid", Type: "video", Default: true, Width: 832, Height: 480, Steps: 20, CFG: 5, Frames: 81, FPS: 16},
	{ID: "img-a", Type: "image", Width: 512, Height: 512, Steps: 4, CFG: 1, Negative: "blurry"},
	{ID: "img-b", Type: "image", Default: true, Width: 1024, Height: 1024, Steps: 20, CFG: 3.5},
}

// setup points the package at temp folders with the test index and workflows.
func setup(t *testing.T) {
	t.Helper()
	WorkflowDir, OutputDir = t.TempDir(), t.TempDir()
	PollEvery = 10 * time.Millisecond
	b, _ := json.Marshal(testIndex)
	_ = os.WriteFile(filepath.Join(WorkflowDir, "index.json"), b, 0644)
	for _, m := range testIndex {
		_ = os.WriteFile(filepath.Join(WorkflowDir, m.ID+".json"), []byte(testWorkflow), 0644)
	}
}

// Numbers replace the placeholder with its quotes; text becomes an escaped JSON string; placeholders inside the
// prompt stay text.
func TestFill(t *testing.T) {
	m := testIndex[1]
	p := params{Prompt: "a \"cat\"\nwith {{seed}} \\ <b>", Prefix: "mcp/img-a", Width: 640, Seed: 42, HasSeed: true}
	raw, err := fill([]byte(testWorkflow), p.values(m))
	if err != nil {
		t.Fatal(err)
	}
	var wf map[string]struct {
		Inputs map[string]any `json:"inputs"`
	}
	if err := json.Unmarshal(raw, &wf); err != nil {
		t.Fatal(err)
	}
	in := func(n, k string) any { return wf[n].Inputs[k] }
	if in("3", "seed") != 42.0 || in("3", "steps") != 4.0 || in("3", "cfg") != 1.0 || in("5", "width") != 640.0 || in("5", "height") != 512.0 {
		t.Fatalf("numbers: %s", raw)
	}
	if in("6", "text") != p.Prompt || in("7", "text") != "blurry" || in("9", "filename_prefix") != "mcp/img-a" {
		t.Fatalf("strings: %s", raw)
	}
	if !strings.Contains(string(raw), `"cfg": 1}`) {
		t.Fatalf("cfg is not a bare number: %s", raw)
	}
	// no seed: random, still a number
	p.HasSeed = false
	raw, _ = fill([]byte(testWorkflow), p.values(m))
	_ = json.Unmarshal(raw, &wf)
	if _, ok := in("3", "seed").(float64); !ok {
		t.Fatalf("random seed: %s", raw)
	}
	if _, err := fill([]byte(`{"a": {{seed}}}`), p.values(m)); err == nil {
		t.Fatal("an unquoted placeholder must give invalid JSON, not pass")
	}
}

func TestPickModel(t *testing.T) {
	for _, c := range []struct{ name, typ, want string }{
		{"", "image", "img-b"}, {"", "video", "vid"}, {"img-a", "image", "img-a"},
	} {
		if m, err := pickModel(testIndex, c.name, c.typ); err != nil || m.ID != c.want {
			t.Errorf("%q %s: %v %v", c.name, c.typ, m.ID, err)
		}
	}
	// no default: the first of the type
	if m, _ := pickModel(testIndex[:2], "", "image"); m.ID != "img-a" {
		t.Errorf("first image: %s", m.ID)
	}
	if _, err := pickModel(testIndex, "vid", "image"); err == nil || !strings.Contains(err.Error(), "generate_video") {
		t.Errorf("video as image: %v", err)
	}
	if _, err := pickModel(testIndex, "nope", "image"); err == nil {
		t.Error("unknown model accepted")
	}
	if _, err := pickModel(testIndex[:1], "", "image"); err == nil {
		t.Error("no image model: no error")
	}
}

// fakeComfy is ComfyUI's /prompt and /history: the job is listed after two polls; fail makes it end in an error.
func fakeComfy(t *testing.T, fail bool) (*httptest.Server, *[]byte) {
	var mu sync.Mutex
	var got []byte
	polls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "POST" && r.URL.Path == "/prompt":
			got, _ = io.ReadAll(r.Body)
			_, _ = io.WriteString(w, `{"prompt_id": "p1", "number": 1, "node_errors": {}}`)
		case r.URL.Path == "/history/p1":
			if polls++; polls < 3 {
				_, _ = io.WriteString(w, `{}`)
				return
			}
			if fail {
				_, _ = io.WriteString(w, `{"p1": {"outputs": {}, "status": {"status_str": "error", "completed": false, "messages": [
					["execution_start", {}], ["execution_error", {"node_id": "4", "node_type": "UNETLoader", "exception_type": "FileNotFoundError", "exception_message": "flux.gguf missing"}]]}}}`)
				return
			}
			_, _ = io.WriteString(w, `{"p1": {"outputs": {"9": {"images": [{"filename": "img-b_00001_.png", "subfolder": "mcp", "type": "output"},
				{"filename": "preview.png", "subfolder": "", "type": "temp"}]}}, "status": {"status_str": "success", "completed": true, "messages": []}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s, &got
}

func rpc(t *testing.T, url, key, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest("POST", url+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestProtocol(t *testing.T) {
	setup(t)
	srv := httptest.NewServer(Handler("K"))
	defer srv.Close()
	_, out := rpc(t, srv.URL, "K", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{}}}`)
	if r := out["result"].(map[string]any); r["protocolVersion"] != "2025-03-26" || r["capabilities"].(map[string]any)["tools"] == nil {
		t.Fatalf("initialize: %v", out)
	}
	_, out = rpc(t, srv.URL, "K", `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{}}`)
	if out["result"].(map[string]any)["protocolVersion"] != protocolVersion {
		t.Fatalf("default version: %v", out)
	}
	if code, _ := rpc(t, srv.URL, "K", `{"jsonrpc":"2.0","method":"notifications/initialized"}`); code != http.StatusAccepted {
		t.Fatalf("notification: %d", code)
	}
	_, out = rpc(t, srv.URL, "K", `{"jsonrpc":"2.0","id":"x","method":"tools/list"}`)
	tools, _ := json.Marshal(out["result"])
	for _, n := range []string{"list_models", "generate_image", "generate_video"} {
		if !strings.Contains(string(tools), `"`+n+`"`) {
			t.Fatalf("tools/list without %s: %s", n, tools)
		}
	}
	if _, out = rpc(t, srv.URL, "K", `{"jsonrpc":"2.0","id":3,"method":"ping"}`); out["id"] != 3.0 || out["result"] == nil {
		t.Fatalf("ping: %v", out)
	}
	if _, out = rpc(t, srv.URL, "K", `{"jsonrpc":"2.0","id":4,"method":"nope"}`); out["error"].(map[string]any)["code"] != -32601.0 {
		t.Fatalf("unknown method: %v", out)
	}
	_, out = rpc(t, srv.URL, "K", `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"list_models"}}`)
	if b, _ := json.Marshal(out); !strings.Contains(string(b), "img-a") || !strings.Contains(string(b), `\"type\": \"video\"`) {
		t.Fatalf("list_models: %s", b)
	}
	_, out = rpc(t, srv.URL, "K", `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"generate_image","arguments":{}}}`)
	if out["result"].(map[string]any)["isError"] != true {
		t.Fatalf("no prompt: %v", out)
	}
}

// A full generate_image: the default image model's workflow goes to ComfyUI, the answer has the URL, the path and
// the image.
func TestGenerateImage(t *testing.T) {
	setup(t)
	comfy, got := fakeComfy(t, false)
	ComfyURL = comfy.URL
	png := []byte("\x89PNG fake")
	_ = os.MkdirAll(filepath.Join(OutputDir, "mcp"), 0755)
	_ = os.WriteFile(filepath.Join(OutputDir, "mcp", "img-b_00001_.png"), png, 0644)
	srv := httptest.NewServer(Handler("K"))
	defer srv.Close()
	_, out := rpc(t, srv.URL, "K", `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"generate_image","arguments":{"prompt":"a \"red\" fox","seed":7,"width":768}}}`)
	res := out["result"].(map[string]any)
	if res["isError"] != false {
		t.Fatalf("error: %v", out)
	}
	var sent struct {
		Prompt   map[string]struct{ Inputs map[string]any } `json:"prompt"`
		ClientID string                                     `json:"client_id"`
	}
	if err := json.Unmarshal(*got, &sent); err != nil || sent.ClientID == "" {
		t.Fatalf("queued body: %v %s", err, *got)
	}
	if sent.Prompt["3"].Inputs["seed"] != 7.0 || sent.Prompt["3"].Inputs["steps"] != 20.0 || sent.Prompt["5"].Inputs["width"] != 768.0 ||
		sent.Prompt["5"].Inputs["height"] != 1024.0 || sent.Prompt["6"].Inputs["text"] != `a "red" fox` || sent.Prompt["9"].Inputs["filename_prefix"] != "mcp/img-b" {
		t.Fatalf("workflow: %s", *got)
	}
	content := res["content"].([]any)
	if len(content) != 2 {
		t.Fatalf("want text + image (the temp preview skipped): %v", content)
	}
	txt := content[0].(map[string]any)["text"].(string)
	if !strings.Contains(txt, srv.URL+"/files/mcp/img-b_00001_.png") || !strings.Contains(txt, filepath.Join(OutputDir, "mcp", "img-b_00001_.png")) {
		t.Fatalf("text: %s", txt)
	}
	img := content[1].(map[string]any)
	if img["type"] != "image" || img["mimeType"] != "image/png" || img["data"] != base64.StdEncoding.EncodeToString(png) {
		t.Fatalf("image: %v", img)
	}
}

// ComfyUI's execution error reaches the model as a tool error.
func TestGenerateError(t *testing.T) {
	setup(t)
	comfy, _ := fakeComfy(t, true)
	ComfyURL = comfy.URL
	srv := httptest.NewServer(Handler("K"))
	defer srv.Close()
	_, out := rpc(t, srv.URL, "K", `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"generate_video","arguments":{"prompt":"waves"}}}`)
	res := out["result"].(map[string]any)
	b, _ := json.Marshal(res)
	if res["isError"] != true || !strings.Contains(string(b), "flux.gguf missing") || !strings.Contains(string(b), "UNETLoader") {
		t.Fatalf("error not reported: %s", b)
	}
}

func get(t *testing.T, u, key string) int {
	t.Helper()
	req, _ := http.NewRequest("GET", u, nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestAuth(t *testing.T) {
	setup(t)
	_ = os.WriteFile(filepath.Join(OutputDir, "a.png"), []byte("x"), 0644)
	srv := httptest.NewServer(Handler("K"))
	defer srv.Close()
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	if code, _ := rpc(t, srv.URL, "", ping); code != 401 {
		t.Errorf("no key: %d", code)
	}
	if code, _ := rpc(t, srv.URL, "wrong", ping); code != 401 {
		t.Errorf("wrong key: %d", code)
	}
	if code := get(t, srv.URL+"/mcp?key=K", ""); code != 401 {
		t.Errorf("?key= on /mcp: %d", code) // only /files takes the query key
	}
	if code := get(t, srv.URL+"/mcp", "K"); code != http.StatusMethodNotAllowed {
		t.Errorf("GET /mcp: %d", code)
	}
	for u, want := range map[string]int{"/files/a.png": 401, "/files/a.png?key=bad": 401, "/files/a.png?key=K": 200} {
		if code := get(t, srv.URL+u, ""); code != want {
			t.Errorf("%s: %d, want %d", u, code, want)
		}
	}
	if code := get(t, srv.URL+"/files/a.png", "K"); code != 200 {
		t.Errorf("header key on /files: %d", code)
	}
}

// /files serves the output folder only: no .., no symlink out of it, no directories.
func TestFilesTraversal(t *testing.T) {
	setup(t)
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0644)
	_ = os.MkdirAll(filepath.Join(OutputDir, "mcp"), 0755)
	_ = os.WriteFile(filepath.Join(OutputDir, "mcp", "v.mp4"), []byte("v"), 0644)
	_ = os.Symlink(filepath.Join(outside, "secret"), filepath.Join(OutputDir, "link"))
	srv := httptest.NewServer(Handler("K"))
	defer srv.Close()
	rel, _ := filepath.Rel(OutputDir, filepath.Join(outside, "secret"))
	for _, u := range []string{"/files/" + rel, "/files/..%2f" + filepath.Base(outside) + "%2fsecret", "/files/%2e%2e/secret", "/files/link", "/files/mcp", "/files/"} {
		req, _ := http.NewRequest("GET", srv.URL+u, nil)
		req.Header.Set("Authorization", "Bearer K")
		c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == 200 || string(b) == "s" {
			t.Errorf("%s: served (%d %q)", u, resp.StatusCode, b)
		}
	}
	if code := get(t, srv.URL+"/files/mcp/v.mp4", "K"); code != 200 {
		t.Errorf("subfolder file: %d", code)
	}
}
