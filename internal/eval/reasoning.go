// Package eval is `llm-provision eval`: tests with exact answers that rank the installed models. Reasoning: a
// generated 50 KB stock ledger with exactly 20 planted errors, and a 100 KB project plan with 34 planted issues (and bonus issues models found).
// Coding: 10 Go tasks, each checked by a hidden go test file, two attempts, scored per test case.
// `llm-provision perplexity` (llama.cpp's llama-perplexity) is separate and does not count for the rank.
package eval

import (
	"fmt"
	"math/rand"
	"regexp"
	"sort"
	"strings"

	"llm-provisioner/internal/config"
)

// The reasoning document is a warehouse ledger. Its rules are stated at the top; 20 entries break exactly one rule
// each (4 of each kind). Everything else follows the rules, so the answer key is exact.
const (
	ReasoningErrors = config.EvalLedgerErrors
	// 50 KB. Measured with llama-tokenize:
	// about 1.7 characters per token for Qwen3.8 / Gemma 4, 2.35 for gpt-oss, so roughly 21,000-30,000 tokens.
	reasoningChars = 50000
	reasoningSeed  = 20261206
)

// Issue is one planted error.
type Issue struct {
	Entry string // E0123
	Kind  string // arithmetic | date | duplicate-order | unknown-order | unknown-part
}

const ledgerRules = `# Warehouse ledger, site North-7

This is the stock ledger of one warehouse. Every entry has an id (E0001, E0002, ...), a date and one event.

Rules every correct entry follows:
1. Dates never go backwards: an entry's date is the same as or later than the date of the entry before it.
2. "Received" adds the quantity to the part's stock and "Shipped" subtracts it. The stock printed after an entry is
   the part's stock printed in that part's previous entry, plus or minus this entry's quantity. (The first entry of a
   part starts from 0.) "Count" entries print the stock without changing it.
3. Only parts listed in the parts register below are ever received, shipped or counted.
4. Every order id is opened exactly once ("Order ... opened").
5. Every shipment names an order that was opened in an earlier entry.

Notes entries are remarks by the staff; they never break a rule.

`

