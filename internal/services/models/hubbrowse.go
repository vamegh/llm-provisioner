package models

// Browsing Hugging Face for the Update menu: the most downloaded models of a kind (llama.cpp GGUF, vLLM, speech
// to text, voice) that this machine can run, their publishers, and the details of one model.

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/sys"
)

// hubKinds are the kinds of model the Update menu browses.
var hubKinds = []struct{ key, label, help string }{
	{"gguf", "llama.cpp (GGUF) models", "Chat models as GGUF files, run by llama.cpp on this machine's GPUs. The tool downloads them itself."},
	{"vllm", "vLLM models", "Chat models in their Hugging Face format (FP16, FP8, AWQ), run by Lemonade's vLLM backend. Lemonade downloads them. Needs vLLM turned on in setup."},
	{"stt", "Speech to text models", "Whisper models in whisper.cpp format (ggml-*.bin), run by Lemonade's whisper.cpp backend."},
	{"tts", "Voice models", "Kokoro voices in the layout Lemonade's Kokoro backend reads: index.json, kokoro-*.onnx and voices-*.bin (the layout of its built-in voice)."},
	{hubEngineKind, "Lemonade engine models", "The chat models of Lemonade's own registry for the engines installed in setup (Gufo, Loom, Halogen, DS4, ROCm FPX, Strata): Loom packages, Halogen's .hgn builds, the GGUFs DS4 and Gufo pin. Lemonade downloads and runs them, on the iGPU. PUBLISHER is the engine; Enter on it shows one engine's models."},
}

func hubKindLabel(k string) string {
	for _, x := range hubKinds {
		if x.key == k {
			return x.label
		}
	}
	return k
}

// hubPage and hubMax: models per page, and the most a list holds.
const (
	hubPage = 100
	hubMax  = 1000
)

// hubModel is one Hugging Face repo in a list.
type hubModel struct {
	ID, Author, Updated, Created, Pipeline, License string
	Downloads, Likes                                int
	Params                                          float64 // parameter count (0 = unknown)
	SizeGB                                          float64 // smallest build that fits (estimate for GGUF, from the file list otherwise)
	Arch                                            string
	Ctx                                             int
	Base                                            []string // the models it is built from (base_model)
	Files                                           []string // speech models: the files that are builds
	Official                                        bool     // the publisher made the model (it is the base model's account, or there is none)
	Recipe, Checkpoint                              string   // Lemonade engine models: the recipe and what Lemonade downloads
	Labels                                          []string // Lemonade engine models: Lemonade's labels (chat, vision, tool-calling, ...)
}

type hubJSON struct {
	ID           string `json:"id"`
	Author       string `json:"author"`
	Downloads    int    `json:"downloads"`
	Likes        int    `json:"likes"`
	LastModified string `json:"lastModified"`
	CreatedAt    string `json:"createdAt"`
	Pipeline     string `json:"pipeline_tag"`
	GGUF         *struct {
		Total float64 `json:"total"`
		Arch  string  `json:"architecture"`
		Ctx   int     `json:"context_length"`
	} `json:"gguf"`
	Safetensors *struct {
		Parameters map[string]float64 `json:"parameters"`
		Total      float64            `json:"total"`
	} `json:"safetensors"`
	CardData struct {
		BaseModel any `json:"base_model"`
		License   any `json:"license"`
	} `json:"cardData"`
	Siblings []struct {
		Name string `json:"rfilename"`
	} `json:"siblings"`
}

// dtypeBytes is the storage size of one parameter of a safetensors dtype.
var dtypeBytes = map[string]float64{"F64": 8, "I64": 8, "U64": 8, "F32": 4, "I32": 4, "U32": 4, "F16": 2, "BF16": 2, "I16": 2, "U16": 2,
	"F8_E4M3": 1, "F8_E5M2": 1, "I8": 1, "U8": 1, "BOOL": 1}

var (
	whisperFileRe = regexp.MustCompile(`(^|/)ggml-[^/]*\.bin$`)
	kokoroOnnxRe  = regexp.MustCompile(`^kokoro[^/]*\.onnx$`)
	kokoroVoiceRe = regexp.MustCompile(`^voices[^/]*\.bin$`)
)

