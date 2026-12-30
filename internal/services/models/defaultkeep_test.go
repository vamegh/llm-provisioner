package models

import (
	"strings"
	"testing"
)

// TestCycleInstKeepsDefault: removing another model by cycling its INST through [D] to [ ] leaves the default
// with the model that had it when the menu opened; only removing that model itself leaves none, and the apply
// review then says so first.
func TestCycleInstKeepsDefault(t *testing.T) {
	m := testMenu(t, false)
	const a, b = "unsloth-qwen38-27b", "unsloth-flashnext-iq4xs"
	for i := range m.rows {
		switch m.rows[i].ID {
		case a:
			m.rows[i].Install, m.rows[i].Default = true, true
		case b:
			m.rows[i].Install, m.rows[i].Default = true, false
		default:
			m.rows[i].Default = false
		}
		m.orig[m.rows[i].ID] = m.rows[i]
	}
	rb := m.goTo(t, b)
	m.cycleInst() // [x] -> [D]
	if !rb.Default || m.rows[m.rowIndex(a)].Default {
		t.Fatalf("[D]: b %v a %v", rb.Default, m.rows[m.rowIndex(a)].Default)
	}
	m.cycleInst() // [D] -> [ ]
	if rb.Install || rb.Default || !m.rows[m.rowIndex(a)].Default {
		t.Fatalf("[ ]: b install %v default %v, a default %v (%s)", rb.Install, rb.Default, m.rows[m.rowIndex(a)].Default, m.msg)
	}
	if was, now := m.defaultChange(); was != a || now != a {
		t.Fatalf("default %s -> %s", was, now)
	}
	if strings.Contains(strings.Join(m.applyLines(), "\n"), "NO DEFAULT MODEL") {
		t.Error("warning shown while the default stays")
	}
	m.goTo(t, a)
	m.cycleInst() // the default itself: [D] -> [ ]
	if was, now := m.defaultChange(); was != a || now != "" {
		t.Fatalf("removing the default: %s -> %s", was, now)
	}
	if !strings.Contains(strings.Join(m.applyLines(), "\n"), "NO DEFAULT MODEL") {
		t.Error("no warning when the default goes")
	}
}
