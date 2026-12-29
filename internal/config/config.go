// Package config holds the settings (config file and flags) and the model catalog.
package config

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/sys"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Settings read from the YAML config file (/etc/llm-provision/config.yaml). Command-line flags override them for
// one run; install / configure write the settings they used back into the file (see Save).
type Settings struct {
	GTTGiB            string   `json:"gtt_gib" yaml:"gtt_gib"`               // auto | N
	IOMMU             string   `json:"iommu" yaml:"iommu"`                   // off | pt | default
	EGPU              string   `json:"egpu" yaml:"egpu"`                     // auto | yes | no
	SkipCmdline       bool     `json:"skip_cmdline" yaml:"skip_cmdline"`     // never edit the boot loader
	KernelUpgrade     bool     `json:"kernel_upgrade" yaml:"kernel_upgrade"` // newest kernel + Mesa + firmware
	DataDisk          string   `json:"data_disk" yaml:"data_disk"`           // none | auto | /dev/disk/by-id/...
	DataMount         string   `json:"data_mount" yaml:"data_mount"`         // mount point of the second disk
	DataFS            string   `json:"data_fs" yaml:"data_fs"`               // auto | ext4 | btrfs (auto = like the system disk)
	DataFormat        string   `json:"data_format" yaml:"data_format"`       // ask | keep | format (a disk that has a filesystem)
	ReserveGB         int      `json:"reserve_gb" yaml:"reserve_gb"`
	Listen            string   `json:"listen" yaml:"listen"` // lan | localhost
	Port              int      `json:"port" yaml:"port"`
	ROCm              bool     `json:"rocm" yaml:"rocm"`
	ROCmSeries        string   `json:"rocm_series" yaml:"rocm_series"` // latest | X.Y
	LlamaCpp          string   `json:"llamacpp" yaml:"llamacpp"`       // source | aur | system | none
	LlamaCppRef       string   `json:"llamacpp_ref" yaml:"llamacpp_ref"`
	HIPTargets        string   `json:"hip_targets" yaml:"hip_targets"`           // auto | "gfx1151;gfx1201"
	RollbackHistory   int      `json:"rollback_history" yaml:"rollback_history"` // llama.cpp builds, Lemonade versions, file backups kept (llm-provision rollback)
	BuildJobs         string   `json:"build_jobs" yaml:"build_jobs"`             // auto | N
	EarlyOOM          bool     `json:"earlyoom" yaml:"earlyoom"`
	Zram              bool     `json:"zram" yaml:"zram"`
	LANCIDR           string   `json:"lan_cidr" yaml:"lan_cidr"`                                     // auto | comma list
	SSHUsers          string   `json:"ssh_users" yaml:"ssh_users"`                                   // extra users for ssh hardening
	Firewall          bool     `json:"firewall" yaml:"firewall"`                                     // nftables: only the LAN reaches ssh and the API
	SSHHarden         bool     `json:"ssh_harden" yaml:"ssh_harden"`                                 // key-only ssh, no root, new port, AllowUsers
	GPUFirst          string   `json:"gpu_first" yaml:"gpu_first"`                                   // igpu | egpu: device 0 when an external GPU is present
	IGPUIDs           string   `json:"igpu_ids" yaml:"igpu_ids"`                                     // PCI device ids (vendor 1002) treated as the Strix Halo iGPU
	ComfyUI           bool     `json:"comfyui" yaml:"comfyui"`                                       // opt-in ComfyUI
	ComfyUIGPU        string   `json:"comfyui_gpu" yaml:"comfyui_gpu"`                               // auto | igpu | egpu
	ComfyUITorchIndex string   `json:"comfyui_torch_index" yaml:"comfyui_torch_index"`               // PyTorch wheel index (default rocm10.0 on download.pytorch.org)
	NPU               bool     `json:"npu" yaml:"npu"`                                               // NPU through Lemonade's FastFlowLM backend (sets iommu=pt)
	VLLM              bool     `json:"vllm" yaml:"vllm"`                                             // vLLM backend of Lemonade (vllm:rocm)
	Engines           []string `json:"engines" yaml:"engines"`                                       // Lemonade container engines to install (EngineList names); not omitempty, so unticking the last one is saved
	DSH               bool     `json:"dsh" yaml:"dsh"`                                               // opt-in DeepSeek Harness web UI (service on the LAN IP)
	DSHPort           int      `json:"dsh_port" yaml:"dsh_port"`                                     // port of the dsh web UI (default 3080)
	ImageMCPPort      int      `json:"image_mcp_port" yaml:"image_mcp_port"`                         // port of the image MCP server for the ComfyUI models (default 13307)
	TrustedPublishers []string `json:"trusted_publishers" yaml:"trusted_publishers"`                 // the safe list: Hugging Face accounts the update check searches
	PublisherSafeList bool     `json:"publisher_safe_list" yaml:"publisher_safe_list"`               // true = new models only from trusted_publishers; false = every account
	OtherPublishers   []string `json:"other_publishers,omitempty" yaml:"other_publishers,omitempty"` // publishers taken off the safe list (kept so they can be ticked again)
	// The model catalog: every model the tool knows, with download and Lemonade settings. Edit or add entries
	// here (the menu and the update check manage it). See the comments in template.yaml.
	ModelCatalog []Model `json:"model_catalog,omitempty" yaml:"model_catalog,omitempty"`
}