func (j hubJSON) model() hubModel {
	m := hubModel{ID: j.ID, Author: j.Author, Downloads: j.Downloads, Likes: j.Likes, Pipeline: j.Pipeline, License: strings.Join(anyStrings(j.CardData.License), ", ")}
	if m.Author == "" {
		m.Author, _, _ = strings.Cut(j.ID, "/")
	}
	m.Updated, _, _ = strings.Cut(j.LastModified, "T")
	m.Created, _, _ = strings.Cut(j.CreatedAt, "T")
	m.Base = anyStrings(j.CardData.BaseModel)
	if j.GGUF != nil {
		m.Params, m.Arch, m.Ctx = j.GGUF.Total, j.GGUF.Arch, j.GGUF.Ctx
	}
	if j.Safetensors != nil {
		if m.Params == 0 {
			m.Params = j.Safetensors.Total
		}
		var bytes float64
		for dt, n := range j.Safetensors.Parameters {
			bytes += n * sys.OrFloat(dtypeBytes[strings.ToUpper(dt)], 2)
		}
		if j.GGUF == nil {
			m.SizeGB = bytes / 1e9
		}
	}
	for _, s := range j.Siblings {
		m.Files = append(m.Files, s.Name)
	}
	return m
}

// anyStrings reads a card field that is a string or a list of strings.
func anyStrings(v any) []string {
	switch b := v.(type) {
	case string:
		return []string{b}
	case []any:
		var l []string
		for _, x := range b {
			if s, ok := x.(string); ok {
				l = append(l, s)
			}
		}
		return l
	}
	return nil
}

// officialAccounts are always official: Hugging Face itself and the llama.cpp team.
var officialAccounts = map[string]bool{"huggingface": true, "ggml-org": true}

var (
	baseCache   = map[string][]string{}
	baseCacheMu sync.Mutex
)

// baseModels reads a repo's base models (its card's base_model; cached).
func baseModels(repo string) []string {
	baseCacheMu.Lock()
	if v, ok := baseCache[repo]; ok {
		baseCacheMu.Unlock()
		return v
	}
	baseCacheMu.Unlock()
	var l []string
	if b, err := sys.HTTPGet("https://huggingface.co/api/models/"+repo, hfHeaders()); err == nil {
		var x struct {
			CardData struct {
				BaseModel any `json:"base_model"`
			} `json:"cardData"`
		}
		if json.Unmarshal(b, &x) == nil {
			l = anyStrings(x.CardData.BaseModel)
		}
	}
	baseCacheMu.Lock()
	baseCache[repo] = l
	baseCacheMu.Unlock()
	return l
}

func accountOf(repo string) string { a, _, _ := strings.Cut(repo, "/"); return a }

// isOfficial: the publisher is Hugging Face or ggml-org, or it made the original model. The original is found by
// following the base models back (at most 6 steps); it must belong to the same account all the way, and that
// account must be an organisation (a person who uploads a fine-tune without naming its base is not the maker).
func isOfficial(m hubModel) bool {
	if officialAccounts[strings.ToLower(m.Author)] {
		return true
	}
	base := m.Base
	for step := 0; step < 6 && len(base) > 0; step++ {
		if !strings.EqualFold(accountOf(base[0]), m.Author) {
			return false // the original comes from another account
		}
		base = baseModels(base[0])
	}
	p, err := publisherInfo(m.Author)
	return err == nil && p != nil && p.Org
}

// markOfficial sets Official on the repos of the model's maker (isOfficial), 8 checks at a time.
func markOfficial(l []hubModel) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i := range l {
		if len(l[i].Base) > 0 && !strings.EqualFold(accountOf(l[i].Base[0]), l[i].Author) && !officialAccounts[strings.ToLower(l[i].Author)] {
			continue // built from another account's model: not official, nothing to read
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			l[i].Official = isOfficial(l[i])
		}(i)
	}
	wg.Wait()
}

// hubLimit is the memory a model of a kind may need on this machine (GB of files): the best GPU set for
// llama.cpp, the iGPU alone for vLLM; 4 GiB stay for the context.
func hubLimit(e *env.Env, kind string) float64 {
	if kind == "vllm" {
		return float64(limitOne(e)-4) / 0.9313
	}
	return float64(bestLimit(e)-4) / 0.9313
}

