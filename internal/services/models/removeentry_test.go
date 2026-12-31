package models

import (
	"strings"
	"testing"

	"llm-provisioner/internal/config"
)

// TestUpdateMenuRemoveEntry: a not-installed entry the user added is marked [-] in the Update menu and removed
// with its engine rows when the Update menu is left; an installed one and a catalog one are refused with the reason.
func TestUpdateMenuRemoveEntry(t *testing.T) {
	m := testMenu(t, false)
	m.e.O.ConfigFile = t.TempDir() + "/config.yaml"
	added := config.Model{ID: "someone-model-q4_k_m", Type: "chat", Family: "Qwen", Source: "someone/Model-GGUF:Q4_K_M", SizeGB: 5, RAMGiB: 9}
	row := config.Model{ID: "gufo@someone-model-q4_k_m", Engine: "gufo", Base: added.ID}
	m.e.O.ModelCatalog = append(m.e.O.ModelCatalog, added, row)
	config.SaveQuiet(m.e.O)
	config.LoadCatalog(m.e.O)
	m.rows = menuRows(m.e.O.Catalog)
	for _, r := range m.rows {
		m.orig[r.ID] = r
	}
	m.rebuild()
	m.hub = &hubState{lists: map[string][]hubModel{}, chosen: map[string]chosenBuild{}}
	if id := m.addedID("someone/Model-GGUF", "Q4_K_M"); id != added.ID {
		t.Fatalf("added id: %q", id)
	}
	m.toggleRemove(added.ID)
	if !m.hub.remove[added.ID] {
		t.Fatalf("not marked: %s", m.msg)
	}
	m.closeHub()
	if m.rowIndex(added.ID) >= 0 || m.rowIndex(row.ID) >= 0 {
		t.Fatal("still in the models menu")
	}
	for _, r := range m.e.O.ModelCatalog {
		if r.ID == added.ID || r.ID == row.ID {
			t.Fatalf("still in the config: %s", r.ID)
		}
	}
	if !strings.Contains(m.msg, "removed from the models menu") {
		t.Errorf("message: %s", m.msg)
	}
	// installed: refused, with how to uninstall
	inst := m.rows[0]
	for i := range m.rows {
		if m.rows[i].Type == "chat" && !m.rows[i].IsRow() {
			m.rows[i].Install = true
			inst = m.rows[i]
			break
		}
	}
	m.hub = &hubState{lists: map[string][]hubModel{}, chosen: map[string]chosenBuild{}}
	m.toggleRemove(inst.ID)
	if m.hub.remove[inst.ID] || !strings.Contains(m.msg, "uninstall it first") {
		t.Errorf("installed: %v %s", m.hub.remove[inst.ID], m.msg)
	}
	// a catalog model, not installed: stays
	for _, r := range m.rows {
		if !r.Install && !r.IsRow() {
			m.toggleRemove(r.ID)
			if m.hub.remove[r.ID] || !strings.Contains(m.msg, "comes with the tool") {
				t.Errorf("catalog model %s: %s", r.ID, m.msg)
			}
			break
		}
	}
}