// Run-time options (not saved).
type Options struct {
	Settings
	DryRun        bool
	ConfigFile    string
	APIKey        string // auto | none | KEY (never saved in the config)
	Help          bool
	Positional    []string
	Apply, Update bool // --apply / --update: run without the TUI
	// Updating: setup is updating (--update, the Update button): installed parts move to their newest version.
	// Apply (false) only sets up what the settings changed and installs missing parts; installed ones stay as they are.
	Updating bool
	Quick    bool   // eval --quick
	HelperEv bool   // eval --helper
	Tests    string // perplexity --test=hellaswag|winogrande|both ("" = both)
	// Catalog is the model list in use: the config file's model_catalog merged with the built-in list.
	Catalog []Model
}

// Defaults returns the built-in settings (before the config file and the flags are applied).
func Defaults() *Options {
	o := &Options{Settings: Settings{
		GTTGiB: "auto", IOMMU: "off", EGPU: "auto", KernelUpgrade: true,
		DataDisk: "ask", DataMount: "/opt/llm", DataFS: "auto", DataFormat: "ask", ReserveGB: 20, Listen: "lan", Port: 13305,
		ROCm: true, ROCmSeries: "latest", LlamaCpp: "source", LlamaCppRef: "latest", HIPTargets: "auto",
		RollbackHistory: 5, BuildJobs: "auto", LANCIDR: "auto", IGPUIDs: "1586", ComfyUIGPU: "auto", GPUFirst: "igpu", DSHPort: 3080, ImageMCPPort: 13307,
		TrustedPublishers: []string{"unsloth", "ISTA-DASLab", "huihui-ai", "peasantsmith"}, PublisherSafeList: true,
	}, ConfigFile: paths.ConfigFile, APIKey: "auto"}
	// the model list of a new config: the one in the template
	var t struct {
		ModelCatalog []Model `yaml:"model_catalog"`
	}
	if err := yaml.Unmarshal(templateYAML, &t); err != nil {
		sys.Die("built-in template is broken: %v", err)
	}
	o.ModelCatalog = t.ModelCatalog
	return o
}

//go:embed template.yaml
var templateYAML []byte

// Header is the first line of the config file. Save adds it when it is missing.
const Header = "# llm-provision configuration"

// Load reads the config file into o.Settings. A missing file is not an error (defaults apply). Unknown keys are.
func Load(o *Options, path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	b = dropObsolete(b)
	if err := decodeStrict(b, &o.Settings); err != nil {
		sys.Die("cannot read %s: %v (fix or remove the key)", path, err)
	}
	if msgs := migrateRows(&o.Settings); len(msgs) > 0 && !oldFormatNoted { // a dry run or not root: MigrateEngineRows did not write it
		oldFormatNoted = true
		for _, m := range msgs {
			fmt.Printf("[info]  %s (read the new way; written by the next llm-provision run as root without --dry-run)\n", m)
		}
	}
	addNewBuiltins(o)
}

// oldFormatNoted: Load has told once that the file still has the old engines: / options.parallel settings.
var oldFormatNoted bool