// ggufBytesPerParam estimates the size of a 4-bit GGUF build (about 4.5 bits per parameter): the list does not
// give file sizes, so a GGUF model is shown when its 4-bit build would fit; the details list the real builds.
const ggufBytesPerParam = 0.5625

// runnable keeps the models of a kind this machine can run and sets their size.
func runnable(e *env.Env, kind string, m *hubModel) bool {
	limit := hubLimit(e, kind)
	switch kind {
	case "gguf":
		if nonChatRe.MatchString(m.ID) || (m.Pipeline != "" && m.Pipeline != "text-generation" && m.Pipeline != "image-text-to-text" && m.Pipeline != "any-to-any") {
			return false
		}
		if m.Params > 0 {
			m.SizeGB = m.Params * ggufBytesPerParam / 1e9
		}
		return m.SizeGB <= limit
	case "vllm":
		if strings.Contains(strings.ToLower(m.ID), "gguf") || (m.Pipeline != "text-generation" && m.Pipeline != "image-text-to-text") {
			return false
		}
		return m.SizeGB > 0 && m.SizeGB <= limit
	case "stt":
		var f []string
		for _, x := range m.Files {
			if whisperFileRe.MatchString(x) {
				f = append(f, x)
			}
		}
		m.Files = f
		return len(f) > 0
	case "tts": // Lemonade's Kokoro backend reads index.json; a repo without it fails to load ("Is a directory")
		onnx, voices, index := false, false, false
		for _, x := range m.Files {
			onnx = onnx || kokoroOnnxRe.MatchString(x)
			voices = voices || kokoroVoiceRe.MatchString(x)
			index = index || x == "index.json"
		}
		return onnx && voices && index
	}
	return false
}

// hubQuery is the Hugging Face search of a kind (author "" = every account), most downloaded first.
func hubQuery(kind, author string, skip int) string {
	q := url.Values{"sort": {"downloads"}, "direction": {"-1"}, "limit": {"1000"}}
	if skip > 0 {
		q.Set("skip", fmt.Sprint(skip))
	}
	if author != "" {
		q.Set("author", author)
	}
	exp := []string{"author", "downloads", "likes", "lastModified", "createdAt", "pipeline_tag", "cardData"}
	switch kind {
	case "gguf":
		q.Set("filter", "gguf")
		exp = append(exp, "gguf")
	case "vllm":
		q.Set("filter", "safetensors")
		exp = append(exp, "safetensors")
	case "stt":
		q.Set("search", "whisper")
		exp = append(exp, "siblings")
	case "tts":
		q.Set("search", "kokoro")
		exp = append(exp, "siblings")
	}
	s := q.Encode()
	for _, x := range exp {
		s += "&expand%5B%5D=" + x
	}
	return "https://huggingface.co/api/models?" + s
}

