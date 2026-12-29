// Package imagemcp is the image route of the ComfyUI models: a small MCP server (streamable HTTP, JSON answers, no
// SSE) with the tools list_models, generate_image and generate_video, and /files/<name> for the files they write.
// It fills the model's API workflow (written by the models Apply), queues it in ComfyUI and waits for the result.
// Lemonade's own image models are served by Lemonade's MCP server, not here.
package imagemcp

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// The ComfyUI address and folders; variables so tests can use an httptest server and temp dirs.
var (
	ComfyURL     = "http://127.0.0.1:8188"
	WorkflowDir  = "/var/lib/comfyui/api-workflows"
	OutputDir    = "/var/lib/comfyui/output"
	PollEvery    = time.Second
	ImageTimeout = 10 * time.Minute
	VideoTimeout = 30 * time.Minute
)

const (
	protocolVersion = "2025-06-18"
	inlineMax       = 8 << 20 // images up to this size are also returned inline (MCP image content)
)

// Handler is the MCP endpoint (/mcp) and the file route (/files/) guarded by the key ("" = no key, like Lemonade
// with api_key none).
func Handler(key string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r, key, false) {
			unauthorized(w)
			return
		}
		if r.Method != "POST" { // no SSE stream (allowed by the spec: GET answers 405)
			w.Header().Set("Allow", "POST")
			http.Error(w, "POST JSON-RPC messages to /mcp", http.StatusMethodNotAllowed)
			return
		}
		serveRPC(w, r)
	})
	mux.HandleFunc("/files/", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r, key, true) { // ?key= too: a browser or an <img> link cannot send a header
			unauthorized(w)
			return
		}
		serveFile(w, r)
	})
	return mux
}

// Serve listens on addr (host:port) until it fails.
func Serve(addr, key string) error {
	if key == "" {
		log.Printf("no Lemonade API key: the image MCP server accepts every request (like Lemonade without a key)")
	}
	log.Printf("image MCP server on http://%s/mcp (ComfyUI %s, workflows %s)", addr, ComfyURL, WorkflowDir)
	s := &http.Server{Addr: addr, Handler: Handler(key), ReadHeaderTimeout: 10 * time.Second}
	return s.ListenAndServe()
}

func authorized(r *http.Request, key string, queryKey bool) bool {
	if key == "" {
		return true
	}
	got := ""
	if a := r.Header.Get("Authorization"); len(a) > 7 && strings.EqualFold(a[:7], "bearer ") {
		got = strings.TrimSpace(a[7:])
	} else if queryKey {
		got = r.URL.Query().Get("key")
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(key)) == 1
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="llm-image-mcp"`)
	http.Error(w, "Authorization: Bearer <Lemonade API key> needed (sudo llm-provision key)", http.StatusUnauthorized)
}

// serveFile sends a file below OutputDir. os.Root refuses paths (and symlinks) that leave the folder.
func serveFile(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/files/")
	if rel == "" || strings.Contains(rel, "\\") || path.IsAbs(rel) || path.Clean(rel) != rel || strings.HasPrefix(rel, "../") || rel == ".." {
		http.Error(w, "bad file name", http.StatusBadRequest)
		return
	}
	root, err := os.OpenRoot(OutputDir)
	if err != nil {
		http.Error(w, "no output folder", http.StatusNotFound)
		return
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	http.ServeContent(w, r, st.Name(), st.ModTime(), f)
}

// ---- JSON-RPC ----

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func serveRPC(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		http.Error(w, "cannot read the request", http.StatusBadRequest)
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil || req.JSONRPC != "2.0" || req.Method == "" {
		writeRPC(w, json.RawMessage("null"), nil, &rpcError{-32700, "not a JSON-RPC 2.0 request"})
		return
	}
	if len(req.ID) == 0 || string(req.ID) == "null" { // a notification (notifications/initialized, cancelled): no answer
		w.WriteHeader(http.StatusAccepted)
		return
	}
	res, rerr := dispatch(r.Context(), baseURL(r), req)
	writeRPC(w, req.ID, res, rerr)
}

func writeRPC(w http.ResponseWriter, id json.RawMessage, res any, rerr *rpcError) {
	out := map[string]any{"jsonrpc": "2.0", "id": id}
	if rerr != nil {
		out["error"] = rerr
	} else {
		out["result"] = res
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// baseURL is how the client reached this server (the file URLs use the same host).
func baseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func dispatch(ctx context.Context, base string, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		v := protocolVersion
		if p.ProtocolVersion != "" {
			v = p.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "llm-provision-images", "version": "1"},
			"instructions":    "Image and video generation with the ComfyUI models of this server. list_models shows them; generate_image / generate_video return the file URL (send the same Bearer key, or add ?key=) and the path on the server.",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": toolList()}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{-32602, "bad params: " + err.Error()}
		}
		content, err := callTool(ctx, base, p.Name, p.Arguments)
		if errors.Is(err, errUnknownTool) {
			return nil, &rpcError{-32602, err.Error()}
		}
		if err != nil { // a tool error goes to the model as a result, so it can react
			return map[string]any{"content": []any{text(err.Error())}, "isError": true}, nil
		}
		return map[string]any{"content": content, "isError": false}, nil
	}
	return nil, &rpcError{-32601, "method not found: " + req.Method}
}

// ---- tools ----

var errUnknownTool = errors.New("unknown tool")

func toolList() []any {
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	num := func(d string) map[string]any { return map[string]any{"type": "integer", "description": d} }
	common := func(extra map[string]any, typ string) map[string]any {
		props := map[string]any{
			"prompt":   str("what to show (English works best)"),
			"model":    str("a " + typ + " model id from list_models; empty = the default " + typ + " model"),
			"negative": str("what to avoid (empty = the model's default)"),
			"width":    num("pixels (empty = the model's default)"),
			"height":   num("pixels (empty = the model's default)"),
			"seed":     num("same seed + same settings = same result (empty = random)"),
		}
		for k, v := range extra {
			props[k] = v
		}
		return map[string]any{"type": "object", "properties": props, "required": []string{"prompt"}}
	}
	return []any{
		map[string]any{"name": "list_models", "description": "The installed ComfyUI image and video models with their default sizes.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
		map[string]any{"name": "generate_image", "description": "Generate an image with a ComfyUI model. Returns its URL and path on the server, and the image.",
			"inputSchema": common(map[string]any{"steps": num("sampling steps (empty = the model's default)")}, "image")},
		map[string]any{"name": "generate_video", "description": "Generate a video with a ComfyUI model (takes minutes). Returns its URL and path on the server.",
			"inputSchema": common(map[string]any{"frames": num("number of frames (empty = the model's default)"), "fps": num("frames per second (empty = the model's default)")}, "video")},
	}
}

func text(s string) map[string]any { return map[string]any{"type": "text", "text": s} }

type genArgs struct {
	Prompt   string `json:"prompt"`
	Model    string `json:"model"`
	Negative string `json:"negative"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Steps    int    `json:"steps"`
	Frames   int    `json:"frames"`
	FPS      int    `json:"fps"`
	Seed     *int64 `json:"seed"`
}

