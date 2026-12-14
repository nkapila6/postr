// Package post defines the post spec: one JSON file describing what to publish where.
package post

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Order is the publish order. YouTube goes first so LinkedIn text can link to the video.
var Order = []string{"youtube", "linkedin"}

type Spec struct {
	Targets  []string      `json:"targets"`
	At       *time.Time    `json:"at,omitempty"`
	Text     string        `json:"text"`
	Media    string        `json:"media,omitempty"`
	YouTube  *YouTubeOpts  `json:"youtube,omitempty"`
	LinkedIn *LinkedInOpts `json:"linkedin,omitempty"`
}

type YouTubeOpts struct {
	Media       string   `json:"media,omitempty"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"` // defaults to Text
	Tags        []string `json:"tags,omitempty"`
	Privacy     string   `json:"privacy,omitempty"`  // public, unlisted, private
	Category    string   `json:"category,omitempty"` // numeric id, 22 = People & Blogs
	Kids        bool     `json:"kids,omitempty"`
	Thumbnail   string   `json:"thumbnail,omitempty"`
	Playlist    string   `json:"playlist,omitempty"`
	Captions    string   `json:"captions,omitempty"` // .srt or .vtt, added as an English track
	// Account picks which signed-in channel posts it (postr auth youtube --account NAME).
	Account string `json:"account,omitempty"`
}

// NoMedia opts a platform out of the top-level media, e.g. a LinkedIn text post linking the video.
const NoMedia = "none"

type LinkedInOpts struct {
	Media      string `json:"media,omitempty"` // defaults to Spec.Media, "none" for text only
	Text       string `json:"text,omitempty"`  // defaults to Text
	As         string `json:"as,omitempty"`    // "me" or "org:<id>"
	Visibility string `json:"visibility,omitempty"`
	MediaTitle string `json:"media_title,omitempty"`
	// Raw skips escaping LinkedIn's reserved characters, for hand-written mentions.
	Raw bool `json:"raw,omitempty"`
}

// Result is what a platform hands back after publishing.
type Result struct {
	ID  string `json:"id"`
	URL string `json:"url"`
	// Warnings are non-fatal follow-up failures. Retrying would duplicate the post, so we don't.
	Warnings []string `json:"warnings,omitempty"`
}

// Load reads a spec and resolves media paths relative to the spec file,
// so the queue keeps working no matter where the daemon's cwd is.
func Load(path string) (*Spec, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Spec
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields() // catch typos like "privcy" instead of silently ignoring them
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	base, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	abs := func(p *string) {
		if *p != "" && *p != NoMedia && !filepath.IsAbs(*p) {
			*p = filepath.Join(base, *p)
		}
	}
	abs(&s.Media)
	if s.YouTube != nil {
		abs(&s.YouTube.Media)
		abs(&s.YouTube.Thumbnail)
		abs(&s.YouTube.Captions)
	}
	if s.LinkedIn != nil {
		abs(&s.LinkedIn.Media)
	}
	s.defaults()
	return &s, s.Validate()
}

func (s *Spec) defaults() {
	if s.YouTube == nil && s.Has("youtube") {
		s.YouTube = &YouTubeOpts{}
	}
	if s.LinkedIn == nil && s.Has("linkedin") {
		s.LinkedIn = &LinkedInOpts{}
	}
	if y := s.YouTube; y != nil {
		y.Media = or(y.Media, s.Media)
		y.Description = or(y.Description, s.Text)
		y.Privacy = or(y.Privacy, "public")
		y.Category = or(y.Category, "22")
	}
	if l := s.LinkedIn; l != nil {
		l.Media = or(l.Media, s.Media)
		if l.Media == NoMedia {
			l.Media = ""
		}
		l.Text = or(l.Text, s.Text)
		l.As = or(l.As, "me")
		l.Visibility = or(l.Visibility, "PUBLIC")
	}
}

func (s *Spec) Has(target string) bool { return slices.Contains(s.Targets, target) }

// Validate checks everything we can before touching the network.
// Failing here is cheap; failing halfway through a cross-post is not.
func (s *Spec) Validate() error {
	var errs []error
	if len(s.Targets) == 0 {
		errs = append(errs, errors.New("targets is empty"))
	}
	for _, t := range s.Targets {
		if !slices.Contains(Order, t) {
			errs = append(errs, fmt.Errorf("unknown target %q", t))
		}
	}
	if y := s.YouTube; s.Has("youtube") {
		if y.Media == "" {
			errs = append(errs, errors.New("youtube needs a video (media)"))
		}
		if y.Title == "" {
			errs = append(errs, errors.New("youtube.title is required"))
		}
		if len(y.Title) > 100 {
			errs = append(errs, errors.New("youtube.title is over 100 chars"))
		}
		if !slices.Contains([]string{"public", "unlisted", "private"}, y.Privacy) {
			errs = append(errs, fmt.Errorf("youtube.privacy %q is not public/unlisted/private", y.Privacy))
		}
		errs = append(errs, fileExists(y.Media), fileExists(y.Thumbnail), fileExists(y.Captions))
		if strings.Contains(y.Title+y.Description, "{{linkedin.") {
			errs = append(errs, errors.New("youtube can't reference linkedin, it publishes first"))
		}
	}
	if l := s.LinkedIn; s.Has("linkedin") {
		if l.Text == "" && l.Media == "" {
			errs = append(errs, errors.New("linkedin needs text or media"))
		}
		if len(l.Text) > 3000 {
			errs = append(errs, errors.New("linkedin text is over 3000 chars"))
		}
		if l.As != "me" && !strings.HasPrefix(l.As, "org:") {
			errs = append(errs, fmt.Errorf(`linkedin.as must be "me" or "org:<id>", got %q`, l.As))
		}
		if l.Media != "" {
			if MediaKind(l.Media) == "" {
				errs = append(errs, fmt.Errorf("linkedin media %s: want .mp4, .jpg, .png or .gif", l.Media))
			}
			errs = append(errs, fileExists(l.Media))
		}
		if strings.Contains(l.Text, "{{youtube.") && !s.Has("youtube") {
			errs = append(errs, errors.New("linkedin text uses {{youtube.*}} but youtube isn't a target"))
		}
	}
	return errors.Join(errs...) // nil entries are dropped
}

// MediaKind classifies a file by extension: "video", "image" or "".
func MediaKind(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4":
		return "video"
	case ".jpg", ".jpeg", ".png", ".gif":
		return "image"
	}
	return ""
}

var placeholder = regexp.MustCompile(`\{\{\s*([a-z]+\.[a-z]+)\s*\}\}`)

// Expand fills {{platform.field}} placeholders from earlier results.
// Unknown placeholders are an error so we never post a literal "{{youtube.url}}".
func Expand(text string, vars map[string]string) (string, error) {
	var missing []string
	out := placeholder.ReplaceAllStringFunc(text, func(m string) string {
		key := placeholder.FindStringSubmatch(m)[1]
		v, ok := vars[key]
		if !ok {
			missing = append(missing, key)
			return m
		}
		return v
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("no value for %s", strings.Join(missing, ", "))
	}
	return out, nil
}

func fileExists(p string) error {
	if p == "" {
		return nil
	}
	if _, err := os.Stat(p); err != nil {
		return fmt.Errorf("media: %w", err)
	}
	return nil
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
