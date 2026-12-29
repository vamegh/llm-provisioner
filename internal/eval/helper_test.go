package eval

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
)

// The answers of the runs of the earlier Python helper test (testdata/helper-python-verdicts.json) get the same
// verdicts here.
func TestHelperScoringMatchesPython(t *testing.T) {
	b, err := os.ReadFile("testdata/helper-python-verdicts.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		File, Job, Answer string
		Run               *int
		Score             map[string]any
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range cases {
		name := c.File + " " + c.Job
		if c.Run != nil {
			name += " run " + strconv.Itoa(*c.Run+1)
		}
		ok, _ := c.Score["ok"].(bool)
		switch {
		case c.Job == "summary":
			continue // not scored by the Python version
		case c.Job == "title" || c.Job == "bug":
			if v := scorePlain(c.Job, c.Answer); v.OK() != ok {
				t.Errorf("%s: ok %v, Python %v (%q)", name, v.OK(), ok, c.Answer)
			}
			if c.Job == "title" && scorePlain(c.Job, c.Answer).Words != int(c.Score["words"].(float64)) {
				t.Errorf("%s: words differ", name)
			}
		case c.Job == "code" || c.Job == "json":
			v := scorePlain(c.Job, c.Answer)
			if v.Points != int(c.Score["points"].(float64)) {
				t.Errorf("%s: %d points, Python %v (%q)", name, v.Points, c.Score["points"], c.Answer)
			}
			if c.Job == "json" && v.Checks["valid"] != c.Score["valid"].(bool) {
				t.Errorf("%s: valid %v, Python %v", name, v.Checks["valid"], c.Score["valid"])
			}
			if c.Job == "code" && v.Checks["says_sshd_config"] != c.Score["says_sshd_config"].(bool) {
				t.Errorf("%s: says_sshd_config differs", name)
			}
		case strings.HasPrefix(c.Job, "tools"):
			if v := scoreTool(c.Job, c.Answer); v.OK() != ok {
				t.Errorf("%s: ok %v, Python %v (%q)", name, v.OK(), ok, c.Answer)
			}
		case strings.HasPrefix(c.Job, "explore"):
			if v := scoreExplore(c.Job, c.Answer); v.OK() != ok {
				t.Errorf("%s: ok %v, Python %v (%q)", name, v.OK(), ok, c.Answer)
			}
		case strings.HasPrefix(c.Job, "vision"):
			v := scoreVision(c.Job, c.Answer)
			for k, want := range c.Score {
				if v.Checks[k] != want.(bool) {
					t.Errorf("%s: %s %v, Python %v (%q)", name, k, v.Checks[k], want, c.Answer)
				}
			}
		default:
			t.Errorf("%s: unknown job", name)
		}
		n++
	}
	if n < 150 {
		t.Fatalf("only %d answers compared", n)
	}
}

func TestHelperScoreSummaryFormat(t *testing.T) {
	five := "* a\n* b\n- c\n1. d\n• e"
	if !scorePlain("summary", five).OK() || scorePlain("summary", "* a\n* b").OK() || scorePlain("summary", "a\nb\nc\nd\ne").OK() {
		t.Fatal("summary format")
	}
}

// All points: 100 with and without vision; nothing: 0; the weights add up to 100.
func TestHelperScoreWeights(t *testing.T) {
	w := config.HelperEvalMax
	if w.Tools+w.Explore+w.Code+w.JSON+w.Title+w.Vision != 100 {
		t.Fatal("the weights do not add up to 100")
	}
	full := func(vision bool) map[string]*helperJob {
		j := map[string]*helperJob{}
		for _, n := range []string{"title", "summary", "code", "bug", "json", "vision", "vision2"} {
			v := verdict{Points: 3, Of: 3}
			j[n] = &helperJob{Score: &v, helperStats: helperStats{Seconds: 0.5, GenTPS: 100}}
		}
		for _, n := range []string{"tools1", "tools2", "explore1", "explore2", "explore3"} {
			j[n] = &helperJob{OK: 3, Of: 3, Runs: make([]toolRun, 3)}
		}
		if !vision {
			delete(j, "vision")
			delete(j, "vision2")
		}
		return j
	}
	if r := helperScore(full(true), true); r.Score != 100 || r.Vision != 20 || r.Seconds != 0.5 || r.TPS != 100 || r.Thinking || r.Failed != 0 {
		t.Fatalf("%+v", r)
	}
	if r := helperScore(full(false), false); r.Score != 100 || r.Vision != 0 {
		t.Fatalf("%+v", r)
	}
	j := full(false)
	j["explore1"].OK, j["title"].Error, j["title"].ReasoningChars = 0, "HTTP 500", 10
	r := helperScore(j, false)
	if r.Explore != 20 || r.Failed != 1 || !r.Thinking || r.Score != 87.5 {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(r.Summary(), "helper score 88") {
		t.Fatal(r.Summary())
	}
}

func TestHelperExploreTools(t *testing.T) {
	s := helperRepo()
	if len(s.files) != 78 {
		t.Fatalf("%d files in the snapshot", len(s.files))
	}
	for p := range s.files {
		if !strings.HasSuffix(p, ".go") {
			t.Fatalf("%s: not a .go name", p)
		}
	}
	if out, _ := s.run("list_dir", map[string]any{"path": "."}); out != "cmd/\ninternal/" {
		t.Fatalf("root: %q", out)
	}
	if out, _ := s.run("list_dir", map[string]any{"path": "/internal/services/models"}); !strings.Contains(out, "pairing.go") {
		t.Fatalf("models: %q", out)
	}
	for _, p := range []string{"../", "../../etc/passwd", "internal/../../x", ".."} {
		if out, _ := s.run("read_file", map[string]any{"path": p}); !strings.HasPrefix(out, "error:") {
			t.Fatalf("read_file %s: %q", p, out)
		}
		if out, _ := s.run("list_dir", map[string]any{"path": p}); !strings.HasPrefix(out, "error:") {
			t.Fatalf("list_dir %s: %q", p, out)
		}
		if out, _ := s.run("grep", map[string]any{"pattern": "root", "path": p}); !strings.HasPrefix(out, "error:") {
			t.Fatalf("grep %s: %q", p, out)
		}
	}
	out, _ := s.run("grep", map[string]any{"pattern": "func "})
	l := strings.Split(out, "\n")
	if len(l) != grepLimit+1 || !strings.HasSuffix(l[grepLimit], "more matches)") {
		t.Fatalf("grep limit: %d lines, last %q", len(l), l[len(l)-1])
	}
	if out, _ := s.run("grep", map[string]any{"pattern": "func rocmForEGPU"}); !strings.HasPrefix(out, "internal/services/models/pairing.go:") {
		t.Fatalf("grep: %q", out)
	}
	if out, _ := s.run("grep", map[string]any{"pattern": "("}); !strings.HasPrefix(out, "error: bad pattern") {
		t.Fatalf("bad pattern: %q", out)
	}
	out, _ = s.run("read_file", map[string]any{"path": "internal/services/models/menu.go", "start": "1", "end": 5000.0})
	if l := strings.Split(out, "\n"); len(l) != readLimit+1 || !strings.HasPrefix(l[0], "1: package models") || !strings.HasPrefix(l[readLimit], "(file has ") {
		t.Fatalf("read_file: %d lines, %q", len(l), l[0])
	}
	if _, known := s.run("rm", nil); known {
		t.Fatal("an unknown tool is known")
	}
}

func TestHelperToyTools(t *testing.T) {
	if out, _ := runToyTool("search", map[string]any{"text": "TODO"}); strings.Count(out, "\n") != 3 {
		t.Fatalf("%q", out)
	}
	if out, _ := runToyTool("read_file", map[string]any{"path": "./internal/config/config.go"}); !strings.Contains(out, "9464") {
		t.Fatalf("%q", out)
	}
	if out, _ := runToyTool("list_files", map[string]any{"dir": "./internal/"}); strings.Count(out, "\n") != 2 {
		t.Fatalf("%q", out)
	}
}

func TestHelperImages(t *testing.T) {
	for _, c := range []struct {
		b    []byte
		w, h int
	}{{VisionImage(), 960, 420}, {TableImage(), 820, 300}} {
		img, err := png.Decode(bytes.NewReader(c.b))
		if err != nil {
			t.Fatal(err)
		}
		if s := img.Bounds().Size(); s.X != c.w || s.Y != c.h {
			t.Fatalf("size %v", s)
		}
	}
	img, _ := png.Decode(bytes.NewReader(VisionImage()))
	for i := 0; i < 3; i++ { // the circles' centres are red, the gaps between them are not
		if r, g, _, _ := img.At(90+i*90, 310).RGBA(); r>>8 != 220 || g>>8 != 40 {
			t.Fatalf("circle %d not red", i+1)
		}
		if r, _, _, _ := img.At(135+i*90, 310).RGBA(); r>>8 == 220 {
			t.Fatalf("no gap after circle %d", i+1)
		}
	}
	lit := 0 // the text is drawn: light pixels in the first line, inside the image
	for x := 0; x < 960; x++ {
		for y := 24; y < 45; y++ {
			if r, _, _, _ := img.At(x, y).RGBA(); r>>8 == 230 {
				lit++
			}
		}
	}
	if lit < 500 || 24+len(visionLines[4])*6*glyphScale > 960 {
		t.Fatalf("text: %d pixels", lit)
	}
}

// A full tool loop against a fake Lemonade: the model reads a file, then answers.
func TestHelperToolLoopFakeLemonade(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		bodies = append(bodies, body)
		msgs := body["messages"].([]any)
		last := msgs[len(msgs)-1].(map[string]any)
		if last["role"] == "user" {
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"reasoning_content":"look",`+
				`"tool_calls":[{"id":"c1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"internal/config/config.go\"}"}},`+
				`{"id":"c2","type":"function","function":{"name":"delete","arguments":"{}"}}]}}],"usage":{"prompt_tokens":300,"completion_tokens":20}}`)
			return
		}
		ans := "unknown"
		if strings.Contains(msgs[len(msgs)-2].(map[string]any)["content"].(string), "defaultMetricsPort = 9464") {
			ans = "Port 9464, set by defaultMetricsPort in internal/config/config.go; MD_METRICS_PORT changes it."
		}
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"`+ans+`"}}],`+
			`"usage":{"prompt_tokens":500,"completion_tokens":30},"timings":{"predicted_per_second":120.5,"prompt_per_second":900}}`)
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	o := config.Defaults()
	o.Port, _ = strconv.Atoi(port)
	e := &env.Env{O: o}
	r := toolLoop(e, "user.h", toolSystem, toolJobs[0][1], toyTools, runToyTool, toolTurns)
	r.Score = scoreTool("tools1", r.Answer)
	if r.Error != "" || !r.Score.OK() || r.Calls != 2 || r.BadCalls != 1 || r.Turns != 2 || r.ReasoningChars != 4 || r.MaxPromptTokens != 500 {
		t.Fatalf("%+v", r)
	}
	if len(bodies) != 2 || bodies[0]["tools"] == nil || bodies[0]["model"] != "user.h" {
		t.Fatalf("requests %v", bodies)
	}
	m := bodies[1]["messages"].([]any)
	if len(m) != 5 || m[2].(map[string]any)["tool_calls"] == nil || m[3].(map[string]any)["tool_call_id"] != "c1" ||
		!strings.HasPrefix(m[4].(map[string]any)["content"].(string), "error: unknown tool") {
		t.Fatalf("messages %v", m)
	}
	msg, st := helperChat(e, "user.h", []any{map[string]any{"role": "user", "content": "x"}}, nil, 10)
	if st.Error != "" || len(msg.Calls) != 2 || st.PromptTokens != 300 || st.ReasoningChars != 4 || st.Finish != "tool_calls" {
		t.Fatalf("%+v %+v", msg, st)
	}
	srv.Close()
	if _, st := helperChat(e, "user.h", nil, nil, 10); st.Error == "" {
		t.Fatal("a closed server gives no error")
	}
}
