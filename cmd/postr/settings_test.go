package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSettingPrecedence(t *testing.T) {
	t.Setenv("POSTR_HOME", t.TempDir())
	t.Setenv("POSTR_THEME", "")
	if v, from := setting("theme"); v != "default" || from != "default" {
		t.Fatalf("fresh: %s from %s", v, from)
	}
	if err := saveSetting("theme", "nord"); err != nil {
		t.Fatal(err)
	}
	if v, from := setting("theme"); v != "nord" || from != "file" {
		t.Fatalf("saved: %s from %s", v, from)
	}
	t.Setenv("POSTR_THEME", "gruvbox")
	if v, from := setting("theme"); v != "gruvbox" || from != "env" {
		t.Fatalf("env should win: %s from %s", v, from)
	}
	// a bad env value falls back to the file instead of breaking the app
	t.Setenv("POSTR_THEME", "nope")
	if v, _ := setting("theme"); v != "nord" {
		t.Fatalf("bad env value: got %s", v)
	}
}

func TestSettingFileHandEdited(t *testing.T) {
	home := t.TempDir()
	t.Setenv("POSTR_HOME", home)
	os.WriteFile(filepath.Join(home, "settings.json"), []byte(`{"charts":"sparkles","every":"2m"}`), 0o600)
	if v := settingValue("charts"); v != "braille" {
		t.Fatalf("unknown value should give the default, got %s", v)
	}
	if v := settingValue("every"); v != "2m" {
		t.Fatalf("custom every: got %s", v)
	}
}

func TestSaveSettingReset(t *testing.T) {
	t.Setenv("POSTR_HOME", t.TempDir())
	saveSetting("keys", "shown")
	if err := saveSetting("keys", ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := savedSettings()["keys"]; ok {
		t.Fatal("reset should drop the key from the file")
	}
	if err := saveSetting("every", "3s"); err == nil {
		t.Fatal("3s should be refused")
	}
	if err := saveSetting("colour", "x"); err == nil {
		t.Fatal("unknown setting should be refused")
	}
}

func TestCycle(t *testing.T) {
	c := []string{"a", "b", "c"}
	if cycle(c, "c", 1) != "a" || cycle(c, "a", -1) != "c" || cycle(c, "2m", 1) != "a" {
		t.Fatal("cycle wraps and restarts from the default")
	}
}

// every's choices go up to an hour; past that a post could be very late
func TestEveryChoices(t *testing.T) {
	d, _ := settingFor("every")
	for _, c := range d.choices {
		if err := d.check(c); err != nil {
			t.Errorf("choice %s refused: %v", c, err)
		}
	}
	for _, bad := range []string{"2h", "1d", "5s"} {
		if d.check(bad) == nil {
			t.Errorf("%s should be refused", bad)
		}
	}
}
