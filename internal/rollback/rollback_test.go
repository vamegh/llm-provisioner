package rollback

import (
	"strings"
	"testing"
	"time"
)

// Pruning deletes the oldest entries beyond the limit and never the one in use.
func TestPruneList(t *testing.T) {
	l := []Entry{{Label: "5"}, {Label: "4", Active: true}, {Label: "3"}, {Label: "2"}, {Label: "1"}} // newest first
	got := pruneList(l, 3)
	if len(got) != 2 || got[0].Label != "1" || got[1].Label != "2" {
		t.Fatalf("prune 3: %+v", got)
	}
	if got := pruneList(l, 5); got != nil {
		t.Fatalf("prune 5: %+v", got)
	}
	if got := pruneList(l, 0); got != nil {
		t.Fatalf("no limit: %+v", got)
	}
	// the active one is the oldest: still kept, the others go first
	l = []Entry{{Label: "3"}, {Label: "2"}, {Label: "1", Active: true}}
	got = pruneList(l, 1)
	if len(got) != 2 || got[0].Label != "2" || got[1].Label != "3" {
		t.Fatalf("active oldest: %+v", got)
	}
}

// A Debian package version and the release tag name the same Lemonade version.
func TestSameVersion(t *testing.T) {
	if !sameVersion("2026.50.10", "2026.50.10-debian13") || sameVersion("2026.50.10", "2026.50.1") || sameVersion("", "") {
		t.Fatal("sameVersion")
	}
}

// The menu groups the entries by part, marks the one in use and offers Enter only for the others.
func TestMenuRender(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	llama := []Entry{{Kind: KindLlama, Label: "b13235", Time: now.Add(-2 * time.Hour), Active: true},
		{Kind: KindLlama, Label: "b13209", Time: now.Add(-72 * time.Hour)}}
	conf := []Entry{{Kind: KindConfig, Label: "2026-12-26 11:00:00", Target: "/etc/llm-provision/config.yaml", Time: now.Add(-time.Hour)}}
	m := &menu{rows: rowsFor(llama, nil, conf), keep: 5, w: 120, h: 30}
	m.cur = m.next(-1, 1)
	m.cur = m.next(m.cur, 1) // the older build
	out := m.render(now)
	for _, want := range []string{"llama.cpp builds", "b13235", "in use", "b13209", "3 days ago", "Lemonade versions",
		"(nothing kept yet)", "Configuration: /etc/llm-provision/config.yaml", "point /opt/llama.cpp at b13209"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	m.cur = m.next(-1, 1) // the active build: no Enter
	if !strings.Contains(m.render(now), "This is the one in use.") {
		t.Error("active help")
	}
}
