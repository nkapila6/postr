package main

// Thumbnails in the terminal. Terminals that speak kitty's graphics protocol
// (kitty, Ghostty) get the real image through Unicode placeholders: the image is
// sent once, then drawn by ordinary characters, so it moves and disappears with
// the rest of the TUI on every redraw. Everything else gets half-block
// characters, two pixels per cell in true colour.

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/queue"
)

type imgMode int

const (
	imgOff imgMode = iota
	imgBlocks
	imgKitty
)

// imageMode picks how to draw. The images setting (or POSTR_IMAGES) set to
// kitty, blocks or off overrides the guess.
func imageMode() imgMode {
	switch settingValue("images") {
	case "off":
		return imgOff
	case "blocks":
		return imgBlocks
	case "kitty":
		return imgKitty
	}
	if os.Getenv("TMUX") != "" {
		// tmux needs passthrough for kitty graphics and usually doesn't have it on
		return imgBlocks
	}
	if os.Getenv("KITTY_WINDOW_ID") != "" || os.Getenv("TERM") == "xterm-kitty" ||
		os.Getenv("TERM_PROGRAM") == "ghostty" || os.Getenv("GHOSTTY_RESOURCES_DIR") != "" {
		return imgKitty
	}
	return imgBlocks
}

// thumbCols is the widest a thumbnail gets; tall images shrink to thumbMaxRows.
const (
	thumbCols    = 32
	thumbMaxRows = 16
)

type thumb struct {
	img        image.Image
	err        error
	cols, rows int
	id         uint32 // kitty image id, 0 until sent
	blocks     string // cached half-block rendering
}

type thumbMsg struct {
	url string
	img image.Image
	err error
}

// thumbBox fits an image into thumbCols x thumbMaxRows cells, taking a cell as
// twice as tall as it is wide.
func thumbBox(img image.Image) (int, int) {
	b := img.Bounds()
	if b.Dx() == 0 || b.Dy() == 0 {
		return 0, 0
	}
	cols := thumbCols
	rows := (cols*b.Dy() + b.Dx()) / (2 * b.Dx())
	if rows > thumbMaxRows {
		rows = thumbMaxRows
		cols = max(4, rows*2*b.Dx()/b.Dy())
	}
	return cols, max(1, rows)
}

var pruneOnce sync.Once

func thumbDir() string {
	d, err := os.UserCacheDir()
	if err != nil {
		d = os.TempDir()
	}
	return filepath.Join(d, "postr", "thumbs")
}

// fetchThumb loads a still from the disk cache or the web. Instagram's URLs are
// signed and change, so old files are cleared out after two weeks.
func fetchThumb(ctx context.Context, url string) tea.Cmd {
	return func() tea.Msg {
		dir := thumbDir()
		pruneOnce.Do(func() {
			old, _ := filepath.Glob(filepath.Join(dir, "*"))
			for _, p := range old {
				if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > 14*24*time.Hour {
					os.Remove(p)
				}
			}
		})
		key := url
		if local, ok := strings.CutPrefix(url, "file://"); ok {
			st, err := os.Stat(local)
			if err != nil {
				return thumbMsg{url: url, err: err}
			}
			key += st.ModTime().String() // a re-cut video gets a new picture
		}
		sum := sha1.Sum([]byte(key))
		path := filepath.Join(dir, hex.EncodeToString(sum[:]))
		data, err := os.ReadFile(path)
		if local, ok := strings.CutPrefix(url, "file://"); ok && err != nil {
			data, err = localPicture(ctx, local)
			if err != nil {
				return thumbMsg{url: url, err: err}
			}
			if os.MkdirAll(dir, 0o700) == nil {
				os.WriteFile(path, data, 0o600)
			}
		} else if err != nil {
			data, err = download(ctx, url)
			if err != nil {
				return thumbMsg{url: url, err: err}
			}
			if os.MkdirAll(dir, 0o700) == nil {
				os.WriteFile(path, data, 0o600)
			}
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return thumbMsg{url: url, err: err}
		}
		return thumbMsg{url: url, img: shrink(img, 480)}
	}
}

