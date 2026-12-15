package linkedin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/oauth"
	"github.com/nkapila6/postr/internal/post"

	"github.com/nkapila6/postr/internal/progress"
)

// Publisher picks the right login per post. With "account" set, that saved login
// decides everything, author included. Otherwise "me" uses the personal app and
// "org:<id>" prefers the Community Management app and falls back to personal.
type Publisher struct {
	Open func(profile string) (*Client, error)
}

func (p *Publisher) Publish(ctx context.Context, s *post.Spec, vars map[string]string) (post.Result, error) {
	l := s.LinkedIn
	text, err := post.Expand(l.Text, vars)
	if err != nil {
		return post.Result{}, err
	}
	if !l.Raw {
		text = Escape(text)
	}

	c, author, err := p.client(l.Account, l.As)
	if err != nil {
		return post.Result{}, err
	}

	body := map[string]any{
		"author":     author,
		"commentary": text,
		"visibility": l.Visibility,
		"distribution": map[string]any{
			"feedDistribution":               "MAIN_FEED",
			"targetEntities":                 []any{},
			"thirdPartyDistributionChannels": []any{},
		},
		"lifecycleState":            "PUBLISHED",
		"isReshareDisabledByAuthor": false,
	}
	if l.Media != "" {
		mediaURN, err := c.UploadMedia(ctx, author, l.Media)
		if err != nil {
			return post.Result{}, err
		}
		media := map[string]any{"id": mediaURN}
		if l.MediaTitle != "" {
			media["title"] = l.MediaTitle
		}
		body["content"] = map[string]any{"media": media}
	}

	h, err := c.call(ctx, http.MethodPost, "/posts", "", body, nil)
	if err != nil {
		// a dropped connection here may come after LinkedIn created it
		var ne net.Error
		if errors.As(err, &ne) {
			return post.Result{}, fmt.Errorf("linkedin: %w: %w", post.ErrMaybePosted, err)
		}
		return post.Result{}, err
	}
	id := h.Get("X-Restli-Id")
	if id == "" {
		return post.Result{}, errors.New("linkedin: post created but no id returned")
	}
	return post.Result{ID: id, URL: "https://www.linkedin.com/feed/update/" + id + "/"}, nil
}

func (p *Publisher) client(account, as string) (*Client, string, error) {
	if account != "" || as == "" {
		name, err := Resolve(account)
		if err != nil {
			return nil, "", err
		}
		c, err := p.Open(ProfileName(name))
		if err != nil {
			return nil, "", fmt.Errorf("linkedin account %q: %w", name, err)
		}
		if c.src.Subject() == "" {
			return nil, "", fmt.Errorf("%w: account %q has no author stored, log it in again", oauth.ErrReauth, name)
		}
		return c, c.src.Subject(), nil
	}
	if as == "me" {
		c, err := p.Open("linkedin")
		if err != nil {
			return nil, "", err
		}
		if c.src.Subject() == "" {
			return nil, "", fmt.Errorf("%w: no member id stored, run postr auth linkedin", oauth.ErrReauth)
		}
		return c, c.src.Subject(), nil
	}
	org, _ := strings.CutPrefix(as, "org:")
	c, err := p.Open("linkedin-org")
	if errors.Is(err, oauth.ErrReauth) {
		// one approved app can do both, so the personal login may already have org scopes
		c, err = p.Open("linkedin")
	}
	if err != nil {
		return nil, "", err
	}
	return c, "urn:li:organization:" + org, nil
}

// Delete removes a post by URN.
func (c *Client) Delete(ctx context.Context, postURN string) error {
	_, err := c.call(ctx, http.MethodDelete, "/posts/"+urn(postURN), "DELETE", nil, nil)
	return err
}

