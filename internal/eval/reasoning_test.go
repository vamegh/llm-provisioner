package eval

import (
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// check reads the ledger as a reader would and lists every entry that breaks a rule (independent of the generator).
func check(doc string) map[string]string {
	reg := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^- (P-\d{3}):`).FindAllStringSubmatch(doc, -1) {
		reg[m[1]] = true
	}
	line := regexp.MustCompile(`^(E\d{4}) \| (\d{4}-\d{2}-\d{2}) \| (.*)$`)
	recv := regexp.MustCompile(`^Received (\d+) x (P-\d{3}) from supplier S-\d+: stock (-?\d+)$`)
	ship := regexp.MustCompile(`^Shipped (\d+) x (P-\d{3}) for order (O-\d+): stock (-?\d+)$`)
	count := regexp.MustCompile(`^Count (P-\d{3}): stock (-?\d+)$`)
	open := regexp.MustCompile(`^Order (O-\d+) opened for customer C-\d+$`)
	bad := map[string]string{}
	stock := map[string]int{}
	opened := map[string]bool{}
	prev := ""
	for _, l := range strings.Split(doc, "\n") {
		m := line.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		id, date, ev := m[1], m[2], m[3]
		if prev != "" && date < prev {
			bad[id] = "date"
		}
		prev = date
		atoi := func(s string) int { n, _ := strconv.Atoi(s); return n }
		part := func(p string, delta, printed int) {
			if !reg[p] {
				bad[id] = "unknown-part"
			}
			if stock[p]+delta != printed && bad[id] == "" {
				bad[id] = "arithmetic"
			}
			stock[p] = printed
		}
		switch {
		case recv.MatchString(ev):
			x := recv.FindStringSubmatch(ev)
			part(x[2], atoi(x[1]), atoi(x[3]))
		case ship.MatchString(ev):
			x := ship.FindStringSubmatch(ev)
			if !opened[x[3]] {
				bad[id] = "unknown-order"
			}
			part(x[2], -atoi(x[1]), atoi(x[4]))
		case count.MatchString(ev):
			x := count.FindStringSubmatch(ev)
			part(x[1], 0, atoi(x[2]))
		case open.MatchString(ev):
			x := open.FindStringSubmatch(ev)
			if opened[x[1]] {
				bad[id] = "duplicate-order"
			}
			opened[x[1]] = true
		case strings.HasPrefix(ev, "Note: "):
		default:
			bad[id] = "unparsed: " + ev
		}
	}
	return bad
}

func TestReasoningKeyMatchesDocument(t *testing.T) {
	doc, key := Reasoning()
	if len(key) != ReasoningErrors {
		t.Fatalf("key has %d issues, want %d", len(key), ReasoningErrors)
	}
	if n := len(doc); n < reasoningChars || n > reasoningChars+2000 {
		t.Fatalf("document is %d characters, want about %d (50 KB)", n, reasoningChars)
	}
	got := check(doc)
	want := map[string]string{}
	kinds := map[string]int{}
	for _, k := range key {
		want[k.Entry] = k.Kind
		kinds[k.Kind]++
	}
	var diff []string
	for id, k := range got {
		if want[id] != k {
			diff = append(diff, id+" checker:"+k+" key:"+want[id])
		}
	}
	for id, k := range want {
		if got[id] == "" {
			diff = append(diff, id+" key:"+k+" checker: none")
		}
	}
	sort.Strings(diff)
	if len(diff) > 0 {
		t.Fatalf("the answer key does not match the document:\n%s", strings.Join(diff, "\n"))
	}
	for _, k := range []string{"arithmetic", "date", "duplicate-order", "unknown-order", "unknown-part"} {
		if kinds[k] != 4 {
			t.Errorf("%s: %d planted, want 4", k, kinds[k])
		}
	}
	doc2, _ := Reasoning()
	if doc2 != doc {
		t.Fatal("the document is not the same on every run")
	}
}

func TestScoreReasoning(t *testing.T) {
	key := []Issue{{"E0100", "date"}, {"E0200", "arithmetic"}, {"E0300", "date"}}
	f, w, miss := ScoreReasoning("Found these:\nE0100: date goes back, unlike E0099\n- E0100 again\n2. **E0250**: wrong\n| E0200 | stock off |\nIn total E0777 was fine.", key)
	if f != 2 || w != 1 || len(miss) != 1 || miss[0] != "E0300" {
		t.Fatalf("found %d wrong %d missed %v", f, w, miss)
	}
}

// testdata/reasoning-ledger.md and its key are the copies to read by hand; they must match what eval sends.
func TestReasoningCopyIsCurrent(t *testing.T) {
	doc, key := Reasoning()
	b, err := os.ReadFile("testdata/reasoning-ledger.md")
	if err != nil || string(b) != doc {
		t.Fatalf("testdata/reasoning-ledger.md is not the current document (regenerate it): %v", err)
	}
	k, _ := os.ReadFile("testdata/reasoning-ledger.key.md")
	for _, x := range key {
		if !strings.Contains(string(k), "- "+x.Entry+": "+x.Kind+"\n") {
			t.Fatalf("the key file misses %s", x.Entry)
		}
	}
}