// hubList is the list of a kind: the models this machine can run from the given accounts (none = every
// account), most downloaded first with the makers' own repos first, at most hubMax. Up to 3,000 repos per
// account are looked at.
func hubList(e *env.Env, kind string, authors []string) ([]hubModel, error) {
	if kind == hubEngineKind { // Lemonade's registry, not Hugging Face; the "publishers" are the engines
		return engineRegistry(e, authors)
	}
	if len(authors) == 0 {
		authors = []string{""}
	}
	seen := map[string]bool{}
	var out []hubModel
	for _, a := range authors {
		for skip := 0; skip < 3000; skip += 1000 {
			b, err := sys.HTTPGet(hubQuery(kind, a, skip), hfHeaders())
			if err != nil {
				return nil, err
			}
			var l []hubJSON
			if err := json.Unmarshal(b, &l); err != nil {
				return nil, fmt.Errorf("Hugging Face answered something that is not a model list: %v", err)
			}
			for _, j := range l {
				m := j.model()
				if seen[m.ID] || !runnable(e, kind, &m) {
					continue
				}
				seen[m.ID] = true
				out = append(out, m)
			}
			if len(l) < 1000 || len(out) >= hubMax {
				break
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Downloads > out[j].Downloads })
	if len(out) > hubMax {
		out = out[:hubMax]
	}
	markOfficial(out)
	sortHub(out)
	return out, nil
}

// sortHub orders a list: the makers' own repos first (when there are any), then by downloads.
func sortHub(l []hubModel) { sortHubBy(l, false) }

// sortHubBy orders a list: the makers' own repos first, then the newest (first published) or the most downloaded.
func sortHubBy(l []hubModel, newest bool) {
	sort.SliceStable(l, func(i, j int) bool {
		if l[i].Official != l[j].Official {
			return l[i].Official
		}
		if newest && l[i].Created != l[j].Created {
			return l[i].Created > l[j].Created
		}
		return l[i].Downloads > l[j].Downloads
	})
}

// hubPublisher is one account in the publishers view.
type hubPublisher struct {
	Name      string
	Models    int // models of the kind in the list
	Downloads int
	Official  int // of them, models it made itself
	Safe      bool
	Info      *pubInfo // fetched when shown
	InfoErr   string
}

// hubPublishers groups a list by account: the 100 with the most downloads.
func hubPublishers(e *env.Env, l []hubModel) []hubPublisher {
	by := map[string]*hubPublisher{}
	var names []string
	for _, m := range l {
		p := by[m.Author]
		if p == nil {
			p = &hubPublisher{Name: m.Author, Safe: safePublisher(e, m.Author)}
			by[m.Author] = p
			names = append(names, m.Author)
		}
		p.Models++
		p.Downloads += m.Downloads
		if m.Official && len(m.Base) > 0 {
			p.Official++
		}
	}
	out := make([]hubPublisher, 0, len(names))
	for _, n := range names {
		out = append(out, *by[n])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Downloads > out[j].Downloads })
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}

func safePublisher(e *env.Env, name string) bool {
	for _, p := range e.O.TrustedPublishers {
		if strings.EqualFold(p, name) {
			return true
		}
	}
	return false
}

// pubInfo is what Hugging Face says about an account.
type pubInfo struct {
	FullName  string `json:"fullname"`
	Details   string `json:"details"`
	Verified  bool   `json:"isVerified"`
	Models    int    `json:"numModels"`
	Followers int    `json:"numFollowers"`
	Org       bool   `json:"-"`
}

var (
	pubCache   = map[string]*pubInfo{}
	pubCacheMu sync.Mutex
)

// publisherInfo reads an account's overview (an organisation, else a user).
func publisherInfo(name string) (*pubInfo, error) {
	pubCacheMu.Lock()
	if p, ok := pubCache[name]; ok {
		pubCacheMu.Unlock()
		return p, nil
	}
	pubCacheMu.Unlock()
	var last error
	for _, kind := range []string{"organizations", "users"} {
		b, err := sys.HTTPGet("https://huggingface.co/api/"+kind+"/"+url.PathEscape(name)+"/overview", hfHeaders())
		if err != nil {
			last = err
			continue
		}
		var p pubInfo
		if err := json.Unmarshal(b, &p); err != nil {
			last = err
			continue
		}
		p.Org = kind == "organizations"
		pubCacheMu.Lock()
		pubCache[name] = &p
		pubCacheMu.Unlock()
		return &p, nil
	}
	return nil, last
}

// hubBuild is one build of a model that fits: a GGUF quantization, the vLLM repo, a whisper file, the voice repo.
type hubBuild struct {
	Name    string
	SizeGB  float64
	Default bool // the build the tool would pick
}

// hubDetail is everything the details screen shows about one model.
type hubDetail struct {
	Model   hubModel
	Builds  []hubBuild
	TooBig  []hubBuild // GGUF builds that do not fit this machine
	Summary string     // from the README
	Created string
	Tags    []string
	files   []hfFile
	split   map[string]splitTable // the builds completed by a file of another folder (splitbuilds.go)
}