var (
	// URLs pass through untouched; mentions keep their syntax so they become tags.
	keepRe = regexp.MustCompile(`https?://\S+|@\[([^\]\n]+)\]\((urn:li:(?:person|organization):[A-Za-z0-9_-]+)\)`)
	// LinkedIn's "little" text format reserves these. '#' is left alone so hashtags still work.
	reserved = strings.NewReplacer(
		`\`, `\\`, `|`, `\|`, `{`, `\{`, `}`, `\}`, `@`, `\@`,
		`[`, `\[`, `]`, `\]`, `(`, `\(`, `)`, `\)`, `<`, `\<`, `>`, `\>`,
		`*`, `\*`, `_`, `\_`, `~`, `\~`,
	)
)

// Escape makes plain text safe for the commentary field. URLs are left alone,
// and @[Name](urn:li:person:ID) or @[Name](urn:li:organization:ID) stay mentions.
func Escape(s string) string {
	var b strings.Builder
	last := 0
	for _, m := range keepRe.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(reserved.Replace(s[last:m[0]]))
		if m[2] >= 0 {
			// the name is plain text inside the mention, so it still needs escaping
			b.WriteString("@[" + reserved.Replace(s[m[2]:m[3]]) + "](" + s[m[4]:m[5]] + ")")
		} else {
			b.WriteString(s[m[0]:m[1]])
		}
		last = m[1]
	}
	b.WriteString(reserved.Replace(s[last:]))
	return b.String()
}

// UploadMedia uploads an image or video owned by owner and waits until LinkedIn
// has processed it, since posting a still-processing asset fails.
func (c *Client) UploadMedia(ctx context.Context, owner, path string) (string, error) {
	switch post.MediaKind(path) {
	case "image":
		return c.uploadImage(ctx, owner, path)
	case "video":
		return c.uploadVideo(ctx, owner, path)
	}
	return "", fmt.Errorf("linkedin: unsupported media %s", path)
}

func (c *Client) uploadImage(ctx context.Context, owner, path string) (string, error) {
	var init struct {
		Value struct {
			UploadURL string `json:"uploadUrl"`
			Image     string `json:"image"`
		} `json:"value"`
	}
	req := map[string]any{"initializeUploadRequest": map[string]any{"owner": owner}}
	if _, err := c.call(ctx, http.MethodPost, "/images?action=initializeUpload", "", req, &init); err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	log.Printf("linkedin: uploading image %s", filepath.Base(path))
	// image upload URLs expect the bearer token, unlike video part URLs
	if _, err := c.put(ctx, c.api, init.Value.UploadURL, f, -1); err != nil {
		return "", err
	}
	err = c.waitReady(ctx, "/images/"+urn(init.Value.Image))
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusForbidden {
		// personal (w_member_social only) tokens can't read /images on the versioned API,
		// so we can't ask; images process in seconds, give it a moment instead
		log.Printf("linkedin: can't check image status with this login, waiting 8s")
		return init.Value.Image, sleep(ctx, 8*time.Second)
	}
	return init.Value.Image, err
}

func (c *Client) uploadVideo(ctx context.Context, owner, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}

	var init struct {
		Value struct {
			Video        string `json:"video"`
			UploadToken  string `json:"uploadToken"`
			Instructions []struct {
				UploadURL string `json:"uploadUrl"`
				FirstByte int64  `json:"firstByte"`
				LastByte  int64  `json:"lastByte"`
			} `json:"uploadInstructions"`
		} `json:"value"`
	}
	req := map[string]any{"initializeUploadRequest": map[string]any{
		"owner":           owner,
		"fileSizeBytes":   st.Size(),
		"uploadCaptions":  false,
		"uploadThumbnail": false,
	}}
	if _, err := c.call(ctx, http.MethodPost, "/videos?action=initializeUpload", "", req, &init); err != nil {
		return "", err
	}

	// LinkedIn decides the part boundaries (~4 MB each); we just follow them
	parts := init.Value.Instructions
	etags := make([]string, len(parts))
	progress.Start("LinkedIn: "+filepath.Base(path), st.Size())
	defer progress.Finish()
	for i, p := range parts {
		n := p.LastByte - p.FirstByte + 1
		var etag string
		for attempt := 1; ; attempt++ {
			etag, err = c.put(ctx, c.raw, p.UploadURL, &progress.Reader{R: io.NewSectionReader(f, p.FirstByte, n), Base: p.FirstByte}, n)
			if err == nil || attempt == 3 || ctx.Err() != nil {
				break
			}
			log.Printf("linkedin: part %d failed (%v), retrying", i+1, err)
			time.Sleep(time.Duration(attempt) * 2 * time.Second)
		}
		if err != nil {
			return "", fmt.Errorf("linkedin: part %d/%d: %w", i+1, len(parts), err)
		}
		etags[i] = etag
		log.Printf("linkedin: uploaded part %d/%d of %s", i+1, len(parts), filepath.Base(path))
	}

	fin := map[string]any{"finalizeUploadRequest": map[string]any{
		"video":           init.Value.Video,
		"uploadToken":     init.Value.UploadToken,
		"uploadedPartIds": etags, // order must match uploadInstructions
	}}
	if _, err := c.call(ctx, http.MethodPost, "/videos?action=finalizeUpload", "", fin, nil); err != nil {
		return "", err
	}
	return init.Value.Video, c.waitReady(ctx, "/videos/"+urn(init.Value.Video))
}

// put uploads body to a LinkedIn upload URL and returns the ETag. size -1 means unknown.
func (c *Client) put(ctx context.Context, hc *http.Client, u string, body io.Reader, size int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, body)
	if err != nil {
		return "", err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", readError(resp)
	}
	return resp.Header.Get("ETag"), nil
}

func (c *Client) waitReady(ctx context.Context, path string) error {
	deadline := time.Now().Add(20 * time.Minute)
	for {
		var st struct {
			Status string `json:"status"`
			Reason string `json:"processingFailureReason"`
		}
		if _, err := c.call(ctx, http.MethodGet, path, "", nil, &st); err != nil {
			return err
		}
		switch st.Status {
		case "AVAILABLE":
			return nil
		case "PROCESSING_FAILED":
			return fmt.Errorf("linkedin: media processing failed: %s", st.Reason)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("linkedin: media still %s after 20m", st.Status)
		}
		select {
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Exists reports whether a post is still up.
func (c *Client) Exists(ctx context.Context, postURN string) (bool, error) {
	_, err := c.call(ctx, http.MethodGet, "/posts/"+urn(postURN), "", nil, nil)
	var ae *APIError
	if errors.As(err, &ae) && (ae.Status == 404 || ae.Status == 410) {
		return false, nil
	}
	return err == nil, err
}
