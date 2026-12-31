package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nkapila6/postr/internal/post"
)

func ids(rows [][]block) [][]string {
	var out [][]string
	for _, r := range rows {
		var ids []string
		for _, b := range r {
			ids = append(ids, b.ID)
		}
		out = append(out, ids)
	}
	return out
}

func TestPackRows(t *testing.T) {
	got := ids(packRows(defaultHome))
	want := [][]string{{"summary"}, {"accounts"}, {"views", "share"}, {"upnext", "top", "days"}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("default home packs as %v", got)
	}
	got = ids(packRows([]block{{"top", "small", false}, {"views", "large", false}, {"share", "small", true}, {"days", "large", false}}))
	want = [][]string{{"top", "views"}, {"days"}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("got %v, want %v (hidden left out, a large that doesn't fit starts a row)", got, want)
	}
}

func TestLoadLayout(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("POSTR_HOME", dir)
	if got := loadLayout(); !slices.Equal(got, defaultHome) {
		t.Fatalf("no file should give the default, got %v", got)
	}
	raw := `{"home":[{"id":"days","size":"full"},{"id":"gone","size":"small"},{"id":"summary","size":"large"},{"id":"days","size":"small"},{"id":"top","size":"small","hidden":true}]}`
	os.WriteFile(filepath.Join(dir, "gui.json"), []byte(raw), 0o600)
	got := loadLayout()
	if got[0] != (block{"days", "full", false}) {
		t.Fatalf("first block %v", got[0])
	}
	if got[1] != (block{"summary", "full", false}) {
		t.Fatalf("summary can only be full width, got %v", got[1])
	}
	if got[2] != (block{"top", "small", true}) {
		t.Fatalf("hidden not kept: %v", got[2])
	}
	var names []string
	for _, b := range got {
		names = append(names, b.ID)
	}
	if len(got) != len(defaultHome) || slices.Contains(names, "gone") {
		t.Fatalf("want every known block once and nothing unknown, got %v", names)
	}
}

func TestWarnings(t *testing.T) {
	out := "1 post scheduled for Mon\nwarning: abc: YouTube: nope\nwarning: def: YouTube: also\n"
	if got := warnings(out); got != "abc: YouTube: nope; def: YouTube: also" {
		t.Fatalf("got %q", got)
	}
	if warnings("all fine\n") != "" {
		t.Fatal("no warnings should give empty")
	}
}

func TestDraftSpec(t *testing.T) {
	if _, err := draftSpec(nil, "", "hi", "", "2027-01-05 10:00"); err == "" {
		t.Fatal("no accounts should be refused")
	}
	if _, err := draftSpec([]string{"linkedin:me"}, "", "hi", "", "not a time"); err == "" {
		t.Fatal("a bad time should be refused")
	}
	sp, err := draftSpec([]string{"linkedin:me", "youtube:chan", "instagram:ig"}, "", "hi", "Title", "2027-01-05 10:00")
	if err != "" {
		t.Fatal(err)
	}
	if !slices.Equal(sp.Targets, []string{"youtube", "instagram", "linkedin"}) {
		t.Fatalf("targets %v, want postr's order", sp.Targets)
	}
	if sp.LinkedIn.Media != post.NoMedia || sp.YouTube.Title != "Title" || sp.Instagram.Account != "ig" {
		t.Fatalf("spec %+v", sp)
	}
	sp, _ = draftSpec([]string{"linkedin:me"}, "rel/clip.mp4", "hi", "", "2027-01-05 10:00")
	if !filepath.IsAbs(sp.Media) || sp.LinkedIn.Media != "" {
		t.Fatalf("media should be absolute and LinkedIn take it: %q %q", sp.Media, sp.LinkedIn.Media)
	}
}
