package harden

import (
	"strings"
	"testing"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
)

// The optional firewall opens the dsh port only when dsh is enabled.
func TestOpenPorts(t *testing.T) {
	o := config.Defaults()
	e := &env.Env{O: o}
	if got := strings.Join(openPorts(e, []string{"22"}), " "); got != "22 13305" {
		t.Errorf("without dsh: %s", got)
	}
	o.DSH = true
	if got := strings.Join(openPorts(e, []string{"22"}), " "); got != "22 3080 13305" {
		t.Errorf("with dsh: %s", got)
	}
	o.Listen = "localhost"
	if got := strings.Join(openPorts(e, []string{"2222"}), " "); got != "2222 3080" {
		t.Errorf("localhost API: %s", got)
	}
}