// TemplateCatalog is the model_catalog of the built-in template (nil when it does not parse).
func TemplateCatalog() []Model {
	var t struct {
		ModelCatalog []Model `yaml:"model_catalog"`
	}
	if err := yaml.Unmarshal(templateYAML, &t); err != nil {
		return nil
	}
	return t.ModelCatalog
}

// addNewBuiltins adds the template's models that the config file does not list yet (models that came with a newer
// llm-provision, for example the helper, the speech models and the image and video models). Save writes them into the file.
func addNewBuiltins(o *Options) {
	if len(o.ModelCatalog) == 0 {
		return
	}
	have := map[string]bool{}
	for _, m := range o.ModelCatalog {
		have[m.ID] = true
	}
	for _, m := range TemplateCatalog() {
		if !have[m.ID] && (m.Helper || m.Pull != "" || m.Media()) {
			m.Install = false // added unticked: the user ticks it in the models menu
			o.ModelCatalog = append(o.ModelCatalog, m)
		}
	}
}

// obsoleteKeys are settings that older versions wrote and that no longer exist; Load ignores them and Save removes
// them from the file.
var obsoleteKeys = map[string]bool{"vllm_image": true, "vllm_gpu": true, "vllm_port": true, "keep_builds": true} // keep_builds: now rollback_history

// dropObsolete returns the file without the obsolete top-level keys.
func dropObsolete(b []byte) []byte {
	var doc yaml.Node
	if yaml.Unmarshal(b, &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return b
	}
	root, found := doc.Content[0], false
	for i := 0; i+1 < len(root.Content); {
		if obsoleteKeys[root.Content[i].Value] {
			root.Content = append(root.Content[:i], root.Content[i+2:]...)
			found = true
			continue
		}
		i += 2
	}
	if !found {
		return b
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return b
	}
	return out
}

func decodeStrict(b []byte, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil && err != io.EOF {
		return err
	}
	return nil
}

// Save writes the settings of this run into the config file itself. Only the values of keys that changed are
// replaced; comments, key order and untouched values stay as they are. A missing file is created from the
// built-in template. The old file is kept as <file>.bak-llmprov-<timestamp> (sys.WriteFile; the newest 5 are kept).
func Save(o *Options) { save(o, "", nil, nil, nil) }

// SaveQuiet is Save without the message (for the models menu, which owns the screen).
func SaveQuiet(o *Options) {
	quietSave = true
	defer func() { quietSave = false }()
	save(o, "", nil, nil, nil)
}

var quietSave bool

// SaveEval writes the eval result of one model into the config file. It reads the file again first, so a menu or
// another run that saved in between keeps its changes; o gets the new result too.
func SaveEval(o *Options, id string, r EvalResult) {
	f := Defaults()
	f.ConfigFile, f.DryRun = o.ConfigFile, o.DryRun
	Load(f, f.ConfigFile)
	save(f, id, &r, nil, nil)
	for i := range o.ModelCatalog {
		if o.ModelCatalog[i].ID == id {
			o.ModelCatalog[i].Eval = &r
		}
	}
	LoadCatalog(o)
}

// SavePerplexity writes the llama-perplexity result of one model into the config file (like SaveEval).
func SavePerplexity(o *Options, id string, p PerplexityResult) {
	f := Defaults()
	f.ConfigFile, f.DryRun = o.ConfigFile, o.DryRun
	Load(f, f.ConfigFile)
	save(f, id, nil, &p, nil)
	for i := range o.ModelCatalog {
		if o.ModelCatalog[i].ID == id {
			o.ModelCatalog[i].Perplexity = &p
		}
	}
	LoadCatalog(o)
}

// SaveBench writes the llm-provision bench result of one model into the config file (like SaveEval).
func SaveBench(o *Options, id string, b BenchResult) {
	f := Defaults()
	f.ConfigFile, f.DryRun = o.ConfigFile, o.DryRun
	Load(f, f.ConfigFile)
	save(f, id, nil, nil, &b)
	for i := range o.ModelCatalog {
		if o.ModelCatalog[i].ID == id {
			o.ModelCatalog[i].Bench = &b
		}
	}
	LoadCatalog(o)
}

