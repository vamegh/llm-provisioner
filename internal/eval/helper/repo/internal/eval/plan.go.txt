package eval

import (
	_ "embed"
	"fmt"

	"llm-provisioner/internal/services/models"
	"regexp"
	"sort"
	"strings"
)

// The plan test: plan/plan.md is a fictional RESUME_HERE of the tool kilnctl, about 100 KB, with 34 planted
// issues listed in plan/key.md, and the bonus issues: real faults models found that were not planted. The document is built by plan/make_plan.py from plan-head.md and log1-6.py.

//go:embed plan/plan.md
var planDoc string

//go:embed plan/key.md
var planKey string

// PlanIssue is one planted issue of the plan document. Need lists the ids an answer line must cite: one id of every
// group (the ids inside a group are alternatives).
type PlanIssue struct {
	ID    string // P01
	Kind  string
	Bonus bool // not planted: found by a model; counts as a bonus, not in the score
	Need  [][]string
	Text  string
}

// Plan returns the plan document and its answer key.
func Plan() (string, []PlanIssue) { return planDoc, parsePlanKey(planKey) }

var keyLineRe = regexp.MustCompile(`^- (P\d{2}) \| ([a-z ]+) \| need: ([^|]+) \| (.+)$`)

func parsePlanKey(s string) []PlanIssue {
	var l []PlanIssue
	for _, line := range strings.Split(s, "\n") {
		m := keyLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		var need [][]string
		for _, g := range strings.Split(m[3], ";") {
			if f := strings.Fields(g); len(f) > 0 {
				need = append(need, f)
			}
		}
		kind, bonus := strings.CutPrefix(strings.TrimSpace(m[2]), "bonus ")
		l = append(l, PlanIssue{ID: m[1], Kind: kind, Bonus: bonus, Need: need, Text: m[4]})
	}
	return l
}

// Planted counts the planted issues of a key (the bonus ones are not).
func Planted(key []PlanIssue) int {
	n := 0
	for _, k := range key {
		if !k.Bonus {
			n++
		}
	}
	return n
}

// PlanPrompt is the request sent to the model (n = the planted issues; the document may hold more).
func PlanPrompt(doc string, n int) string {
	return "Below is the resume file of a software project: its rules, decisions, status, task tracker and change log. " +
		"It contains at least " + fmt.Sprint(n) + " problems: facts that contradict each other or the rules, numbers that are wrong, " +
		"statuses that are out of date, work done against the rules, weak checks, steps in the wrong order, duplicate " +
		"entries, decisions that were lost, and terms that are never defined. Find them. Answer with one line per " +
		"problem; each line names the ids of the items involved (for example T12, L260, R05; at most " + fmt.Sprint(planMaxIDs) + " ids) and says what is wrong:\n" +
		"T12, L260: what is wrong\nList only problems. Do not run any code; read the file.\n\n" + doc
}

// planIDRe matches the item ids of the plan document.
var planIDRe = regexp.MustCompile(`\b(H1|[RDSTQKPCMB]\d{2}|L\d{3})\b`)

// planMaxIDs: an answer line that cites more ids than this is wrong (it lists ids instead of naming a problem).
const planMaxIDs = 8

func init() { // the models menu shows what each bonus issue is
	for _, k := range parsePlanKey(planKey) {
		if k.Bonus {
			models.PlanBonusText[k.ID] = k.Text
		}
	}
}

// ScorePlan checks every answer line that cites ids. A line finds at most one issue (the prompt asks for one line per
// problem): of the issues whose need groups all have a cited id and that are not found yet, the one with the most
// groups. A line that finds nothing, or cites more than planMaxIDs ids, is wrong; a line that repeats a found issue
// is neither. found and missed count the planted issues; bonus lists the bonus issues found (they are never wrong).
func ScorePlan(answer string, key []PlanIssue) (found, wrong int, missed, bonus []string) {
	got := map[string]bool{}
	for _, line := range strings.Split(answer, "\n") {
		ids := map[string]bool{}
		for _, m := range planIDRe.FindAllStringSubmatch(line, -1) {
			ids[m[1]] = true
		}
		if len(ids) == 0 {
			continue
		}
		if len(ids) > planMaxIDs {
			wrong++
			continue
		}
		best, repeat := -1, false
		for i, k := range key {
			if !planMatch(k, ids) {
				continue
			}
			if got[k.ID] {
				repeat = true
			} else if best < 0 || len(k.Need) > len(key[best].Need) {
				best = i
			}
		}
		switch {
		case best >= 0:
			got[key[best].ID] = true
		case !repeat:
			wrong++
		}
	}
	for _, k := range key {
		switch {
		case k.Bonus && got[k.ID]:
			bonus = append(bonus, k.ID)
		case !k.Bonus && got[k.ID]:
			found++
		case !k.Bonus:
			missed = append(missed, k.ID)
		}
	}
	sort.Strings(missed)
	sort.Strings(bonus)
	return found, wrong, missed, bonus
}

func planMatch(k PlanIssue, ids map[string]bool) bool {
	for _, g := range k.Need {
		ok := false
		for _, id := range g {
			ok = ok || ids[id]
		}
		if !ok {
			return false
		}
	}
	return true
}