// hubDetails reads a model's repo: its files (the builds), the model card and the start of the README.
func hubDetails(e *env.Env, kind string, m hubModel) (*hubDetail, error) {
	if kind == hubEngineKind {
		return engineDetail(m), nil
	}
	d := &hubDetail{Model: m}
	files, err := hfList(m.ID)
	if err != nil {
		return nil, fmt.Errorf("listing the files of %s: %v", m.ID, err)
	}
	d.files = files
	limit := hubLimit(e, kind)
	switch kind {
	case "gguf":
		g := variants(files)
		d.split = map[string]splitTable{}
		for b := range incompleteBuilds(files) { // listed once per file that completes it (splitbuilds.go)
			delete(g, b)
		}
		for _, x := range splitTables(files, variants(files)) {
			g[x.label], d.split[x.label] = x.sizeGB, x
		}
		def, _, _ := pickVariant(g, limit)
		var names []string
		for k := range g {
			names = append(names, k)
		}
		sort.Slice(names, func(i, j int) bool { return g[names[i]] < g[names[j]] })
		for _, k := range names {
			b := hubBuild{Name: k, SizeGB: g[k], Default: k == def}
			if g[k] <= limit {
				d.Builds = append(d.Builds, b)
			} else {
				d.TooBig = append(d.TooBig, b)
			}
		}
	case "vllm":
		var gb float64
		for _, f := range files {
			if strings.HasSuffix(f.Path, ".safetensors") {
				gb += float64(f.Size) / 1e9
			}
		}
		if gb == 0 {
			gb = m.SizeGB
		}
		d.Builds = []hubBuild{{Name: path.Base(m.ID), SizeGB: gb, Default: true}}
	case "stt":
		for _, f := range files {
			if whisperFileRe.MatchString(f.Path) {
				d.Builds = append(d.Builds, hubBuild{Name: f.Path, SizeGB: float64(f.Size) / 1e9})
			}
		}
		sort.Slice(d.Builds, func(i, j int) bool { return d.Builds[i].SizeGB < d.Builds[j].SizeGB })
	case "tts":
		var gb float64
		for _, f := range files {
			gb += float64(f.Size) / 1e9
		}
		d.Builds = []hubBuild{{Name: path.Base(m.ID), SizeGB: gb, Default: true}}
	}
	if b, err := sys.HTTPGet("https://huggingface.co/api/models/"+m.ID, hfHeaders()); err == nil {
		var x struct {
			CreatedAt string   `json:"createdAt"`
			Tags      []string `json:"tags"`
		}
		if json.Unmarshal(b, &x) == nil {
			d.Created, _, _ = strings.Cut(x.CreatedAt, "T")
			d.Tags = x.Tags
		}
	}
	if b, err := sys.HTTPGet("https://huggingface.co/"+m.ID+"/resolve/main/README.md", hfHeaders()); err == nil {
		d.Summary = readmeSummary(string(b), 1800)
	}
	return d, nil
}

var (
	mdImageRe = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	mdLinkRe  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	htmlRe    = regexp.MustCompile(`<[^>]+>`)
)

// readmeSummary is the start of a model card in plain text: no front matter, images, HTML, link targets or
// tables; at most n characters.
func readmeSummary(s string, n int) string {
	if strings.HasPrefix(s, "---") {
		if i := strings.Index(s[3:], "\n---"); i >= 0 {
			s = s[3+i+4:]
		}
	}
	s = mdImageRe.ReplaceAllString(s, "")
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = htmlRe.ReplaceAllString(s, "")
	var out []string
	inCode := false
	for _, l := range strings.Split(s, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") {
			inCode = !inCode
			continue
		}
		if inCode || strings.HasPrefix(t, "|") || t == "" && (len(out) == 0 || out[len(out)-1] == "") {
			continue
		}
		out = append(out, strings.TrimLeft(t, "# "))
	}
	r := strings.TrimSpace(strings.Join(out, "\n"))
	if len([]rune(r)) > n {
		r = string([]rune(r)[:n]) + " …"
	}
	return r
}

