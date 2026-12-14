// Package folder turns a directory of videos into a list of uploads.
//
// Metadata comes from, in order: a postr.json manifest, an upload.md with one
// "### file.mp4" section per video, or nothing (title from the file name).
// What's already been posted is tracked per account in postr-<account>.json,
// so running schedule twice never uploads a video twice to the same channel.
package folder

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Item struct {
	File        string   `json:"file"` // relative to the folder, or absolute
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Privacy     string   `json:"privacy,omitempty"`
	Thumbnail   string   `json:"thumbnail,omitempty"`
	Captions    string   `json:"captions,omitempty"`
	Playlist    string   `json:"playlist,omitempty"`
	Category    string   `json:"category,omitempty"`

	Path string `json:"-"` // resolved file on disk, empty if missing
}

var videoExt = map[string]bool{".mp4": true, ".mov": true, ".m4v": true, ".webm": true, ".mkv": true}

// Load reads dir's videos and their metadata. source says where the metadata came from.
func Load(dir string) (items []Item, source string, err error) {
	switch {
	case exists(filepath.Join(dir, "postr.json")):
		items, err = loadJSON(filepath.Join(dir, "postr.json"))
		source = "postr.json"
	case exists(filepath.Join(dir, "upload.md")):
		items, err = loadMarkdown(filepath.Join(dir, "upload.md"))
		source = "upload.md"
	default:
		items, err = loadBare(dir)
		source = "file names"
	}
	if err != nil {
		return nil, source, err
	}
	for i := range items {
		items[i].Path = locate(dir, items[i].File)
		items[i].Thumbnail = resolve(dir, items[i].Thumbnail)
		items[i].Captions = resolve(dir, items[i].Captions)
	}
	return items, source, nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func resolve(dir, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(dir, p)
}

// locate finds a video next to the manifest or in the usual output subfolders.
func locate(dir, file string) string {
	if filepath.IsAbs(file) {
		if exists(file) {
			return file
		}
		return ""
	}
	for _, sub := range []string{"", "reels", "shorts", "videos", "out"} {
		if p := filepath.Join(dir, sub, file); exists(p) {
			return p
		}
	}
	return ""
}

func loadJSON(path string) ([]Item, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var items []Item
	if err := json.Unmarshal(b, &items); err != nil {
		var wrapped struct{ Videos []Item }
		if json.Unmarshal(b, &wrapped) != nil || wrapped.Videos == nil {
			return nil, fmt.Errorf("%s: want a list of {file, title, ...}: %w", path, err)
		}
		items = wrapped.Videos
	}
	for i, it := range items {
		if it.File == "" || it.Title == "" {
			return nil, fmt.Errorf("%s: entry %d needs file and title", path, i+1)
		}
	}
	return items, nil
}

var (
	mdSection = regexp.MustCompile(`(?m)^#{2,4} +(\S+\.(?:mp4|mov|m4v|webm|mkv))\b.*$`)
	mdTitle   = regexp.MustCompile(`(?m)^\*\*Title:?\*\*:? *(.+)$`)
	mdTags    = regexp.MustCompile(`(?m)^\*\*Tags:?\*\*:? *(.+)$`)
	hashtag   = regexp.MustCompile(`#(\w+)`)
)

// loadMarkdown reads sections like:
//
//	### clip-1.mp4
//	**Title:** Hook title #shorts
//	**Description:**
//	Body text...
//	#tag #tag
//
// If a section has a **YouTube** block (and other platforms after it), only that block is used.
func loadMarkdown(path string) ([]Item, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := string(b)
	locs := mdSection.FindAllStringSubmatchIndex(text, -1)
	var items []Item
	for i, l := range locs {
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		body := text[l[1]:end]
		if j := strings.Index(body, "**YouTube**"); j >= 0 {
			body = body[j+len("**YouTube**"):]
			for _, next := range []string{"**Instagram**", "**LinkedIn**", "**TikTok**", "**X**"} {
				if k := strings.Index(body, next); k >= 0 {
					body = body[:k]
				}
			}
		}
		// stop at a horizontal rule or the next heading
		if k := regexp.MustCompile(`(?m)^(---|## )`).FindStringIndex(body); k != nil {
			body = body[:k[0]]
		}
		m := mdTitle.FindStringSubmatch(body)
		if m == nil {
			continue // a section with no YouTube title isn't meant for YouTube
		}
		it := Item{File: text[l[2]:l[3]], Title: strings.TrimSpace(m[1])}
		if _, d, ok := strings.Cut(body, "**Description:**"); ok {
			it.Description = strings.TrimSpace(d)
		}
		if t := mdTags.FindStringSubmatch(body); t != nil {
			for _, x := range strings.Split(t[1], ",") {
				it.Tags = append(it.Tags, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(x), "#")))
			}
		} else if it.Description != "" {
			// hashtags on the description's last line double as tags
			lines := strings.Split(it.Description, "\n")
			for _, h := range hashtag.FindAllStringSubmatch(lines[len(lines)-1], -1) {
				it.Tags = append(it.Tags, h[1])
			}
		}
		items = append(items, it)
	}
	if len(items) == 0 {
		return nil, errors.New(path + ": no \"### file.mp4\" sections with a **Title:** line")
	}
	return items, nil
}