func download(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("thumbnail: HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

// shrink box-averages an image down to at most w pixels wide.
func shrink(src image.Image, w int) image.Image {
	b := src.Bounds()
	if b.Dx() <= w {
		return src
	}
	h := max(1, b.Dy()*w/b.Dx())
	return sample(src, w, h)
}

// sample averages src into a w x h image.
func sample(src image.Image, w, h int) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0, y1 := b.Min.Y+y*b.Dy()/h, b.Min.Y+max((y+1)*b.Dy()/h, y*b.Dy()/h+1)
		for x := 0; x < w; x++ {
			x0, x1 := b.Min.X+x*b.Dx()/w, b.Min.X+max((x+1)*b.Dx()/w, x*b.Dx()/w+1)
			var r, g, bl, n uint32
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, _ := src.At(sx, sy).RGBA()
					r, g, bl, n = r+cr>>8, g+cg>>8, bl+cb>>8, n+1
				}
			}
			dst.Set(x, y, color.RGBA{uint8(r / n), uint8(g / n), uint8(bl / n), 255})
		}
	}
	return dst
}

// blocks draws the image with upper-half blocks: foreground is the top pixel,
// background the bottom one.
func (t *thumb) renderBlocks() string {
	if t.blocks != "" {
		return t.blocks
	}
	px := sample(t.img, t.cols, t.rows*2)
	var b strings.Builder
	for y := 0; y < t.rows; y++ {
		for x := 0; x < t.cols; x++ {
			top, bot := px.RGBAAt(x, 2*y), px.RGBAAt(x, 2*y+1)
			fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀", top.R, top.G, top.B, bot.R, bot.G, bot.B)
		}
		b.WriteString("\x1b[0m")
		if y < t.rows-1 {
			b.WriteByte('\n')
		}
	}
	t.blocks = b.String()
	return t.blocks
}

// kitty's row/column diacritics (gen/rowcolumn-diacritics.txt in kitty's repo),
// enough for thumbMaxRows and thumbCols.
var kittyDia = []rune{
	0x0305, 0x030D, 0x030E, 0x0310, 0x0312, 0x033D, 0x033E, 0x033F, 0x0346, 0x034A, 0x034B, 0x034C,
	0x0350, 0x0351, 0x0352, 0x0357, 0x035B, 0x0363, 0x0364, 0x0365, 0x0366, 0x0367, 0x0368, 0x0369,
	0x036A, 0x036B, 0x036C, 0x036D, 0x036E, 0x036F, 0x0483, 0x0484, 0x0485, 0x0486, 0x0487, 0x0592,
	0x0593, 0x0594, 0x0595, 0x0597, 0x0598, 0x0599, 0x059C, 0x059D, 0x059E, 0x059F, 0x05A0, 0x05A1,
	0x05A8, 0x05A9, 0x05AB, 0x05AC, 0x05AF, 0x05C4, 0x0610, 0x0611, 0x0612, 0x0613, 0x0614, 0x0615,
	0x0616, 0x0617, 0x0657, 0x0658,
}

// kittySend transmits the image as PNG and makes a virtual placement of
// cols x rows cells for the placeholders to show. q=2 keeps the terminal from
// answering, since replies would arrive as keypresses.
func (t *thumb) kittySend() string {
	var buf bytes.Buffer
	png.Encode(&buf, t.img)
	data := base64.StdEncoding.EncodeToString(buf.Bytes())
	var b strings.Builder
	for i := 0; i < len(data); i += 4096 {
		chunk := data[i:min(i+4096, len(data))]
		more := 0
		if i+4096 < len(data) {
			more = 1
		}
		if i == 0 {
			fmt.Fprintf(&b, "\x1b_Ga=T,U=1,f=100,q=2,i=%d,c=%d,r=%d,m=%d;%s\x1b\\", t.id, t.cols, t.rows, more, chunk)
		} else {
			fmt.Fprintf(&b, "\x1b_Gm=%d;%s\x1b\\", more, chunk)
		}
	}
	return b.String()
}

