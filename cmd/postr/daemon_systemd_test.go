package main

import (
	"strings"
	"testing"
)

// paths with spaces, % and $ must survive systemd's unit parsing
func TestSystemdUnit(t *testing.T) {
	t.Setenv("POSTR_HOME", "/tmp/a b/100%")
	u := string(systemdUnit("/opt/my $apps/postr", "/home/x/.local/state/postr/postr.log"))
	for _, want := range []string{
		`ExecStart="/opt/my $$apps/postr" run`,
		`Environment="POSTR_HOME=/tmp/a b/100%%"`,
		"StandardOutput=append:/home/x/.local/state/postr/postr.log",
		"Restart=always",
		"WantedBy=default.target",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("unit is missing %q:\n%s", want, u)
		}
	}
}