// BenchResults reads the bench results from a config file (model id -> result).
func BenchResults(path string) map[string]*BenchResult {
	out := map[string]*BenchResult{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var s Settings
	_ = yaml.Unmarshal(b, &s)
	migrateRows(&s) // an older file: the engines' results belong to the engine rows
	for i := range s.ModelCatalog {
		if s.ModelCatalog[i].Bench != nil {
			out[s.ModelCatalog[i].ID] = s.ModelCatalog[i].Bench
		}
	}
	return out
}

// EvalResults reads the eval results from a config file (model id -> result; missing file: none).
func EvalResults(path string) map[string]*EvalResult {
	out := map[string]*EvalResult{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var s Settings
	_ = yaml.Unmarshal(b, &s)
	for i := range s.ModelCatalog {
		movePerplexity(&s.ModelCatalog[i])
		if s.ModelCatalog[i].Eval != nil {
			out[s.ModelCatalog[i].ID] = s.ModelCatalog[i].Eval
		}
	}
	return out
}

// PerplexityResults reads the perplexity results from a config file (model id -> result).
func PerplexityResults(path string) map[string]*PerplexityResult {
	out := map[string]*PerplexityResult{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var s Settings
	_ = yaml.Unmarshal(b, &s)
	for i := range s.ModelCatalog {
		movePerplexity(&s.ModelCatalog[i])
		if s.ModelCatalog[i].Perplexity != nil {
			out[s.ModelCatalog[i].ID] = s.ModelCatalog[i].Perplexity
		}
	}
	return out
}

// save writes o. The eval, perplexity and bench results are always the ones in the file (a background run may have written
// new ones while a menu was open), except the one result being saved (id with r or p).
func save(o *Options, id string, r *EvalResult, p *PerplexityResult, br *BenchResult) {
	cur, err := os.ReadFile(o.ConfigFile)
	if err != nil {
		cur = templateYAML
	}
	var disk Settings
	_ = yaml.Unmarshal(cur, &disk)
	migrateRows(&disk) // results of an older file under the new ids
	evals := map[string]*EvalResult{}
	ppl := map[string]*PerplexityResult{}
	bench := map[string]*BenchResult{}
	helperEvals := map[string]*HelperEvalResult{}
	for i := range disk.ModelCatalog {
		movePerplexity(&disk.ModelCatalog[i])
		evals[disk.ModelCatalog[i].ID] = disk.ModelCatalog[i].Eval
		ppl[disk.ModelCatalog[i].ID] = disk.ModelCatalog[i].Perplexity
		bench[disk.ModelCatalog[i].ID] = disk.ModelCatalog[i].Bench
		helperEvals[disk.ModelCatalog[i].ID] = disk.ModelCatalog[i].HelperEval
	}
	if id != "" && helperSave != nil {
		helperEvals[id] = helperSave
	}
	if id != "" && br != nil {
		bench[id] = br
	}
	if id != "" && r != nil {
		evals[id] = r
	}
	if id != "" && p != nil {
		ppl[id] = p
	}
	for i := range o.ModelCatalog {
		o.ModelCatalog[i].Eval = evals[o.ModelCatalog[i].ID]
		o.ModelCatalog[i].Perplexity = ppl[o.ModelCatalog[i].ID]
		o.ModelCatalog[i].Bench = bench[o.ModelCatalog[i].ID]
		o.ModelCatalog[i].HelperEval = helperEvals[o.ModelCatalog[i].ID]
	}
	LoadCatalog(o)
	out, err := merged(cur, o.Settings)
	if err != nil {
		sys.Die("cannot update %s: %v", o.ConfigFile, err)
	}
	if sys.WriteFile(o.ConfigFile, out, 0644, "") && !o.DryRun && !quietSave {
		sys.Info("settings saved in %s", o.ConfigFile)
	}
}

// merged returns cur with the values of s written into it. The text is edited line by line, down to the single
// changed value (also inside model_catalog, where entries are matched by id), so everything that is not a changed
// value (comments, blank lines, order, quoting) stays byte for byte.
func merged(cur []byte, s Settings) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(cur, &doc); err != nil {
		return "", err
	}
	var root *yaml.Node
	if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 {
		root = doc.Content[0]
		if root.Kind != yaml.MappingNode {
			return "", fmt.Errorf("the file is not a YAML mapping")
		}
	}
	var nv yaml.Node
	if err := nv.Encode(s); err != nil {
		return "", err
	}
	m := &merger{lines: strings.Split(string(cur), "\n")}
	if root == nil || len(root.Content) == 0 || root.Style&yaml.FlowStyle != 0 {
		for i := 0; i+1 < len(nv.Content); i += 2 {
			block, err := render(nv.Content[i].Value, nv.Content[i+1])
			if err != nil {
				return "", err
			}
			m.appendKeys = append(m.appendKeys, block...)
		}
	} else if err := m.mergeMap(root, &nv, len(m.lines), 0); err != nil {
		return "", err
	}
	for i := range m.edits {
		m.edits[i].seq = i
	}
	sort.Slice(m.edits, func(i, j int) bool { // bottom up, so line numbers stay valid
		a, b := m.edits[i], m.edits[j]
		if a.from != b.from {
			return a.from > b.from
		}
		if a.to != b.to {
			return a.to > b.to
		}
		return a.seq > b.seq // inserts at one place: the one made first ends up first in the text
	})
	lines := m.lines
	for _, e := range m.edits {
		lines = append(lines[:e.from], append(append([]string(nil), e.text...), lines[e.to:]...)...)
	}
	text := strings.Join(lines, "\n")
	if len(m.appendKeys) > 0 {
		text = strings.TrimRight(text, "\n") + "\n" + strings.Join(m.appendKeys, "\n") + "\n"
	}
	if !strings.HasPrefix(text, Header) {
		text = Header + "\n" + text
	}
	return text, nil
}

// edit replaces the lines [from, to) (0-based) with text.
type edit struct {
	from, to int
	text     []string
	seq      int
}

type merger struct {
	lines      []string
	edits      []edit
	appendKeys []string // top-level keys that are not in the file yet
}

// trim moves the end of a range back over blank and comment-only lines (they belong to the next key).
func (m *merger) trim(from, to int) int {
	for to > from+1 {
		t := strings.TrimSpace(m.lines[to-1])
		if t != "" && !strings.HasPrefix(t, "#") {
			break
		}
		to--
	}
	return to
}

func pad(n int, lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.Repeat(" ", n) + l
	}
	return out
}

func keyIndex(mp *yaml.Node, key string) int {
	for j := 0; j+1 < len(mp.Content); j += 2 {
		if mp.Content[j].Value == key {
			return j
		}
	}
	return -1
}

// mergeMap merges the new mapping nw into the old one (a block mapping that ends before line bound).
func (m *merger) mergeMap(old, nw *yaml.Node, bound, depth int) error {
	indent := old.Content[0].Column - 1
	span := func(j int) (int, int) { // the lines of old key j with its value
		from, to := old.Content[j].Line-1, bound
		if j+2 < len(old.Content) {
			to = old.Content[j+2].Line - 1
		}
		return from, m.trim(from, to)
	}
	var added []string
	for i := 0; i+1 < len(nw.Content); i += 2 {
		k, v := nw.Content[i], nw.Content[i+1]
		j := keyIndex(old, k.Value)
		if j < 0 {
			block, err := render(k.Value, v)
			if err != nil {
				return err
			}
			if depth == 0 {
				m.appendKeys = append(m.appendKeys, block...)
			} else {
				added = append(added, pad(indent, block)...)
			}
			continue
		}
		if sameValue(old.Content[j+1], v) {
			continue
		}
		from, to := span(j)
		if err := m.mergeValue(k.Value, old.Content[j+1], v, from, to, indent, depth); err != nil {
			return err
		}
	}
	for j := 0; j+1 < len(old.Content); j += 2 { // keys that no longer exist
		if depth == 0 && obsoleteKeys[old.Content[j].Value] {
			from, to := span(j)
			m.edits = append(m.edits, edit{from: from, to: to})
		}
	}
	if depth > 0 { // keys that are no longer set (for example context_size back to the default)
		for j := 0; j+1 < len(old.Content); j += 2 {
			if keyIndex(nw, old.Content[j].Value) < 0 {
				from, to := span(j)
				m.edits = append(m.edits, edit{from: from, to: to})
			}
		}
	}
	if len(added) > 0 {
		_, to := span(len(old.Content) - 2)
		m.edits = append(m.edits, edit{from: to, to: to, text: added})
	}
	return nil
}

func hasIDs(n *yaml.Node) bool {
	if n.Kind != yaml.SequenceNode || n.Style&yaml.FlowStyle != 0 || len(n.Content) == 0 {
		return false
	}
	for _, it := range n.Content {
		if it.Kind != yaml.MappingNode || it.Style&yaml.FlowStyle != 0 || len(it.Content) == 0 || keyIndex(it, "id") < 0 {
			return false
		}
	}
	return true
}

// mergeValue changes the value of one key (lines [from, to)): inside a block mapping or a list of entries with
// an id only what differs is edited; any other value is replaced.
func (m *merger) mergeValue(key string, ov, nv *yaml.Node, from, to, indent, depth int) error {
	switch {
	case ov.Kind == yaml.MappingNode && nv.Kind == yaml.MappingNode && ov.Style&yaml.FlowStyle == 0 && len(ov.Content) > 0:
		return m.mergeMap(ov, nv, to, depth+1)
	case hasIDs(ov) && hasIDs(nv):
		return m.mergeSeq(ov, nv, to, depth)
	}
	block, err := render(key, nv)
	if err != nil {
		return err
	}
	block = pad(indent, block)
	if ov.Kind == yaml.ScalarNode && ov.LineComment != "" && len(block) == 1 && to-from == 1 {
		block[0] += " " + ov.LineComment
	}
	m.edits = append(m.edits, edit{from: from, to: to, text: block})
	return nil
}

// mergeSeq merges two lists of entries, matched by their id: changed entries are edited, new ones are added
// after the last entry, missing ones are removed.
func (m *merger) mergeSeq(old, nw *yaml.Node, bound, depth int) error {
	span := func(i int) (int, int) {
		from, to := old.Content[i].Line-1, bound
		if i+1 < len(old.Content) {
			to = old.Content[i+1].Line - 1
		}
		return from, m.trim(from, to)
	}
	idOf := func(it *yaml.Node) string { return it.Content[keyIndex(it, "id")+1].Value }
	oldAt := map[string]int{}
	for i, it := range old.Content {
		oldAt[idOf(it)] = i
	}
	newHas := map[string]bool{}
	var added []string
	for _, it := range nw.Content {
		id := idOf(it)
		newHas[id] = true
		i, ok := oldAt[id]
		if !ok {
			var buf bytes.Buffer
			enc := yaml.NewEncoder(&buf)
			enc.SetIndent(2)
			if err := enc.Encode(&yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{it}}); err != nil {
				return err
			}
			added = append(added, pad(max(old.Content[0].Content[0].Column-3, 0), strings.Split(strings.TrimRight(buf.String(), "\n"), "\n"))...)
			continue
		}
		if sameValue(old.Content[i], it) {
			continue
		}
		_, to := span(i)
		if err := m.mergeMap(old.Content[i], it, to, depth+1); err != nil {
			return err
		}
	}
	for i, it := range old.Content {
		if !newHas[idOf(it)] {
			from, to := span(i)
			m.edits = append(m.edits, edit{from: from, to: to})
		}
	}
	if len(added) > 0 {
		_, to := span(len(old.Content) - 1)
		m.edits = append(m.edits, edit{from: to, to: to, text: added})
	}
	return nil
}

