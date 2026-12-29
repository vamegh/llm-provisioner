package models

// Split builds whose second file lives elsewhere in the repo (KNOWN_ISSUES.md, ISTA-style). For example
// ISTA-DASLab/Qwen4-35B-A3B-GSQ-RCO-GGUF names each build <model>-<ID>-00001-of-00002.gguf; file 2 is the n-gram
// table, the same for every build and stored once in ngram/ (BF16, recommended, or Q8_0); the README says to put one
// next to the model as <model>-<ID>-00002-of-00002.gguf. Before, the Update menu listed such a build at the size of
// file 1 and downloaded only that file (the model did not load), and listed the ngram/ files as builds.
// Now: a build with missing parts is offered once per table that completes it ("IQ3_XXS + n-gram BF16"), at the
// full size; the entry downloads file 1 into the model's folder and the table into a folder the repo's builds share
// (downloaded once, kept while a model uses it), and links it in as the missing part.

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"llm-provisioner/internal/config"
)

var (
	partRe  = regexp.MustCompile(`-(\d{5})-of-(\d{5})\.gguf$`)
	tableRe = regexp.MustCompile(`(?i)(^|/)ngram/[^/]+\.gguf$`)
)

// splitTable is a build completed by a file of another folder.
type splitTable struct {
	build  string // the build (variants key)
	first  string // the repo path of its file 1
	table  string // the repo path of the file that completes it
	label  string // "IQ3_XXS + n-gram BF16"
	sizeGB float64
}

const splitSep = " + n-gram "

// incompleteBuilds are the split builds of a repo with parts missing (file 1 present, "of N" files not all there),
// and the repo path of file 1 of each.
func incompleteBuilds(files []hfFile) map[string]string {
	have := map[string]int{}
	total := map[string]int{}
	first := map[string]string{}
	for _, f := range files {
		b := buildOf(f.Path)
		m := partRe.FindStringSubmatch(f.Path)
		if f.Type != "file" || b == "" || m == nil {
			continue
		}
		have[b]++
		n, _ := strconv.Atoi(m[2])
		total[b] = n
		if m[1] == "00001" {
			first[b] = f.Path
		}
	}
	out := map[string]string{}
	for b, n := range total {
		if have[b] < n && first[b] != "" {
			out[b] = first[b]
		}
	}
	return out
}

// splitTables are the completed builds of a repo: every incomplete 2-part build paired with every n-gram table.
func splitTables(files []hfFile, g map[string]float64) []splitTable {
	inc := incompleteBuilds(files)
	var tables []hfFile
	for _, f := range files {
		if f.Type == "file" && tableRe.MatchString(f.Path) {
			tables = append(tables, f)
		}
	}
	var out []splitTable
	for b, first := range inc {
		if m := partRe.FindStringSubmatch(first); m == nil || m[2] != "00002" {
			continue // one missing part a table can stand for
		}
		for _, t := range tables {
			q := strings.TrimSuffix(path.Base(t.Path), ".gguf")
			if i := strings.LastIndex(q, "-"); i >= 0 {
				q = q[i+1:] // ...-ngram-BF16 -> BF16
			}
			out = append(out, splitTable{build: b, first: first, table: t.Path, label: b + splitSep + q, sizeGB: g[b] + float64(t.Size)/1e9})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].label < out[j].label })
	return out
}

// completeVariants is variants without the incomplete builds: the update check offers complete builds only.
func completeVariants(files []hfFile) map[string]float64 {
	g := variants(files)
	for b := range incompleteBuilds(files) {
		delete(g, b)
	}
	return g
}

// splitModel is the catalog entry of a completed split build.
func splitModel(m config.Model, repo string, s splitTable, mmproj string) config.Model {
	shared := config.IDWithPublisher(path.Dir(repo), strings.ToLower(slugRe.ReplaceAllString(strings.TrimSuffix(strings.TrimSuffix(path.Base(repo), "-GGUF"), "-gguf")+"-shared", "-")))
	part2 := partRe.ReplaceAllString(path.Base(s.first), "-00002-of-00002.gguf")
	hf := &config.HFSpec{
		Files: []config.HFFile{
			{Repo: repo, Dir: m.ID, Include: []string{s.first}},
			{Repo: repo, Dir: shared, Include: []string{s.table}},
		},
		Links:  []config.HFLink{{Link: m.ID + "/" + part2, Target: shared + "/" + s.table}},
		Expose: []string{m.ID + "/" + s.first},
	}
	if mmproj != "" {
		hf.Files = append(hf.Files, config.HFFile{Repo: repo, Dir: m.ID, Include: []string{mmproj}})
		hf.Expose = append(hf.Expose, m.ID+"/"+mmproj)
	}
	m.HF, m.Source, m.MMProj = hf, "", ""
	m.Notes += fmt.Sprintf(" Split build: file 2 is %s (shared by the repo's builds, in %s/), linked in as %s.", s.table, shared, part2)
	return m
}