func callTool(ctx context.Context, base, name string, raw json.RawMessage) ([]any, error) {
	switch name {
	case "list_models":
		idx, err := readIndex()
		if err != nil {
			return nil, err
		}
		b, _ := json.MarshalIndent(idx, "", "  ")
		return []any{text(string(b))}, nil
	case "generate_image", "generate_video":
		var a genArgs
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, fmt.Errorf("bad arguments: %v", err)
			}
		}
		return generate(ctx, base, strings.TrimPrefix(name, "generate_"), a)
	}
	return nil, fmt.Errorf("%w: %s", errUnknownTool, name)
}

func generate(ctx context.Context, base, typ string, a genArgs) ([]any, error) {
	if strings.TrimSpace(a.Prompt) == "" {
		return nil, fmt.Errorf("prompt is required")
	}
	idx, err := readIndex()
	if err != nil {
		return nil, err
	}
	m, err := pickModel(idx, a.Model, typ)
	if err != nil {
		return nil, err
	}
	wfb, err := os.ReadFile(filepath.Join(WorkflowDir, filepath.Base(m.ID)+".json"))
	if err != nil {
		return nil, fmt.Errorf("workflow of %s: %v (run sudo llm-provision models, Apply, to write it again)", m.ID, err)
	}
	p := params{Prompt: a.Prompt, Negative: a.Negative, Prefix: "mcp/" + m.ID, Width: a.Width, Height: a.Height,
		Steps: a.Steps, Frames: a.Frames, FPS: a.FPS}
	if a.Seed != nil {
		p.Seed, p.HasSeed = *a.Seed, true
	}
	wf, err := fill(wfb, p.values(m))
	if err != nil {
		return nil, fmt.Errorf("workflow of %s: %v", m.ID, err)
	}
	if err := onGPU(ctx, m.GPU); err != nil {
		return nil, fmt.Errorf("%s runs on the %s: %v", m.ID, m.GPU, err)
	}
	id, err := queue(ctx, wf)
	if err != nil {
		return nil, err
	}
	timeout := ImageTimeout
	if typ == "video" {
		timeout = VideoTimeout
	}
	outs, err := wait(ctx, id, timeout)
	if err != nil {
		return nil, err
	}
	if len(outs) == 0 {
		return nil, fmt.Errorf("ComfyUI finished job %s but wrote no file (does the workflow of %s have a save node?)", id, m.ID)
	}
	var content []any
	for _, o := range outs {
		rel := path.Join(o.Subfolder, o.Filename)
		abs := filepath.Join(OutputDir, filepath.FromSlash(rel))
		content = append(content, text(fmt.Sprintf("%s (%s): %s/files/%s\npath on the server: %s", typ, m.ID, base, rel, abs)))
		if typ != "image" {
			continue
		}
		if st, err := os.Stat(abs); err == nil && st.Size() < inlineMax {
			if b, err := os.ReadFile(abs); err == nil {
				mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(abs)))
				if mt == "" {
					mt = "image/png"
				}
				content = append(content, map[string]any{"type": "image", "data": base64.StdEncoding.EncodeToString(b), "mimeType": mt})
			}
		}
	}
	return content, nil
}
