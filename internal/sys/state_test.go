package sys

import "testing"

// A damaged state file is an error (never silently reset); an empty or missing one is an empty state.
func TestParseState(t *testing.T) {
	if _, err := parseState([]byte("{\"values\": {\"a\": ")); err == nil {
		t.Error("damaged JSON was accepted")
	}
	for _, in := range []string{"", "  \n"} {
		d, err := parseState([]byte(in))
		if err != nil || d.Values == nil || len(d.Values) != 0 {
			t.Errorf("%q: %v %v", in, d, err)
		}
	}
	d, err := parseState([]byte(`{"values": {"model_disk:x": "data"}}`))
	if err != nil || d.Values["model_disk:x"] != "data" {
		t.Errorf("%v %v", d, err)
	}
}