// Reasoning builds the ledger and its answer key. The same seed always gives the same document.
func Reasoning() (string, []Issue) {
	r := rand.New(rand.NewSource(reasoningSeed))
	var parts []string
	for i := 0; i < 60; i++ {
		parts = append(parts, fmt.Sprintf("P-%03d", 100+i*7))
	}
	names := []string{"hex bolt M8", "washer 10 mm", "bearing 6204", "hose clamp", "cable gland", "fuse 4 A", "relay 24 V",
		"gasket set", "drive belt", "filter cartridge", "sensor bracket", "spring pin", "o-ring 32 mm", "shaft key",
		"terminal block", "end cap", "spacer 5 mm", "lock nut M10", "valve seat", "pressure switch"}
	var b strings.Builder
	b.WriteString(ledgerRules)
	b.WriteString("## Parts register\n\n")
	for i, p := range parts {
		fmt.Fprintf(&b, "- %s: %s, bin %c%02d\n", p, names[i%len(names)], 'A'+rune(i%6), i+1)
	}
	b.WriteString("\n## Ledger\n\n")
	notes := []string{"Forklift 2 back from service.", "Inventory software restarted after the update.", "New label printer in bay C.",
		"Night shift short by one person.", "Supplier called about a late truck.", "Pallets restacked in aisle 4.",
		"Fire drill at 10:00, no stock moved.", "Temperature in bay B checked, normal.", "Packing tape reordered.",
		"Audit team visit announced for next month.", "Scanner 3 battery replaced.", "Dock door 2 sticks, ticket opened."}

	// plan the 20 errors: entry numbers spread over the ledger, 4 of each kind
	kinds := []string{"arithmetic", "date", "duplicate-order", "unknown-order", "unknown-part"}
	var plan []string
	for _, k := range kinds {
		for i := 0; i < ReasoningErrors/len(kinds); i++ {
			plan = append(plan, k)
		}
	}
	r.Shuffle(len(plan), func(i, j int) { plan[i], plan[j] = plan[j], plan[i] })

	stock := map[string]int{}
	var opened []string
	isOpen := map[string]bool{}
	day := 0 // days since the ledger's first date
	var key []Issue
	n := 0
	nextErr := 0
	fakeStock := map[string]int{}
	prevDay := 0 // day of the entry printed last
	date := func(d int) string {
		y, m, dd := 2026, 1, 5+d
		ml := []int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
		for dd > ml[m-1] {
			dd -= ml[m-1]
			m++
			if m > 12 {
				m, y = 1, y+1
			}
		}
		return fmt.Sprintf("%04d-%02d-%02d", y, m, dd)
	}
	orderNo := 1000
	for b.Len() < reasoningChars || nextErr < len(plan) {
		n++
		id := fmt.Sprintf("E%04d", n)
		if r.Intn(4) == 0 {
			day++
		}
		planted := "" // errors are spread evenly from entry 40 on (every kind has history to break by then)
		if nextErr < len(plan) && n >= 40 && n%max(estimateEntries()/(len(plan)+1), 1) == 0 {
			planted = plan[nextErr]
			nextErr++
		}
		d := date(day)
		switch {
		case planted == "date" && prevDay >= 1:
			bad := prevDay - 1 - r.Intn(min(prevDay, 3)) // strictly before the previous entry, never below day 0
			p := parts[r.Intn(len(parts))]
			fmt.Fprintf(&b, "%s | %s | Count %s: stock %d\n", id, date(bad), p, stock[p])
			key = append(key, Issue{id, planted})
			prevDay = bad
			continue
		case planted == "arithmetic":
			p := parts[r.Intn(len(parts))]
			q := 5 + r.Intn(40)
			wrong := stock[p] + q + 1 + r.Intn(9)
			fmt.Fprintf(&b, "%s | %s | Received %d x %s from supplier S-%02d: stock %d\n", id, d, q, p, 1+r.Intn(30), wrong)
			stock[p] = wrong // later entries continue from the printed value, so only this entry breaks rule 2
			key = append(key, Issue{id, planted})
		case planted == "duplicate-order" && len(opened) > 0:
			o := opened[r.Intn(len(opened))]
			fmt.Fprintf(&b, "%s | %s | Order %s opened for customer C-%03d\n", id, d, o, r.Intn(400))
			key = append(key, Issue{id, planted})
		case planted == "unknown-order":
			p := parts[r.Intn(len(parts))]
			if stock[p] < 2 {
				q := 20 + r.Intn(30)
				stock[p] += q
				fmt.Fprintf(&b, "%s | %s | Received %d x %s from supplier S-%02d: stock %d\n", id, d, q, p, 1+r.Intn(30), stock[p])
				n++
				id = fmt.Sprintf("E%04d", n)
			}
			q := 1 + r.Intn(stock[p])
			stock[p] -= q
			fmt.Fprintf(&b, "%s | %s | Shipped %d x %s for order O-%d: stock %d\n", id, d, q, p, 9000+r.Intn(900), stock[p])
			key = append(key, Issue{id, planted})
		case planted == "unknown-part":
			q := 5 + r.Intn(30)
			p := fmt.Sprintf("P-%03d", 101+7*r.Intn(60)) // never in the register (the register uses 100 + 7k)
			fakeStock[p] += q
			fmt.Fprintf(&b, "%s | %s | Received %d x %s from supplier S-%02d: stock %d\n", id, d, q, p, 1+r.Intn(30), fakeStock[p])
			key = append(key, Issue{id, planted})
		default:
			if planted != "" { // no order or no earlier day yet: plant this kind at the next spot
				nextErr--
			}
			switch k := r.Intn(10); {
			case k < 3:
				p := parts[r.Intn(len(parts))]
				q := 5 + r.Intn(60)
				stock[p] += q
				fmt.Fprintf(&b, "%s | %s | Received %d x %s from supplier S-%02d: stock %d\n", id, d, q, p, 1+r.Intn(30), stock[p])
			case k < 5:
				orderNo += 1 + r.Intn(3)
				o := fmt.Sprintf("O-%d", orderNo)
				opened = append(opened, o)
				isOpen[o] = true
				fmt.Fprintf(&b, "%s | %s | Order %s opened for customer C-%03d\n", id, d, o, r.Intn(400))
			case k < 8 && len(opened) > 0:
				p := parts[r.Intn(len(parts))]
				if stock[p] == 0 {
					fmt.Fprintf(&b, "%s | %s | Count %s: stock %d\n", id, d, p, stock[p])
					break
				}
				q := 1 + r.Intn(stock[p])
				stock[p] -= q
				o := opened[r.Intn(len(opened))]
				fmt.Fprintf(&b, "%s | %s | Shipped %d x %s for order %s: stock %d\n", id, d, q, p, o, stock[p])
			case k < 9:
				p := parts[r.Intn(len(parts))]
				fmt.Fprintf(&b, "%s | %s | Count %s: stock %d\n", id, d, p, stock[p])
			default:
				fmt.Fprintf(&b, "%s | %s | Note: %s\n", id, d, notes[r.Intn(len(notes))])
			}
		}
		prevDay = day
	}
	return b.String(), key
}

// estimateEntries is the number of ledger entries the target length needs (about 62 characters per entry).
// ApproxTokens estimates the tokens of a text for the context check (1.7 characters per token, see reasoningChars).
func ApproxTokens(s string) int { return len(s) * 10 / 17 }

func estimateEntries() int { return (reasoningChars - 2500) / 62 }

// ReasoningPrompt is the request sent to the model.
func ReasoningPrompt(doc string) string {
	return "Below is a warehouse ledger with its rules. Exactly " + fmt.Sprint(ReasoningErrors) + " entries break a rule. " +
		"Find them. Answer with one line per entry that breaks a rule, in the form\nE0123: the rule it breaks and why\n" +
		"List only entries that break a rule. Do not run any code; read the ledger.\n\n" + doc
}

// entryRe matches an entry id at the start of a line (after list marks, numbering, bold or a table bar), the answer
// format the prompt asks for. Ids mentioned inside an explanation ("unlike E0150") are not answers.
var entryRe = regexp.MustCompile(`(?m)^[\s>*#|+\-\d.)]*\**(E\d{4})\b`)

// ScoreReasoning compares the entry ids the answer lists (one per line) with the key: found (in the key), wrong (not
// in the key).
func ScoreReasoning(answer string, key []Issue) (found, wrong int, missed []string) {
	want := map[string]bool{}
	for _, k := range key {
		want[k.Entry] = true
	}
	seen := map[string]bool{}
	for _, mm := range entryRe.FindAllStringSubmatch(answer, -1) {
		id := mm[1]
		if seen[id] {
			continue
		}
		seen[id] = true
		if want[id] {
			found++
		} else {
			wrong++
		}
	}
	for _, k := range key {
		if !seen[k.Entry] {
			missed = append(missed, k.Entry)
		}
	}
	sort.Strings(missed)
	return found, wrong, missed
}