// renderKitty is the placeholder grid: U+10EEEE with the row and column as
// diacritics, coloured with the image id.
func (t *thumb) renderKitty() string {
	var b strings.Builder
	for y := 0; y < t.rows; y++ {
		fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm", t.id>>16&0xff, t.id>>8&0xff, t.id&0xff)
		for x := 0; x < t.cols; x++ {
			b.WriteRune(0x10EEEE)
			b.WriteRune(kittyDia[y])
			b.WriteRune(kittyDia[x])
		}
		b.WriteString("\x1b[39m")
		if y < t.rows-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// --- app glue ---

// thumbFor returns the drawn thumbnail for url, or a same-sized note while it loads.
func (m *app) thumbFor(url string) string {
	if url == "" || m.imgs == imgOff {
		return ""
	}
	t, ok := m.thumbs[url]
	switch {
	case !ok || (t.img == nil && t.err == nil):
		return m.st.muted.Render("loading picture...")
	case t.err != nil:
		return m.st.muted.Render("no picture")
	case m.imgs == imgKitty && t.id != 0:
		return t.renderKitty()
	}
	return t.renderBlocks()
}

// gotThumb stores a fetched image; for kitty it also sends it to the terminal.
func (m *app) gotThumb(msg thumbMsg) tea.Cmd {
	t := m.thumbs[msg.url]
	if t == nil {
		t = &thumb{}
		m.thumbs[msg.url] = t
	}
	t.img, t.err = msg.img, msg.err
	if t.img == nil {
		if t.err == nil {
			t.err = fmt.Errorf("empty image")
		}
		return nil
	}
	t.cols, t.rows = thumbBox(t.img)
	if m.imgs != imgKitty {
		return nil
	}
	m.nextImg++
	t.id = 0x100000 + m.nextImg // keeps the red byte non-zero so the colour is never "default"
	return tea.Raw(t.kittySend())
}

// wantThumbs starts fetches for the pictures the screen shows now, plus the
// next couple in the list so scrolling doesn't wait.
func (m *app) wantThumbs() tea.Cmd {
	if m.imgs == imgOff {
		return nil
	}
	var urls []string
	switch {
	case m.scr == scrDetail:
		urls = append(urls, m.det.thumb)
	case m.scr == scrDay:
		urls = m.dayThumbs()
	case m.scr == scrReview:
		urls = m.reviewThumbs()
	case m.scr != scrMain:
	case m.tab == tabYT:
		items := m.vlist.VisibleItems()
		for i := m.vlist.Index(); i < min(len(items), m.vlist.Index()+3); i++ {
			if it, ok := items[i].(videoItem); ok {
				urls = append(urls, it.v.Thumbnail)
			}
		}
	case m.tab == tabIG:
		if a, ok := m.curAcct("instagram"); ok {
			qd := m.queuedFor("instagram", a.name)
			media := m.igMedia[a.name]
			for i := m.sel[tabIG]; i < min(len(qd)+len(media), m.sel[tabIG]+3); i++ {
				if i < len(qd) {
					urls = append(urls, jobThumb(qd[i]))
				} else {
					urls = append(urls, media[i-len(qd)].Preview())
				}
			}
		}
	case m.tab == tabQueue:
		rows := m.queueRows()
		for i := m.sel[tabQueue]; i < min(len(rows), m.sel[tabQueue]+3); i++ {
			urls = append(urls, qThumb(rows[i]))
		}
	}
	var cmds []tea.Cmd
	for _, u := range urls {
		if u == "" {
			continue
		}
		if _, ok := m.thumbs[u]; ok {
			continue
		}
		m.thumbs[u] = &thumb{} // loading
		cmds = append(cmds, fetchThumb(m.ctx, u))
	}
	return tea.Batch(cmds...)
}

// previewW is the width kept for the picture beside a list, 0 when there's no room.
func (m *app) previewW(mw int) int {
	if m.imgs == imgOff || mw < 90 {
		return 0
	}
	return thumbCols + 3
}

// withPreview puts a picture to the right of a list.
func (m *app) withPreview(list, pic string, mw int) string {
	if m.previewW(mw) == 0 || pic == "" {
		return list
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, list, "  ", pic)
}

// localPicture reads a picture from disk, or for a video grabs a frame with
// ffmpeg. ffmpeg is optional: without it queued videos just have no picture.
func localPicture(ctx context.Context, path string) ([]byte, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png", ".gif":
		return os.ReadFile(path)
	}
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, fmt.Errorf("no ffmpeg for video pictures")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// a second in skips black first frames and title fades
	out, err := exec.CommandContext(ctx, ff, "-v", "error", "-ss", "1", "-i", path,
		"-frames:v", "1", "-vf", "scale=480:-2", "-f", "image2", "-c:v", "png", "pipe:1").Output()
	if err != nil || len(out) == 0 {
		return nil, fmt.Errorf("ffmpeg: no frame from %s", filepath.Base(path))
	}
	return out, nil
}

// jobThumb is the picture key for a queued post's media.
func jobThumb(j *queue.Job) string {
	s := j.Spec
	var media string
	switch {
	case s.Instagram != nil && len(s.Instagram.Carousel) > 0:
		media = s.Instagram.Carousel[0]
	case s.Instagram != nil:
		media = s.Instagram.Media
	case s.LinkedIn != nil:
		media = or(s.LinkedIn.Media, s.Media)
	case s.YouTube != nil:
		media = or(s.YouTube.Media, s.Media)
	}
	if media == post.NoMedia {
		return ""
	}
	if media == "" || strings.Contains(media, "://") {
		return media
	}
	if abs, err := filepath.Abs(expandHome(media)); err == nil {
		return "file://" + abs
	}
	return ""
}