func loadBare(dir string) ([]Item, error) {
	var items []Item
	for _, sub := range []string{"", "reels", "shorts", "videos"} {
		ents, _ := os.ReadDir(filepath.Join(dir, sub))
		for _, e := range ents {
			if e.IsDir() || !videoExt[strings.ToLower(filepath.Ext(e.Name()))] {
				continue
			}
			items = append(items, Item{File: filepath.Join(sub, e.Name()), Title: niceTitle(e.Name())})
		}
	}
	if len(items) == 0 {
		return nil, errors.New("no videos here (looked in ., reels/, shorts/, videos/)")
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].File < items[j].File })
	return items, nil
}

func niceTitle(name string) string {
	s := strings.TrimSuffix(name, filepath.Ext(name))
	s = strings.NewReplacer("-", " ", "_", " ").Replace(s)
	if s != "" {
		s = strings.ToUpper(s[:1]) + s[1:]
	}
	return s
}

// Posted is the per-account record of what went up from this folder.
type Posted struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	PublishAt time.Time `json:"publish_at,omitzero"`
	Uploaded  time.Time `json:"uploaded"`
}

func logPath(dir, account string) string { return filepath.Join(dir, "postr-"+account+".json") }

func ReadLog(dir, account string) map[string]Posted {
	m := map[string]Posted{}
	if b, err := os.ReadFile(logPath(dir, account)); err == nil {
		json.Unmarshal(b, &m)
	}
	return m
}

func WriteLog(dir, account string, m map[string]Posted) error {
	b, _ := json.MarshalIndent(m, "", "  ")
	return os.WriteFile(logPath(dir, account), append(b, '\n'), 0o644)
}

// Slots spreads n posts from start, one every `every`.
func Slots(start time.Time, every time.Duration, n int) []time.Time {
	out := make([]time.Time, n)
	for i := range out {
		out[i] = start.Add(time.Duration(i) * every)
	}
	return out
}

// ParseWhen understands "2026-12-15 18:00", RFC 3339, "tomorrow 18:00", "today 9am",
// "18:00" (next time it's 18:00) and "now". Times are local unless they carry a zone.
func ParseWhen(s string, now time.Time) (time.Time, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "now" || s == "" {
		return now, nil
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	rel := ""
	for _, w := range []string{"today", "tomorrow"} {
		if strings.HasPrefix(s, w) {
			rel, s = w, strings.TrimSpace(strings.TrimPrefix(s, w))
		}
	}
	if rel != "" || !strings.ContainsAny(s, "-/") {
		clock, err := parseClock(s)
		if err != nil {
			return time.Time{}, err
		}
		t := day.Add(clock)
		switch {
		case rel == "tomorrow":
			t = t.AddDate(0, 0, 1)
		case rel == "" && !t.After(now):
			t = t.AddDate(0, 0, 1)
		}
		return t, nil
	}
	for _, f := range []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02 3pm", "2006-01-02"} {
		if t, err := time.ParseInLocation(f, s, now.Location()); err == nil {
			return t, nil
		}
		if t, err := time.Parse(f, strings.ToUpper(s)); err == nil && f == time.RFC3339 {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("can't read %q as a time (try \"tomorrow 18:00\" or \"2026-12-15 18:00\")", s)
}

func parseClock(s string) (time.Duration, error) {
	if s == "" {
		return 18 * time.Hour, nil // a sensible evening default
	}
	for _, f := range []string{"15:04", "3pm", "3:04pm", "15"} {
		if t, err := time.Parse(f, s); err == nil {
			return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute, nil
		}
	}
	return 0, fmt.Errorf("can't read %q as a time of day", s)
}

// ParseEvery understands Go durations plus days: "24h", "12h", "1d", "2d", "90m".
func ParseEvery(s string) (time.Duration, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if n, ok := strings.CutSuffix(s, "d"); ok {
		var d int
		if _, err := fmt.Sscan(n, &d); err == nil && d > 0 {
			return time.Duration(d) * 24 * time.Hour, nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("can't read %q as a gap (try 24h, 12h or 2d)", s)
	}
	return d, nil
}
