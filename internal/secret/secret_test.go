package secret

import (
	"os"
	"path/filepath"
	"testing"
)

// POSTR_HOME pointing at the default dir must find the default logins
func TestServiceFor(t *testing.T) {
	u, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	def := filepath.Join(u, ".config", "postr")
	for _, h := range []string{"", def, def + "/", u + "/.config/./postr", "~/.config/postr"} {
		if got := serviceFor(h); got != "postr" {
			t.Errorf("serviceFor(%q) = %q, want postr", h, got)
		}
	}
	other := filepath.Join(u, "elsewhere")
	if got := serviceFor(other); got != "postr:"+other {
		t.Errorf("serviceFor(%q) = %q, want a separate entry", other, got)
	}
}
