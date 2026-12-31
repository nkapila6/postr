package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/nkapila6/postr/internal/folder"
	"github.com/nkapila6/postr/internal/post"
)

var (
	newOpen  = ui.NewSignal(false)
	newMedia string // a dropped file, filled in when the dialog opens
	dropOver = ui.NewSignal(false)
)

// startDraft opens the new draft dialog, with media if a file was dropped.
func startDraft(media string) {
	newMedia = media
	newOpen.Set(false)
	newOpen.Set(true)
}

func mediaFile(p string) bool {
	return post.MediaKind(p) != ""
}

// onDrop takes files dragged onto the window: the first picture or video
// starts a draft.
func onDrop(files []string) {
	dropOver.Set(false)
	for _, f := range files {
		if mediaFile(f) {
			startDraft(f)
			return
		}
	}
	flash.Set("drop a .mp4, .mov, .jpg or .png to start a draft")
}

// newDraftDialog builds a spec and hands it to postr post --draft, so the
// CLI's defaults and checks apply as they do to any post.
func newDraftDialog(rev *ui.Signal[int]) {
	ui.Dialog(newOpen, func(panel ui.Element) {
		panel.Label("New draft").Style(s.Width(620))
		d := get()
		media := ui.NewSignal(newMedia)
		text := ui.NewSignal("")
		title := ui.NewSignal("")
		when := ui.NewSignal(time.Now().AddDate(0, 0, 1).Format("2006-01-02") + " 10:00")
		errMsg := ui.NewSignal("")
		picked := ui.NewSignal("") // "|platform:name|" for each account chosen
		if newMedia != "" {
			title.Set(strings.TrimSuffix(filepath.Base(newMedia), filepath.Ext(newMedia)))
		}
		has := func(k string) bool { return strings.Contains(picked.Get(), "|"+k+"|") }
		hasPlat := func(p string) bool { return strings.Contains(picked.Get(), "|"+p+":") }

		ui.Column().Style(s.Gap(14)).Children(func() {
			ui.Text("New draft").Style(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(ink))
			field("Where", func() {
				ui.Row().Style(rowS, s.Gap(6), s.Wrap(true)).Children(func() {
					for i, a := range d.accts {
						k := a.Key()
						col := acctPalette[i%len(acctPalette)]
						ui.Row().Style(rowS, s.Gap(6), s.Padding(4, 10), s.Radius(8), s.BorderWidth(1), s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								if has(k) {
									return s.Of(s.BorderColor(col), s.Background(col.Alpha(0.14)))
								}
								return s.Of(s.BorderColor(line))
							})).Label("post to " + k).Focusable().
							OnClick(func() {
								cur := picked.Peek()
								if strings.Contains(cur, "|"+k+"|") {
									picked.Set(strings.Replace(cur, "|"+k+"|", "", 1))
									return
								}
								// one account per platform, like a post spec
								var keep []string
								for _, x := range strings.Split(strings.Trim(cur, "|"), "||") {
									if x != "" && !strings.HasPrefix(x, a.Platform+":") {
										keep = append(keep, "|"+x+"|")
									}
								}
								picked.Set(strings.Join(keep, "") + "|" + k + "|")
							}).Children(func() {
							dot(col, 7)
							ui.Text(a.Name).Style(s.FontSize(12), s.TextColor(ink))
							ui.Text(platformShort(a.Platform)).Style(tiny)
						})
					}
				})
			})
			field("Video or picture", func() {
				ui.TextInput(media).Label("Media file").Placeholder("drop a file on the window, or paste its path")
			})
			ui.Show(func() bool { return hasPlat("youtube") }, func() {
				field("YouTube title", func() { ui.TextInput(title).Label("YouTube title") })
			})
			field("Text", func() {
				ui.TextArea(text).Lines(4, 10).Label("Post text").Placeholder("caption, LinkedIn text and YouTube description")
			})
			field("When it would go out", func() {
				ui.Row().Style(rowS, s.Gap(8)).Children(func() {
					ui.TextInput(when).Label("When").Style(s.Width(200))
					ui.Text(func() string {
						t, err := folder.ParseWhen(when.Get(), time.Now())
						if err != nil {
							return "try 2027-01-12 09:30 or fri 18:00"
						}
						return t.Format("Monday 2 January, 15:04") + ". It stays a draft until you schedule it."
					}).Style(small)
				})
			})
			ui.Text(errMsg).Style(s.FontSize(12), s.TextColor(bad))
			ui.Row().Style(rowS, s.Gap(8)).Children(func() {
				ui.Spacer()
				btn("Cancel", false, func() { newOpen.Set(false) })
				btn("Save draft", true, func() {
					var accts []string
					for _, x := range strings.Split(strings.Trim(picked.Peek(), "|"), "||") {
						if x != "" {
							accts = append(accts, x)
						}
					}
					spec, err := draftSpec(accts, strings.TrimSpace(media.Peek()), text.Peek(), title.Peek(), when.Peek())
					if err != "" {
						errMsg.Set(err)
						return
					}
					if out, err := saveDraft(spec); err != nil {
						errMsg.Set(strings.TrimPrefix(strings.TrimSpace(out), "postr: "))
						return
					}
					newOpen.Set(false)
					flash.Set("draft saved: it's in Queue under Drafts and in the calendar's tray")
					update(loadLocal)
					rev.Set(rev.Peek() + 1)
				})
			})
		})
	})
}

func draftSpec(accts []string, media, text, title, when string) (post.Spec, string) {
	var sp post.Spec
	if len(accts) == 0 {
		return sp, "pick at least one account"
	}
	t, err := folder.ParseWhen(when, time.Now())
	if err != nil {
		return sp, "the time doesn't read: " + err.Error()
	}
	sp.At, sp.Text = &t, text
	if media != "" {
		abs, err := filepath.Abs(strings.Trim(media, `"'`))
		if err != nil {
			return sp, err.Error()
		}
		sp.Media = abs
	}
	for _, a := range accts {
		plat, name, _ := strings.Cut(a, ":")
		sp.Targets = append(sp.Targets, plat)
		switch plat {
		case "youtube":
			sp.YouTube = &post.YouTubeOpts{Account: name, Title: title}
		case "instagram":
			sp.Instagram = &post.InstagramOpts{Account: name}
		case "linkedin":
			sp.LinkedIn = &post.LinkedInOpts{Account: name}
			if media == "" {
				sp.LinkedIn.Media = post.NoMedia
			}
		}
	}
	// keep the platforms in postr's own order
	slices.SortFunc(sp.Targets, func(a, b string) int { return slices.Index(post.Order, a) - slices.Index(post.Order, b) })
	return sp, ""
}

func saveDraft(sp post.Spec) (string, error) {
	f, err := os.CreateTemp("", "postr-draft-*.json")
	if err != nil {
		return err.Error(), err
	}
	defer os.Remove(f.Name()) // our own temp file
	if err := json.NewEncoder(f).Encode(sp); err != nil {
		f.Close()
		return err.Error(), err
	}
	f.Close()
	out, err := exec.Command(postrBin(), "post", f.Name(), "--draft").CombinedOutput()
	return string(out), err
}
