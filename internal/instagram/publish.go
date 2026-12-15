package instagram

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nkapila6/postr/internal/oauth"
	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/tunnel"

	"github.com/nkapila6/postr/internal/progress"
)

// Publisher routes queued posts to the account named in instagram.account.
type Publisher struct {
	mu      sync.Mutex
	clients map[string]*Client
}

func (p *Publisher) Publish(ctx context.Context, s *post.Spec, vars map[string]string) (post.Result, error) {
	name, err := Resolve(s.Instagram.Account)
	if err != nil {
		return post.Result{}, err
	}
	p.mu.Lock()
	c, ok := p.clients[name]
	if !ok {
		if c, err = Open(name); err != nil {
			p.mu.Unlock()
			return post.Result{}, err
		}
		if p.clients == nil {
			p.clients = map[string]*Client{}
		}
		p.clients[name] = c
	}
	p.mu.Unlock()
	return c.Publish(ctx, s, vars)
}

// Publish posts a Reel, photo or carousel and returns its permalink.
func (c *Client) Publish(ctx context.Context, s *post.Spec, vars map[string]string) (post.Result, error) {
	g := s.Instagram
	caption, err := post.Expand(g.Caption, vars)
	if err != nil {
		return post.Result{}, err
	}
	params := url.Values{}
	if caption != "" {
		params.Set("caption", caption)
	}
	if len(g.Collaborators) > 0 {
		params.Set("collaborators", jsonList(g.Collaborators))
	}

	var container string
	switch {
	case len(g.Carousel) > 0:
		container, err = c.carousel(ctx, g.Carousel, params)
	case post.MediaKind(g.Media) == "video":
		params.Set("share_to_feed", strconv.FormatBool(!g.HideFromFeed))
		if g.ThumbOffset > 0 {
			params.Set("thumb_offset", strconv.Itoa(g.ThumbOffset))
		}
		container, err = c.reel(ctx, g.Media, g.Cover, params)
	default:
		if g.AltText != "" {
			params.Set("alt_text", g.AltText)
		}
		container, err = c.image(ctx, g.Media, params)
	}
	if err != nil {
		return post.Result{}, err
	}

	var pub struct {
		ID string `json:"id"`
	}
	if err := c.do(ctx, http.MethodPost, "/"+c.userID()+"/media_publish", url.Values{"creation_id": {container}}, &pub); err != nil {
		// a dropped connection here may come after Meta published it
		var ne net.Error
		if errors.As(err, &ne) {
			return post.Result{}, fmt.Errorf("instagram: %w: %w", post.ErrMaybePosted, err)
		}
		return post.Result{}, err
	}
	res := post.Result{ID: pub.ID, URL: "https://www.instagram.com/"}
	var m struct {
		Permalink string `json:"permalink"`
	}
	// the media exists now; a failed lookup is only cosmetic
	if err := c.do(ctx, http.MethodGet, "/"+pub.ID, url.Values{"fields": {"permalink"}}, &m); err == nil && m.Permalink != "" {
		res.URL = m.Permalink
	} else {
		res.Warnings = append(res.Warnings, "posted, but couldn't read the permalink")
	}
	if fc := strings.TrimSpace(g.FirstComment); fc != "" {
		// a failure here can't fail the job: retrying would post the reel twice
		if err := c.do(ctx, http.MethodPost, "/"+pub.ID+"/comments", url.Values{"message": {fc}}, nil); err != nil {
			res.Warnings = append(res.Warnings, "posted, but the first comment failed: "+err.Error())
		}
	}
	return res, nil
}

func jsonList(xs []string) string {
	q := make([]string, len(xs))
	for i, x := range xs {
		q[i] = strconv.Quote(strings.TrimPrefix(strings.TrimSpace(x), "@"))
	}
	return "[" + strings.Join(q, ",") + "]"
}

// reel tries a direct upload first and falls back to a temporary public URL.
func (c *Client) reel(ctx context.Context, path, cover string, params url.Values) (string, error) {
	if cover == "" && os.Getenv("POSTR_IG_NO_DIRECT") == "" {
		id, err := c.directUpload(ctx, path, params)
		if err == nil {
			return id, c.wait(ctx, id)
		}
		if errors.Is(err, oauth.ErrReauth) || ctx.Err() != nil {
			return "", err // a dead login won't work over a tunnel either
		}
		log.Printf("instagram: direct upload not available (%v), using a temporary link", err)
	}
	files := []string{path}
	if cover != "" {
		jpg, cleanup, err := ensureJPEG(cover)
		if err != nil {
			return "", err
		}
		defer cleanup()
		cover = jpg
		files = append(files, cover)
	}
	t, err := tunnel.Open(ctx, files...)
	if err != nil {
		return "", err
	}
	// Meta downloads while the container processes, so the tunnel stays up until it's done
	defer t.Close()
	p := cloneValues(params)
	p.Set("media_type", "REELS")
	p.Set("video_url", t.URLs[path])
	if cover != "" {
		p.Set("cover_url", t.URLs[cover])
	}
	id, err := c.create(ctx, p)
	if err != nil {
		return "", err
	}
	if err := c.wait(ctx, id); err != nil {
		if t.Fetches() == 0 {
			err = fmt.Errorf("%w (Instagram never fetched the file)", err)
		}
		return "", err
	}
	return id, nil
}