// hubAdd makes the catalog entry for a build of a model (install: false).
func hubAdd(e *env.Env, kind string, d *hubDetail, b hubBuild, taken map[string]bool) (config.Model, error) {
	m := d.Model
	base := strings.TrimSuffix(strings.TrimSuffix(path.Base(m.ID), "-GGUF"), "-gguf")
	desc := func(what string) string {
		return fmt.Sprintf("%s %s by %s (added from the update check on %s)", base, what, m.Author, time.Now().Format("2006-01-02"))
	}
	uniq := func(id string) string {
		id = config.IDWithPublisher(path.Dir(m.ID), strings.ToLower(slugRe.ReplaceAllString(id, "-")))
		for taken[id] {
			id += "-new"
		}
		taken[id] = true
		return id
	}
	switch kind {
	case "gguf":
		if x, ok := d.split[b.Name]; ok { // a split build completed by a file of another folder
			meta, err := headerMeta(m.ID, x.first)
			if err != nil {
				meta = map[string]any{}
			}
			info, _ := repoInfo(m.ID)
			nm := newModel(e, m.ID, b.Name, "", b.SizeGB, meta, m.Updated, info.evalText(), taken)
			nm.Description = desc(b.Name)
			return splitModel(nm, m.ID, x, visionFile(d.files)), nil
		}
		var first string
		for _, f := range d.files {
			if f.Type == "file" && strings.HasSuffix(f.Path, ".gguf") && !strings.Contains(strings.ToLower(f.Path), "mmproj") && (buildOf(f.Path) == b.Name || strings.HasPrefix(f.Path, b.Name+"/") || strings.Contains(f.Path, b.Name)) && (first == "" || f.Path < first) {
				first = f.Path
			}
		}
		meta, err := headerMeta(m.ID, first)
		if err != nil {
			meta = map[string]any{}
		}
		info, _ := repoInfo(m.ID)
		nm := newModel(e, m.ID, b.Name, visionFile(d.files), b.SizeGB, meta, m.Updated, info.evalText(), taken)
		nm.Description = desc(b.Name)
		if arch, _ := meta["general.architecture"].(string); arch != "" {
			if known, checked := archKnown(llamaDir(), arch); checked && !known {
				nm.Notes += fmt.Sprintf(" The installed llama.cpp does not know the architecture %q: run Update in `sudo llm-provision setup` (builds the newest llama.cpp) before installing it.", arch)
			}
		}
		return nm, nil
	case "vllm":
		name := slugRe.ReplaceAllString(path.Dir(m.ID)+"-"+base+"-vLLM", "-")
		return config.Model{ID: uniq(base + "-vllm"), Type: "chat", Family: familyOf(m.Arch, m.ID), Description: desc("on vLLM"),
			Pull: name, PullRepo: m.ID, Recipe: "vllm", SizeGB: int(math.Ceil(b.SizeGB)), RAMGiB: int(math.Ceil(b.SizeGB*0.9313)) + 4,
			NativeCtx: m.Ctx, Options: config.ModelOptions{Ctx: 32768},
			Notes: "Added by the update check; not tested on this machine. Lemonade's vLLM backend downloads and runs it."}, nil
	case "stt":
		f := strings.TrimPrefix(strings.TrimSuffix(path.Base(b.Name), ".bin"), "ggml-")
		if !strings.Contains(strings.ToLower(f), strings.ToLower(base)) { // ggml-base.bin of repo whisper-x: whisper-x-base
			f = base + "-" + f
		}
		name := slugRe.ReplaceAllString(path.Dir(m.ID)+"-"+f, "-")
		return config.Model{ID: uniq(f), Type: "stt", Family: "Whisper", Description: desc(path.Base(b.Name)),
			Pull: name, PullRepo: m.ID + ":" + b.Name, Recipe: "whispercpp", SizeGB: int(math.Ceil(b.SizeGB)),
			Notes: "Added by the update check; not tested on this machine. Lemonade's whisper.cpp backend downloads and runs it."}, nil
	case "tts":
		name := slugRe.ReplaceAllString(path.Dir(m.ID)+"-"+base, "-")
		return config.Model{ID: uniq(base), Type: "tts", Family: "Kokoro", Description: desc("voice"),
			Pull: name, PullRepo: m.ID, Recipe: "kokoro", SizeGB: int(math.Ceil(b.SizeGB)),
			Notes: "Added by the update check; not tested on this machine. Lemonade's Kokoro backend downloads and runs it."}, nil
	case hubEngineKind:
		return engineEntry(m, taken), nil
	}
	return config.Model{}, fmt.Errorf("unknown kind %s", kind)
}
