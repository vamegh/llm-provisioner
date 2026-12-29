package imagemcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// output is one file ComfyUI wrote for a job.
type output struct {
	Filename  string `json:"filename"`
	Subfolder string `json:"subfolder"`
	Type      string `json:"type"` // output | temp (previews; skipped)
}

var httpClient = &http.Client{Timeout: 30 * time.Second}

// queue sends a filled workflow to ComfyUI and returns its prompt id.
func queue(ctx context.Context, wf json.RawMessage) (string, error) {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	body, _ := json.Marshal(map[string]any{"prompt": wf, "client_id": "llm-image-mcp-" + hex.EncodeToString(b)})
	req, _ := http.NewRequestWithContext(ctx, "POST", ComfyURL+"/prompt", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("ComfyUI does not answer at %s (is comfyui.service running?): %v", ComfyURL, err)
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var r struct {
		PromptID string `json:"prompt_id"`
		Error    any    `json:"error"`
		NodeErr  any    `json:"node_errors"`
	}
	_ = json.Unmarshal(rb, &r)
	if resp.StatusCode != 200 || r.PromptID == "" {
		// a workflow ComfyUI rejects (missing model file, unknown node): its own message
		return "", fmt.Errorf("ComfyUI refused the workflow (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(rb)))
	}
	return r.PromptID, nil
}

// wait polls /history/<id> until the job finished and returns its output files, or ComfyUI's error.
func wait(ctx context.Context, id string, timeout time.Duration) ([]output, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		outs, done, err := history(ctx, id)
		if done || err != nil {
			return outs, err
		}
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return nil, fmt.Errorf("ComfyUI job %s did not finish within %s (it may still run: see the ComfyUI queue)", id, timeout)
			}
			return nil, ctx.Err()
		case <-time.After(PollEvery):
		}
	}
}

// history reads one job's entry; done is false while the job is queued or running (ComfyUI lists it only then).
func history(ctx context.Context, id string) ([]output, bool, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", ComfyURL+"/history/"+id, nil)
	resp, err := httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, nil // the caller reports the timeout
		}
		return nil, false, fmt.Errorf("ComfyUI history: %v", err)
	}
	defer resp.Body.Close()
	var h map[string]struct {
		Outputs map[string]map[string]json.RawMessage `json:"outputs"`
		Status  struct {
			StatusStr string            `json:"status_str"`
			Completed bool              `json:"completed"`
			Messages  []json.RawMessage `json:"messages"`
		} `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&h); err != nil {
		return nil, false, fmt.Errorf("ComfyUI history: %v", err)
	}
	j, ok := h[id]
	if !ok {
		return nil, false, nil
	}
	if j.Status.StatusStr == "error" {
		return nil, true, fmt.Errorf("ComfyUI job failed: %s", errorText(j.Status.Messages))
	}
	if !j.Status.Completed && j.Status.StatusStr != "success" {
		return nil, false, nil
	}
	// every list of files in a node's output: "images" (also SaveVideo / animated), "gifs" (VideoHelperSuite), ...
	var outs []output
	for _, node := range j.Outputs {
		for _, v := range node {
			var files []output
			if json.Unmarshal(v, &files) != nil {
				continue
			}
			for _, f := range files {
				if f.Filename != "" && (f.Type == "output" || f.Type == "") {
					outs = append(outs, f)
				}
			}
		}
	}
	return outs, true, nil
}

// errorText is ComfyUI's execution_error message(s) from a history status (["execution_error", {...}] pairs).
func errorText(msgs []json.RawMessage) string {
	var parts []string
	for _, m := range msgs {
		var pair []json.RawMessage
		if json.Unmarshal(m, &pair) != nil || len(pair) != 2 {
			continue
		}
		var kind string
		_ = json.Unmarshal(pair[0], &kind)
		if kind != "execution_error" && kind != "execution_interrupted" {
			continue
		}
		var d struct {
			NodeType string `json:"node_type"`
			NodeID   string `json:"node_id"`
			ExcType  string `json:"exception_type"`
			ExcMsg   string `json:"exception_message"`
		}
		_ = json.Unmarshal(pair[1], &d)
		if kind == "execution_interrupted" {
			parts = append(parts, "interrupted")
			continue
		}
		parts = append(parts, strings.TrimSpace(fmt.Sprintf("node %s (%s): %s %s", d.NodeID, d.NodeType, d.ExcType, d.ExcMsg)))
	}
	if len(parts) == 0 {
		return "no message (journalctl -u comfyui)"
	}
	return strings.Join(parts, "; ")
}