// render returns "key: value" as YAML lines (2-space indent for block values).
func render(key string, v *yaml.Node) ([]string, error) {
	m := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Value: key}, v}}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimRight(buf.String(), "\n"), "\n"), nil
}

// sameValue reports whether two YAML nodes hold the same data (comments and quoting ignored).
func sameValue(a, b *yaml.Node) bool {
	var x, y any
	if a.Decode(&x) != nil || b.Decode(&y) != nil {
		return false
	}
	return fmt.Sprint(x) == fmt.Sprint(y)
}

// CmdConfig writes the documented config file (every setting with comments) if there is none yet.
func CmdConfig(o *Options) {
	if sys.FileExists(o.ConfigFile) {
		sys.Die("%s already exists; not overwriting it. Edit it.", o.ConfigFile)
	}
	sys.WriteFile(o.ConfigFile, string(templateYAML), 0644, "")
	sys.OK("wrote %s (every setting with comments)", o.ConfigFile)
}

// ParseFlags reads the command line: the command and its words, --config FILE, and --apply / --update / --dry-run
// (setup and models without the TUI). Every other setting is in the config file or the TUIs.
func ParseFlags(o *Options, args []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help":
			o.Help = true
		case a == "--version":
			fmt.Println("llm-provision", sys.Version)
			os.Exit(0)
		case a == "--dry-run":
			o.DryRun = true
		case a == "--apply":
			o.Apply = true
		case a == "--update":
			o.Update = true
		case a == "--quick":
			o.Quick = true
		case a == "--helper":
			o.HelperEv = true
		case strings.HasPrefix(a, "--test="):
			o.Tests = strings.TrimPrefix(a, "--test=")
			if o.Tests != "hellaswag" && o.Tests != "winogrande" && o.Tests != "both" {
				sys.Die("--test is hellaswag, winogrande or both")
			}
		case a == "--config":
			if i+1 >= len(args) {
				sys.Die("--config needs a file name")
			}
			i++
			o.ConfigFile = args[i]
		case strings.HasPrefix(a, "--config="):
			o.ConfigFile = strings.TrimPrefix(a, "--config=")
		case strings.HasPrefix(a, "-"):
			sys.Die("unknown flag: %s (llm-provision help lists the commands; settings are in the config file and in sudo llm-provision setup)", a)
		default:
			o.Positional = append(o.Positional, a)
		}
	}
	if o.Apply && o.Update {
		sys.Die("use --apply or --update, not both")
	}
}

