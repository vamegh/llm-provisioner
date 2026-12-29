package models

// The update check: look on Hugging Face for GGUF models from the trusted
// publishers that fit this machine and are not in the catalog yet, read their sampling settings from the GGUF
// header, and tell when an installed model has a newer revision. New models are added to the catalog with
// install: false; the menu installs them.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/services/lemonade"
	"llm-provisioner/internal/sys"
)

// ---- GGUF header ----------------------------------------------------------------------------------------

type ggufReader struct {
	b   []byte
	p   int
	err error
}

func (r *ggufReader) take(n int) []byte {
	if r.err != nil || n < 0 || r.p+n > len(r.b) {
		r.err = io.ErrUnexpectedEOF
		return nil
	}
	v := r.b[r.p : r.p+n]
	r.p += n
	return v
}

func (r *ggufReader) u32() uint32 {
	if b := r.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (r *ggufReader) u64() uint64 {
	if b := r.take(8); b != nil {
		return binary.LittleEndian.Uint64(b)
	}
	return 0
}

func (r *ggufReader) str() string {
	n := r.u64()
	if n > 1<<24 {
		r.err = io.ErrUnexpectedEOF
		return ""
	}
	return string(r.take(int(n)))
}

var ggufSize = map[uint32]int{0: 1, 1: 1, 2: 2, 3: 2, 4: 4, 5: 4, 6: 4, 7: 1, 10: 8, 11: 8, 12: 8}

// value reads one value of GGUF type t. Numbers become float64, strings stay strings, arrays of up to 4096 numbers
// (or booleans) become []float64 (per-layer values); other arrays are skipped (nil).
func (r *ggufReader) value(t uint32) any {
	switch t {
	case 8:
		return r.str()
	case 9:
		et, n := r.u32(), r.u64()
		if _, ok := ggufSize[et]; ok && n <= 4096 {
			out := make([]float64, 0, n)
			for i := uint64(0); i < n && r.err == nil; i++ {
				v, _ := r.value(et).(float64)
				out = append(out, v)
			}
			return out
		}
		if sz, ok := ggufSize[et]; ok {
			r.take(int(n) * sz)
			return nil
		}
		for i := uint64(0); i < n && r.err == nil; i++ {
			r.value(et)
		}
		return nil
	}
	sz, ok := ggufSize[t]
	if !ok {
		r.err = io.ErrUnexpectedEOF
		return nil
	}
	b := r.take(sz)
	if b == nil {
		return nil
	}
	switch t {
	case 0, 7:
		return float64(b[0])
	case 1:
		return float64(int8(b[0]))
	case 2:
		return float64(binary.LittleEndian.Uint16(b))
	case 3:
		return float64(int16(binary.LittleEndian.Uint16(b)))
	case 4:
		return float64(binary.LittleEndian.Uint32(b))
	case 5:
		return float64(int32(binary.LittleEndian.Uint32(b)))
	case 6:
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
	case 10:
		return float64(binary.LittleEndian.Uint64(b))
	case 11:
		return float64(int64(binary.LittleEndian.Uint64(b)))
	}
	return math.Float64frombits(binary.LittleEndian.Uint64(b))
}

// parseGGUFMeta reads the architecture keys at the start of a GGUF file (they come before the tokenizer):
// general.architecture, general.name, general.sampling.*, <arch>.context_length and the keys the KV cache estimate
// reads (kvKey). It fails when b is too short.
func parseGGUFMeta(b []byte) (map[string]any, error) {
	if len(b) < 24 || string(b[:4]) != "GGUF" {
		return nil, fmt.Errorf("not a GGUF file")
	}
	r := &ggufReader{b: b, p: 4}
	r.u32() // version
	r.u64() // tensor count
	n := r.u64()
	out := map[string]any{}
	for i := uint64(0); i < n && r.err == nil; i++ {
		k := r.str()
		t := r.u32()
		if strings.HasPrefix(k, "tokenizer.") {
			return out, nil
		}
		v := r.value(t)
		if r.err != nil {
			break
		}
		if v != nil && (k == "general.architecture" || k == "general.name" || strings.HasPrefix(k, "general.sampling.") || strings.HasSuffix(k, ".context_length") || kvKey(k)) {
			out[k] = v
		}
	}
	if r.err != nil {
		return nil, r.err
	}
	return out, nil
}

// headerMeta reads the GGUF header of a file in a repo with range requests (nothing is downloaded).
func headerMeta(repo, file string) (map[string]any, error) {
	var last error
	for _, n := range []int{1 << 16, 1 << 20} {
		h := hfHeaders()
		if h == nil {
			h = map[string]string{}
		}
		h["Range"] = fmt.Sprintf("bytes=0-%d", n-1)
		b, err := sys.HTTPGet("https://huggingface.co/"+repo+"/resolve/main/"+file, h)
		if err != nil {
			return nil, err
		}
		m, err := parseGGUFMeta(b)
		if err == nil {
			return m, nil
		}
		last = err
	}
	return nil, last
}

// localMeta reads the GGUF header of a file on this machine (the first MiB; the architecture keys come first).
func localMeta(file string) (map[string]any, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := make([]byte, 1<<20)
	n, err := io.ReadFull(f, b)
	if err != nil && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	return parseGGUFMeta(b[:n])
}

// samplingFromMeta builds the sampling settings from general.sampling.* (nil when the file has none).
func samplingFromMeta(m map[string]any) *config.Sampling {
	round := func(v float64) *float64 { x := math.Round(v*1000) / 1000; return &x }
	s := &config.Sampling{}
	found := false
	if v, ok := m["general.sampling.temp"].(float64); ok {
		s.Temp, found = round(v), true
	}
	if v, ok := m["general.sampling.top_p"].(float64); ok {
		s.TopP, found = round(v), true
	}
	if v, ok := m["general.sampling.min_p"].(float64); ok {
		s.MinP, found = round(v), true
	}
	if v, ok := m["general.sampling.top_k"].(float64); ok {
		k := int(v)
		s.TopK, found = &k, true
	}
	if !found {
		return nil
	}
	s.Source = "GGUF metadata (general.sampling.*)"
	return s
}

// ---- does the installed llama.cpp know the architecture? -------------------------------------------------

// llamaDir is the folder of the llama.cpp that Lemonade uses.
func llamaDir() string {
	if b := lemonade.ConfiguredLlamaBin(); b != "" {
		return filepath.Dir(b)
	}
	return paths.LlamaLink
}

// archKnown looks for the architecture name in the llama.cpp libraries of dir (the names are compiled in as
// NUL-terminated strings). checked is false when no llama.cpp library was found, so nothing can be said.
// This catches architectures that are new; it cannot see a new feature of a known architecture.
func archKnown(dir, arch string) (known, checked bool) {
	files, _ := filepath.Glob(filepath.Join(dir, "libllama.so*"))
	files = append(files, filepath.Join(dir, "llama-server"))
	needle := []byte("\x00" + arch + "\x00")
	for _, f := range files {
		if fi, err := os.Stat(f); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		checked = true
		if bytes.Contains(b, needle) {
			return true, true
		}
	}
	return false, checked
}

// ---- choosing a variant ---------------------------------------------------------------------------------

var quantRe = regexp.MustCompile(`(?i)((?:UD-)?(?:IQ|Q)\d(?:_[A-Z0-9]+)*|BF16|F16|F32)(?:-\d+-of-\d+)?\.gguf$`)

var folderRe = regexp.MustCompile(`(?i)(IQ|Q)\d|BF16|F16`)

// notModelDirRe names folders that hold patches or draft models, not builds of the model.
var notModelDirRe = regexp.MustCompile(`(?i)patch|draft|spec|mtp|ngram`)

// buildOf names the build a model file belongs to ("" = not a build): the quantization at the top of the repo
// (UD-Q4_K_XL), the first folder named after a quantization (Q8_0), the path to a quantization folder inside
// another folder (unsloth/UD-Q4_K_XL), or the folder plus the quantization in the file name when the folder
// itself is not named after one (ISTA-DASLab/IQ2_S). Vision files are not builds.
// draftFileRe: a speculative-decoding draft next to the builds (DFlash, EAGLE, MTP, a "draft" file).
var draftFileRe = regexp.MustCompile(`(?i)^(dflash|eagle\d*|mtp|draft)[-_]|[-_](dflash|draft)[-_.]`)

func buildOf(p string) string {
	if !strings.HasSuffix(p, ".gguf") || strings.Contains(strings.ToLower(p), "mmproj") {
		return ""
	}
	dir, file := path.Split(p)
	if draftFileRe.MatchString(file) { // a draft model at the top of the repo (dflash-<model>-Q8_0.gguf): not a build
		return ""
	}
	dir = strings.TrimSuffix(dir, "/")
	if dir == "" {
		if m := quantRe.FindStringSubmatch(file); m != nil {
			return m[1]
		}
		return ""
	}
	parts := strings.Split(dir, "/")
	for i, seg := range parts {
		if folderRe.MatchString(seg) { // a folder named after a quantization
			return strings.Join(parts[:i+1], "/")
		}
	}
	if notModelDirRe.MatchString(dir) { // patches, drafters: not models
		return ""
	}
	if m := quantRe.FindStringSubmatch(file); m != nil {
		return dir + "/" + m[1]
	}
	return ""
}

// variants groups the model files of a repo (not the vision files) by build (see buildOf) and sums their sizes
// in GB.
func variants(files []hfFile) map[string]float64 {
	g := map[string]float64{}
	for _, f := range files {
		if f.Type != "file" {
			continue
		}
		if key := buildOf(f.Path); key != "" {
			g[key] += float64(f.Size) / 1e9
		}
	}
	return g
}

var preferred = []string{"UD-Q4_K_XL", "Q4_K_XL", "UD-Q4_K_M", "Q4_K_M", "UD-IQ4_XS", "IQ4_XS", "UD-Q3_K_XL", "Q3_K_M", "UD-IQ3_S", "UD-IQ3_XXS", "UD-Q2_K_XL", "UD-IQ2_XXS", "UD-IQ1_M"}

// pickVariant chooses the variant to offer: the first of the usual 4-bit quantizations that fits in maxGB, else
// the largest quantization that fits that is not a full-precision one. ok is false when nothing fits.
func pickVariant(g map[string]float64, maxGB float64) (name string, sizeGB float64, ok bool) {
	for _, p := range preferred {
		for k, sz := range g {
			if (strings.EqualFold(k, p) || strings.EqualFold(path.Base(k), p)) && sz <= maxGB {
				return k, sz, true
			}
		}
	}
	var keys []string
	for k := range g {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		u := strings.ToUpper(k)
		if u == "BF16" || u == "F16" || u == "F32" || strings.HasPrefix(u, "Q8") {
			continue
		}
		if g[k] <= maxGB && g[k] > sizeGB {
			name, sizeGB, ok = k, g[k], true
		}
	}
	return
}

// visionFile picks the multimodal projector of a repo (top level, BF16 or F16 first).
func visionFile(files []hfFile) string {
	best := ""
	for _, f := range files {
		l := strings.ToLower(f.Path)
		if f.Type != "file" || strings.Contains(f.Path, "/") || !strings.Contains(l, "mmproj") || !strings.HasSuffix(l, ".gguf") {
			continue
		}
		if best == "" || strings.Contains(l, "bf16") || (strings.Contains(l, "f16") && !strings.Contains(strings.ToLower(best), "bf16")) {
			best = f.Path
		}
	}
	return best
}

// ---- Hugging Face queries -------------------------------------------------------------------------------

type hfRepo struct {
	ID           string `json:"id"`
	LastModified string `json:"lastModified"`
	PipelineTag  string `json:"pipeline_tag"`
}

type hfInfo struct {
	SHA          string `json:"sha"`
	LastModified string `json:"lastModified"`
	CardData     struct {
		ModelIndex []struct {
			Results []struct {
				Dataset struct {
					Name string `json:"name"`
				} `json:"dataset"`
				Metrics []struct {
					Name  string `json:"name"`
					Value any    `json:"value"`
				} `json:"metrics"`
			} `json:"results"`
		} `json:"model-index"`
	} `json:"cardData"`
}

func repoInfo(repo string) (hfInfo, error) {
	var i hfInfo
	b, err := sys.HTTPGet("https://huggingface.co/api/models/"+repo, hfHeaders())
	if err != nil {
		return i, err
	}
	return i, json.Unmarshal(b, &i)
}

// evalText is the first published evaluation result of a repo ("" when its card has none).
func (i hfInfo) evalText() string {
	for _, mi := range i.CardData.ModelIndex {
		for _, r := range mi.Results {
			for _, m := range r.Metrics {
				if m.Value != nil {
					return fmt.Sprintf("HF eval: %s %s %v", r.Dataset.Name, m.Name, m.Value)
				}
			}
		}
	}
	return ""
}

func listRepos(author string) ([]hfRepo, error) {
	q := url.Values{"filter": {"gguf"}, "sort": {"lastModified"}, "direction": {"-1"}, "limit": {"30"}}
	if author != "" {
		q.Set("author", author)
	} else {
		q.Set("sort", "downloads")
	}
	b, err := sys.HTTPGet("https://huggingface.co/api/models?"+q.Encode(), hfHeaders())
	if err != nil {
		return nil, err
	}
	var l []hfRepo
	return l, json.Unmarshal(b, &l)
}

// catalogRepos lists the Hugging Face repos the catalog already uses.
func catalogRepos(cat []config.Model) map[string]bool {
	k := map[string]bool{}
	for _, m := range cat {
		if r, _, ok := strings.Cut(m.Source, ":"); ok {
			k[strings.ToLower(r)] = true
		}
		if m.HF != nil {
			for _, f := range m.HF.Files {
				k[strings.ToLower(f.Repo)] = true
			}
		}
	}
	return k
}

// repoOf is the first Hugging Face repo of a catalog entry.
func repoOf(m config.Model) string {
	if r, _, ok := strings.Cut(m.Source, ":"); ok {
		return r
	}
	if m.HF != nil && len(m.HF.Files) > 0 {
		return m.HF.Files[0].Repo
	}
	return ""
}

// nonChatRe matches repos that are not text / vision chat models (image, speech and embedding models, projectors).
var nonChatRe = regexp.MustCompile(`(?i)mmproj|image|flux|diffusion|tts|whisper|embed|rerank`)

var slugRe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// Candidate is a model the update check found.
type Candidate struct {
	Repo, Variant, Updated, Eval string
	Arch                         string
	NeedsNewerLlama              bool // llama.cpp on this machine does not know the architecture
	SizeGB                       float64
	Model                        config.Model
}

// newModel makes the catalog entry for a found model (install: false).
func newModel(e *env.Env, repo, variant, mmproj string, sizeGB float64, meta map[string]any, updated, eval string, taken map[string]bool) config.Model {
	base := strings.TrimSuffix(strings.TrimSuffix(path.Base(repo), "-GGUF"), "-gguf")
	id := config.IDWithPublisher(path.Dir(repo), strings.ToLower(slugRe.ReplaceAllString(base+"-"+variant, "-")))
	for taken[id] {
		id += "-new"
	}
	taken[id] = true
	arch, _ := meta["general.architecture"].(string)
	m := config.Model{
		ID:          id,
		Type:        "chat",
		Family:      familyOf(arch, repo),
		Description: fmt.Sprintf("%s %s (new: found by the update check on %s)", base, variant, time.Now().Format("2006-01-02")),
		Source:      repo + ":" + variant,
		MMProj:      mmproj,
		SizeGB:      int(math.Ceil(sizeGB)),
		RAMGiB:      int(math.Ceil(sizeGB*0.9313)) + 4,
		Options:     config.ModelOptions{Ctx: 32768, Backend: "vulkan"},
		Rank:        "",
		Notes:       "Added by the update check; not tested on this machine. " + kvMissingNote + " " + eval,
	}
	if d := repoDate(updated); d != "" { // how fresh the build is: the repo's last change on Hugging Face
		m.Notes = "Hugging Face repo updated " + d + ". " + m.Notes
	}
	if arch != "" {
		if c, ok := meta[arch+".context_length"].(float64); ok {
			m.NativeCtx = int(c)
		}
	}
	if kv := kvPer100k(meta); kv > 0 {
		m.KVGiBPer100k = kv
		m.Notes = strings.Replace(m.Notes, kvMissingNote, kvEstimatedNote, 1)
	}
	m.Sampling = samplingFromMeta(meta)
	if m.Sampling == nil {
		m.Notes += " The file has no sampling settings: read them from the model card."
	}
	return m
}

// repoDate is the day of a Hugging Face lastModified time (RFC 3339, or already a day); "" when empty or unreadable.
func repoDate(updated string) string {
	updated = strings.TrimSpace(updated)
	if t, err := time.Parse(time.RFC3339, updated); err == nil {
		return t.UTC().Format("2006-01-02")
	}
	if t, err := time.Parse("2006-01-02", updated); err == nil {
		return t.Format("2006-01-02")
	}
	if len(updated) >= 10 {
		if t, err := time.Parse("2006-01-02", updated[:10]); err == nil {
			return t.Format("2006-01-02")
		}
	}
	return ""
}

// FindCandidates searches the trusted publishers for models that are not in the catalog and fit this machine.
func FindCandidates(e *env.Env) ([]Candidate, error) {
	known := catalogRepos(e.O.ModelCatalog)
	taken := map[string]bool{}
	for _, m := range e.O.ModelCatalog {
		taken[m.ID] = true
	}
	pubs := e.O.TrustedPublishers
	if !e.O.PublisherSafeList {
		pubs = []string{""} // every account
	}
	var repos []hfRepo
	for _, p := range pubs {
		l, err := listRepos(p)
		if err != nil {
			return nil, fmt.Errorf("searching %q: %v", p, err)
		}
		for _, r := range l {
			if known[strings.ToLower(r.ID)] || nonChatRe.MatchString(r.ID) {
				continue
			}
			if t := r.PipelineTag; t != "" && t != "text-generation" && t != "image-text-to-text" && t != "any-to-any" {
				continue
			}
			repos = append(repos, r)
		}
	}
	sort.SliceStable(repos, func(i, j int) bool { return repos[i].LastModified > repos[j].LastModified })
	maxGB := float64(bestLimit(e)-4) / 0.9313
	var out []Candidate
	for _, r := range repos {
		if len(out) >= 12 {
			break
		}
		files, err := hfList(r.ID)
		if err != nil {
			continue
		}
		v, size, ok := pickVariant(completeVariants(files), maxGB) // a split build with a part elsewhere: the Update menu offers it (splitbuilds.go)
		if !ok {
			continue
		}
		var first string
		for _, f := range files {
			if f.Type == "file" && strings.HasSuffix(f.Path, ".gguf") && !strings.Contains(strings.ToLower(f.Path), "mmproj") && (strings.HasPrefix(f.Path, v+"/") || strings.Contains(f.Path, v)) && (first == "" || f.Path < first) {
				first = f.Path
			}
		}
		meta, err := headerMeta(r.ID, first)
		if err != nil {
			meta = map[string]any{}
		}
		info, _ := repoInfo(r.ID)
		ev := info.evalText()
		c := Candidate{Repo: r.ID, Variant: v, SizeGB: size, Updated: strings.SplitN(r.LastModified, "T", 2)[0], Eval: ev}
		c.Model = newModel(e, r.ID, v, visionFile(files), size, meta, c.Updated, ev, taken)
		c.Model.Rank = ""
		c.Arch, _ = meta["general.architecture"].(string)
		if known, checked := archKnown(llamaDir(), c.Arch); c.Arch != "" && checked && !known {
			c.NeedsNewerLlama = true
			c.Model.Notes += fmt.Sprintf(" The installed llama.cpp does not know the architecture %q: run Update in `sudo llm-provision setup` (builds the newest llama.cpp) before installing it.", c.Arch)
		}
		out = append(out, c)
	}
	return out, nil
}

// Changed is an installed model with newer files: changed on Hugging Face since they were downloaded, or a newer
// version in Lemonade's registry (a model Lemonade pulled; Note says which).
type Changed struct {
	Model   config.Model
	Files   int     // changed or missing files
	Of      int     // files of the model
	GB      float64 // size of the changed files
	Unknown bool    // downloaded before file ids were recorded: changes cannot be detected
	Note    string  // a model Lemonade pulled: what Lemonade knows about its update ("" = a llama.cpp model)
}

// pulledUpdates lists the installed models Lemonade pulled that have a newer version: Lemonade's check-updates
// (a newer commit in their registry). FastFlowLM (NPU) models are not checked by Lemonade (its backend manages
// them): they are listed so they can be pulled again.
func pulledUpdates(e *env.Env) (out []Changed, warn string) {
	var newer map[string]bool
	for _, m := range e.O.Catalog {
		if !pulled(m) || recordedDisk(m.ID) == "" {
			continue
		}
		if m.Recipe == "flm" {
			out = append(out, Changed{Model: m, Files: 1, Of: 1, GB: float64(m.SizeGB),
				Note: fmt.Sprintf("not checked (the NPU backend manages it): tick to pull it again (about %d GB)", m.SizeGB)})
			continue
		}
		if newer == nil {
			newer = map[string]bool{}
			b, err := lemonade.Post(e, "/api/v1/models/check-updates", map[string]any{})
			var r struct {
				Models []string `json:"models"`
			}
			if err != nil || json.Unmarshal(b, &r) != nil {
				warn = fmt.Sprintf("Lemonade's update check failed (%v): the models Lemonade pulled are not checked", err)
			}
			for _, n := range r.Models {
				newer[n] = true
			}
		}
		if newer[lemonadeID(m)] || newer[strings.TrimPrefix(lemonadeID(m), "user.")] {
			out = append(out, Changed{Model: m, Files: 1, Of: 1, Note: "a newer version in Lemonade's registry"})
		}
	}
	return out, warn
}

// ChangedModels compares the recorded file ids of every installed model with the current Hugging Face listing, and
// asks Lemonade about the models it pulled. warn: why some models could not be checked ("" = all were).
func ChangedModels(e *env.Env) (_ []Changed, warn string) {
	var out []Changed
	for _, m := range e.O.Catalog {
		d := recordedDisk(m.ID)
		if d == "" {
			continue
		}
		r, err := root(e, d)
		if err != nil {
			continue
		}
		if pulled(m) || m.IsRow() {
			continue // pulledUpdates; an engine row has its base's files
		}
		mm := m
		mm.Disk = d
		p, err := planFiles(e, mm, r)
		if err != nil {
			continue
		}
		rec := recordedOids(m.ID)
		c := Changed{Model: mm, Of: len(p.files)}
		if len(rec) == 0 {
			c.Unknown = true
			out = append(out, c)
			continue
		}
		for _, f := range p.files {
			if _, err := os.Stat(f.dest); err != nil || changedOnHF(rec, f) {
				c.Files++
				c.GB += float64(hfSize(f.repo, f.rel)) / 1e9
			}
		}
		if c.Files > 0 {
			out = append(out, c)
		}
	}
	p, warn := pulledUpdates(e)
	return append(out, p...), warn
}

// UpdateModels downloads the changed files of the given installed models (on the disk they are on) and registers
// them again. It returns the number of models that failed.
func UpdateModels(e *env.Env, list []config.Model) int {
	if !e.O.DryRun {
		if !lemonade.Active() {
			sys.Warn("lemond is not running; start it first (systemctl start lemond)")
			return len(list)
		}
		if err := lemonade.CheckRegisterSupport(); err != nil {
			sys.Warn("%v", err)
			return len(list)
		}
	}
	failed := 0
	for _, m := range list {
		m.Disk = recordedDisk(m.ID)
		update := placeModel
		if pulled(m) {
			update = pullModel // lemonade pull fetches the newer version
		}
		sys.Info("[%s] updating", m.ID)
		if err := update(e, m); err != nil {
			sys.Errl("[%s] update failed: %v (run the update again to resume)", m.ID, err)
			failed++
			continue
		}
		sys.OK("[%s] up to date", m.ID)
	}
	return failed
}

// familyOf names the model family from the GGUF architecture, else from the first word of the repo name.
func familyOf(arch, repo string) string {
	a := strings.ToLower(arch)
	for _, f := range []struct{ prefix, name string }{
		{"qwen", "Qwen"}, {"deepseek", "DeepSeek"}, {"glm", "GLM"}, {"gemma", "Gemma"}, {"gpt-oss", "gpt-oss"},
		{"mistral", "Mistral"}, {"llama", "Llama"}, {"phi", "Phi"}, {"granite", "Granite"}, {"lfm", "LFM"},
		{"nemotron", "Nemotron"}, {"bailing", "Ling"}, {"hunyuan", "Hunyuan"}, {"hy_", "Hunyuan"}, {"hyv", "Hunyuan"},
		{"kimi", "Kimi"}, {"smollm", "SmolLM"}, {"ernie", "ERNIE"}, {"inkling", "Inkling"}, {"flint", "flint"},
	} {
		if strings.HasPrefix(a, f.prefix) {
			return f.name
		}
	}
	base := path.Base(repo)
	for _, p := range []string{"Huihui-", "huihui-"} {
		base = strings.TrimPrefix(base, p)
	}
	if w := strings.FieldsFunc(base, func(r rune) bool { return r == '-' || r == '_' || r == '.' }); len(w) > 0 {
		return w[0]
	}
	return "Other"
}

// UpdateCheck is `llm-provision models --update` (no TUI): it downloads the changed files of installed models and
// lists the new models from the trusted publishers. Adding a new model is a choice, made in the models menu (Update).
func UpdateCheck(e *env.Env) {
	config.LoadCatalog(e.O)
	sys.Step("Model update (Hugging Face)")
	var upd []config.Model
	changed, warn := ChangedModels(e)
	if warn != "" {
		sys.Warn("%s", warn)
	}
	for _, c := range changed {
		if c.Unknown {
			fmt.Printf("  %-22s cannot check: downloaded before file ids were recorded\n", c.Model.ID)
			continue
		}
		if c.Note != "" {
			fmt.Printf("  %-34s %s\n", c.Model.ID, c.Note)
			if c.Model.Recipe == "flm" {
				continue // not checked: pulled again only when ticked in the menu
			}
		} else {
			fmt.Printf("  %-34s %d of %d files changed on Hugging Face (%.1f GB)\n", c.Model.ID, c.Files, c.Of, c.GB)
		}
		upd = append(upd, c.Model)
	}
	failed := 0
	if len(upd) == 0 {
		fmt.Println("  Installed models: no changed files.")
	} else {
		failed = UpdateModels(e, upd)
	}
	cands, err := FindCandidates(e)
	if err != nil {
		sys.Warn("%v", err)
	} else if len(cands) > 0 {
		fmt.Printf("\n  New models from the trusted publishers (add them in the models menu: sudo llm-provision models, Update):\n")
		for _, c := range cands {
			t := ""
			if c.NeedsNewerLlama {
				t = "  needs a newer llama.cpp (architecture " + c.Arch + ")"
			}
			fmt.Printf("    %-46s %-10s %-12s %4.0f GB%s\n", c.Repo, c.Model.Family, c.Variant, c.SizeGB, t)
		}
	}
	if failed > 0 {
		os.Exit(1)
	}
}