// directUpload is Meta's rupload flow. The docs list it for Facebook Login apps;
// we try it on Instagram Login too and fall back if it's refused.
func (c *Client) directUpload(ctx context.Context, path string, params url.Values) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	p := cloneValues(params)
	p.Set("media_type", "REELS")
	p.Set("upload_type", "resumable")
	var sess struct {
		ID  string `json:"id"`
		URI string `json:"uri"`
	}
	if err := c.do(ctx, http.MethodPost, "/"+c.userID()+"/media", p, &sess); err != nil {
		return "", err
	}
	if sess.URI == "" {
		return "", errors.New("no upload uri returned")
	}
	tok, err := c.token(ctx)
	if err != nil {
		return "", err
	}
	progress.Start("Instagram: "+filepath.Base(path), st.Size())
	defer progress.Finish()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sess.URI, &progress.Reader{R: f})
	if err != nil {
		return "", err
	}
	req.ContentLength = st.Size()
	req.Header.Set("Authorization", "OAuth "+tok)
	req.Header.Set("offset", "0")
	req.Header.Set("file_size", strconv.FormatInt(st.Size(), 10))
	log.Printf("instagram: uploading %s (%d MB)", filepath.Base(path), st.Size()>>20)
	resp, err := (&http.Client{}).Do(req) // no timeout: big files on slow links
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", readError(resp)
	}
	return sess.ID, nil
}

func (c *Client) image(ctx context.Context, path string, params url.Values) (string, error) {
	jpg, cleanup, err := ensureJPEG(path)
	if err != nil {
		return "", err
	}
	defer cleanup()
	t, err := tunnel.Open(ctx, jpg)
	if err != nil {
		return "", err
	}
	defer t.Close()
	p := cloneValues(params)
	p.Set("image_url", t.URLs[jpg])
	id, err := c.create(ctx, p)
	if err != nil {
		return "", err
	}
	return id, c.wait(ctx, id)
}

func (c *Client) carousel(ctx context.Context, items []string, params url.Values) (string, error) {
	files := make([]string, len(items))
	for i, it := range items {
		files[i] = it
		if post.MediaKind(it) == "image" {
			jpg, cleanup, err := ensureJPEG(it)
			if err != nil {
				return "", err
			}
			defer cleanup()
			files[i] = jpg
		}
	}
	t, err := tunnel.Open(ctx, files...)
	if err != nil {
		return "", err
	}
	defer t.Close()
	var children []string
	for _, f := range files {
		p := url.Values{"is_carousel_item": {"true"}}
		if post.MediaKind(f) == "video" {
			p.Set("media_type", "VIDEO")
			p.Set("video_url", t.URLs[f])
		} else {
			p.Set("image_url", t.URLs[f])
		}
		id, err := c.create(ctx, p)
		if err != nil {
			return "", fmt.Errorf("carousel item %s: %w", filepath.Base(f), err)
		}
		children = append(children, id)
	}
	for _, id := range children {
		if err := c.wait(ctx, id); err != nil {
			return "", err
		}
	}
	p := cloneValues(params)
	p.Set("media_type", "CAROUSEL")
	p.Set("children", strings.Join(children, ","))
	id, err := c.create(ctx, p)
	if err != nil {
		return "", err
	}
	return id, c.wait(ctx, id)
}

func (c *Client) create(ctx context.Context, p url.Values) (string, error) {
	var r struct {
		ID string `json:"id"`
	}
	if err := c.do(ctx, http.MethodPost, "/"+c.userID()+"/media", p, &r); err != nil {
		return "", err
	}
	return r.ID, nil
}

// wait polls a container until it's ready to publish. Publishing earlier fails (error 2207027).
func (c *Client) wait(ctx context.Context, id string) error {
	deadline := time.Now().Add(15 * time.Minute)
	for {
		var st struct {
			Code   string `json:"status_code"`
			Status string `json:"status"`
		}
		if err := c.do(ctx, http.MethodGet, "/"+id, url.Values{"fields": {"status_code,status"}}, &st); err != nil {
			return err
		}
		switch st.Code {
		case "FINISHED", "PUBLISHED":
			return nil
		case "ERROR", "EXPIRED":
			return fmt.Errorf("instagram: container %s %s: %s", id, st.Code, st.Status)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("instagram: container %s still %s after 15m", id, st.Code)
		}
		select {
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	for k, vs := range v {
		out[k] = append([]string(nil), vs...)
	}
	return out
}

// ensureJPEG converts PNGs (Instagram takes JPEG only) with sips on macOS or ffmpeg elsewhere.
func ensureJPEG(path string) (string, func(), error) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".jpg" || ext == ".jpeg" {
		return path, func() {}, nil
	}
	dir, err := os.MkdirTemp("", "postr-jpg-")
	if err != nil {
		return "", nil, err
	}
	out := filepath.Join(dir, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))+".jpg")
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("sips", "-s", "format", "jpeg", "-s", "formatOptions", "92", path, "--out", out)
	} else {
		cmd = exec.Command("ffmpeg", "-y", "-loglevel", "error", "-i", path, "-q:v", "2", out)
	}
	if b, err := cmd.CombinedOutput(); err != nil {
		os.RemoveAll(dir)
		return "", nil, fmt.Errorf("converting %s to JPEG: %v %s", filepath.Base(path), err, b)
	}
	return out, func() { os.RemoveAll(dir) }, nil
}