func Validate(o *Options) {
	if o.NPU { // the NPU driver (amdxdna) does not work with amd_iommu=off
		o.IOMMU = "pt"
	}
	in := func(v string, ok ...string) bool {
		for _, x := range ok {
			if v == x {
				return true
			}
		}
		return false
	}
	if !in(o.IOMMU, "off", "pt", "default") {
		sys.Die("iommu must be off|pt|default")
	}
	if !in(o.EGPU, "auto", "yes", "no") {
		sys.Die("egpu must be auto|yes|no")
	}
	if !in(o.ComfyUIGPU, "auto", "igpu", "egpu") {
		sys.Die("comfyui_gpu must be auto|igpu|egpu")
	}
	if !in(o.GPUFirst, "igpu", "egpu") {
		sys.Die("gpu_first must be igpu|egpu")
	}
	if !in(o.DataFS, "auto", "ext4", "btrfs") {
		sys.Die("data_fs must be auto|ext4|btrfs")
	}
	if !in(o.DataFormat, "ask", "keep", "format") {
		sys.Die("data_format must be ask|keep|format")
	}
	if !strings.HasPrefix(o.DataMount, "/") {
		sys.Die("data_mount must be an absolute path")
	}
	if !in(o.Listen, "lan", "localhost") {
		sys.Die("listen must be lan|localhost")
	}
	if !in(o.LlamaCpp, "source", "aur", "system", "none") {
		sys.Die("llamacpp must be source|aur|system|none")
	}
	if o.DSHPort < 1024 || o.DSHPort > 65535 || (o.DSH && o.DSHPort == o.Port) {
		sys.Die("dsh_port must be a free port from 1024 to 65535 (not the Lemonade port %d)", o.Port)
	}
	if o.ImageMCPPort < 1024 || o.ImageMCPPort > 65535 || o.ImageMCPPort == o.Port || o.ImageMCPPort == o.DSHPort {
		sys.Die("image_mcp_port must be a free port from 1024 to 65535 (not the Lemonade port %d or dsh_port %d)", o.Port, o.DSHPort)
	}
	for _, n := range o.Engines {
		if _, ok := EngineByName(n); !ok {
			sys.Die("engines: %q is not an engine (allowed: %s)", n, strings.Join(EngineNames(), ", "))
		}
	}
	if o.GTTGiB != "auto" {
		if _, err := strconv.Atoi(o.GTTGiB); err != nil {
			sys.Die("gtt_gib must be a number or auto")
		}
	}
	if o.LANCIDR != "auto" {
		for _, n := range strings.Split(o.LANCIDR, ",") {
			if _, _, err := net.ParseCIDR(strings.TrimSpace(n)); err != nil {
				sys.Die("lan_cidr must be auto or networks like 192.168.1.0/24,10.0.0.0/24 (got %q)", n)
			}
		}
	}
}
