package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/post"
)

// Publish uploads the spec's video and applies thumbnail/playlist.
// It satisfies the engine's Publisher interface.
func (c *Client) Publish(ctx context.Context, s *post.Spec, vars map[string]string) (post.Result, error) {
	y := s.YouTube
	title, err := post.Expand(y.Title, vars)
	if err != nil {
		return post.Result{}, err
	}
	desc, err := post.Expand(y.Description, vars)
	if err != nil {
		return post.Result{}, err
	}

	status := map[string]any{
		"privacyStatus":           y.Privacy,
		"selfDeclaredMadeForKids": y.Kids,
	}
	// YouTube schedules natively: upload private now, it flips to public at publishAt.
	// That's why we upload early instead of waiting for the slot.
	if s.At != nil && time.Until(*s.At) > time.Minute && y.Privacy == "public" {
		status["privacyStatus"] = "private"
		status["publishAt"] = s.At.UTC().Format(time.RFC3339)
	}
	meta := map[string]any{
		"snippet": map[string]any{
			"title":       title,
			"description": desc,
			"tags":        y.Tags,
			"categoryId":  y.Category,
		},
		"status": status,
	}

	log.Printf("youtube: uploading %s", filepath.Base(y.Media))
	id, err := c.Upload(ctx, y.Media, meta)
	if err != nil {
		return post.Result{}, err
	}
	res := post.Result{ID: id, URL: "https://youtu.be/" + id}

	// The video exists now. Anything after this is a warning, never an error,
	// or a retry would upload a second copy.
	if y.Thumbnail != "" {
		if err := c.SetThumbnail(ctx, id, y.Thumbnail); err != nil {
			res.Warnings = append(res.Warnings, "thumbnail: "+err.Error())
		}
	}
	if y.Playlist != "" {
		if err := c.AddToPlaylist(ctx, y.Playlist, id); err != nil {
			res.Warnings = append(res.Warnings, "playlist: "+err.Error())
		}
	}
	if y.Captions != "" {
		if err := c.AddCaptions(ctx, id, y.Captions, "en", ""); err != nil {
			res.Warnings = append(res.Warnings, "captions: "+err.Error())
		}
	}
	return res, nil
}

type Video struct {
	ID          string
	Title       string
	Description string
	Tags        []string
	Privacy     string
	Published   string
	PublishAt   string // set while a private video waits for its scheduled release
	Duration    string // ISO 8601, e.g. PT45S
	Seconds     int
	Views       int64
	Likes       int64
	Comments    int64
	Thumbnail   string // URL of a 320x180 (or the closest) still
}

// Scheduled reports whether YouTube will flip this video public later.
func (v Video) Scheduled() bool { return v.Privacy == "private" && v.PublishAt != "" }

// Short is a guess from duration alone: the API doesn't say whether YouTube counts it as a Short.
func (v Video) Short() bool { return v.Seconds > 0 && v.Seconds <= 180 }

// URL opens a Short in the Shorts player: youtu.be links to Shorts can show
// "video unavailable". A /shorts/ link to a normal video redirects to
// /watch, so guessing Short wrong is harmless.
func (v Video) URL() string {
	if v.Short() {
		return "https://www.youtube.com/shorts/" + v.ID
	}
	return "https://youtu.be/" + v.ID
}

// List returns the channel's most recent uploads.
func (c *Client) List(ctx context.Context, n int) ([]Video, error) {
	// uploads live in a hidden playlist; search.list would cost 100 quota units instead of 1
	var ch struct {
		Items []struct {
			ContentDetails struct {
				RelatedPlaylists struct {
					Uploads string `json:"uploads"`
				} `json:"relatedPlaylists"`
			} `json:"contentDetails"`
		} `json:"items"`
	}
	if err := c.call(ctx, http.MethodGet, apiBase+"/channels?part=contentDetails&mine=true", nil, &ch); err != nil {
		return nil, err
	}
	if len(ch.Items) == 0 {
		return nil, errors.New("this account has no YouTube channel")
	}
	uploads := ch.Items[0].ContentDetails.RelatedPlaylists.Uploads

	var out []Video
	page := ""
	for len(out) < n {
		q := url.Values{
			"part":       {"snippet,status"},
			"playlistId": {uploads},
			"maxResults": {fmt.Sprint(min(n-len(out), 50))},
		}
		if page != "" {
			q.Set("pageToken", page)
		}
		var pl struct {
			NextPageToken string `json:"nextPageToken"`
			Items         []struct {
				Snippet struct {
					Title       string `json:"title"`
					PublishedAt string `json:"publishedAt"`
					ResourceID  struct {
						VideoID string `json:"videoId"`
					} `json:"resourceId"`
				} `json:"snippet"`
				Status struct {
					PrivacyStatus string `json:"privacyStatus"`
				} `json:"status"`
			} `json:"items"`
		}
		if err := c.call(ctx, http.MethodGet, apiBase+"/playlistItems?"+q.Encode(), nil, &pl); err != nil {
			return nil, err
		}
		var ids []string
		for _, it := range pl.Items {
			ids = append(ids, it.Snippet.ResourceID.VideoID)
		}
		vids, err := c.Videos(ctx, ids)
		if err != nil {
			return nil, err
		}
		out = append(out, vids...)
		if pl.NextPageToken == "" {
			break
		}
		page = pl.NextPageToken
	}
	return out, nil
}

// Videos fetches full details for up to 50 ids in one call (1 quota unit).
func (c *Client) Videos(ctx context.Context, ids []string) ([]Video, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var r struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title       string   `json:"title"`
				Description string   `json:"description"`
				Tags        []string `json:"tags"`
				PublishedAt string   `json:"publishedAt"`
				Thumbnails  map[string]struct {
					URL string `json:"url"`
				} `json:"thumbnails"`
			} `json:"snippet"`
			Status struct {
				PrivacyStatus string `json:"privacyStatus"`
				PublishAt     string `json:"publishAt"`
			} `json:"status"`
			ContentDetails struct {
				Duration string `json:"duration"`
			} `json:"contentDetails"`
			Statistics struct {
				Views    string `json:"viewCount"`
				Likes    string `json:"likeCount"`
				Comments string `json:"commentCount"`
			} `json:"statistics"`
		} `json:"items"`
	}
	q := url.Values{"part": {"snippet,status,contentDetails,statistics"}, "id": {strings.Join(ids, ",")}}
	if err := c.call(ctx, http.MethodGet, apiBase+"/videos?"+q.Encode(), nil, &r); err != nil {
		return nil, err
	}
	byID := map[string]Video{}
	for _, it := range r.Items {
		byID[it.ID] = Video{
			ID: it.ID, Title: it.Snippet.Title, Description: it.Snippet.Description, Tags: it.Snippet.Tags,
			Privacy: it.Status.PrivacyStatus, PublishAt: it.Status.PublishAt, Published: it.Snippet.PublishedAt,
			Duration: it.ContentDetails.Duration, Seconds: isoSeconds(it.ContentDetails.Duration),
			Views: atoi(it.Statistics.Views), Likes: atoi(it.Statistics.Likes), Comments: atoi(it.Statistics.Comments),
		}
		for _, size := range []string{"medium", "high", "default"} {
			if t, ok := it.Snippet.Thumbnails[size]; ok && t.URL != "" {
				v := byID[it.ID]
				v.Thumbnail = t.URL
				byID[it.ID] = v
				break
			}
		}
	}
	// keep the caller's order (newest first for uploads)
	var out []Video
	for _, id := range ids {
		if v, ok := byID[id]; ok {
			out = append(out, v)
		}
	}
	return out, nil
}

func (c *Client) Video(ctx context.Context, id string) (Video, error) {
	v, err := c.Videos(ctx, []string{id})
	if err != nil {
		return Video{}, err
	}
	if len(v) == 0 {
		return Video{}, fmt.Errorf("video %s not found on this channel", id)
	}
	return v[0], nil
}

var isoPart = regexp.MustCompile(`(\d+)([HMS])`)

// isoSeconds turns PT1M5S into 65.
func isoSeconds(d string) int {
	n := 0
	for _, m := range isoPart.FindAllStringSubmatch(d, -1) {
		v, _ := strconv.Atoi(m[1])
		n += v * map[string]int{"H": 3600, "M": 60, "S": 1}[m[2]]
	}
	return n
}

func atoi(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// AddCaptions uploads a subtitle file as a caption track (400 quota units).
func (c *Client) AddCaptions(ctx context.Context, videoID, path, lang, name string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	meta, _ := json.Marshal(map[string]any{"snippet": map[string]any{
		"videoId": videoID, "language": lang, "name": name, "isDraft": false,
	}})
	// captions.insert wants multipart/related: the JSON resource, then the file
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	h := textproto.MIMEHeader{"Content-Type": {"application/json; charset=UTF-8"}}
	pw, _ := mw.CreatePart(h)
	pw.Write(meta)
	pw, _ = mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/octet-stream"}})
	pw.Write(data)
	mw.Close()
	u := uploadBase + "/captions?uploadType=multipart&part=snippet"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "multipart/related; boundary="+mw.Boundary())
	resp, err := c.upload.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return readError(resp)
	}
	return nil
}

type Comment struct {
	ID, Author, Text, Published string
	Likes, Replies              int64
}

// Comments returns the newest top-level comments on a video.
func (c *Client) Comments(ctx context.Context, videoID string, n int) ([]Comment, error) {
	q := url.Values{"part": {"snippet"}, "videoId": {videoID}, "maxResults": {fmt.Sprint(min(n, 100))},
		"order": {"time"}, "textFormat": {"plainText"}}
	var r struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Replies int64 `json:"totalReplyCount"`
				Top     struct {
					Snippet struct {
						Author    string `json:"authorDisplayName"`
						Text      string `json:"textDisplay"`
						Likes     int64  `json:"likeCount"`
						Published string `json:"publishedAt"`
					} `json:"snippet"`
				} `json:"topLevelComment"`
			} `json:"snippet"`
		} `json:"items"`
	}
	if err := c.call(ctx, http.MethodGet, apiBase+"/commentThreads?"+q.Encode(), nil, &r); err != nil {
		return nil, err
	}
	var out []Comment
	for _, it := range r.Items {
		s := it.Snippet.Top.Snippet
		out = append(out, Comment{ID: it.ID, Author: s.Author, Text: s.Text, Published: s.Published,
			Likes: s.Likes, Replies: it.Snippet.Replies})
	}
	return out, nil
}

// Reply answers a top-level comment (the thread id from Comments).
func (c *Client) Reply(ctx context.Context, parentID, text string) error {
	body := map[string]any{"snippet": map[string]any{"parentId": parentID, "textOriginal": text}}
	return c.call(ctx, http.MethodPost, apiBase+"/comments?part=snippet", body, nil)
}

// Update edits a video. videos.update replaces whole parts, so we fetch the current
// resource, let edit change it, and send everything back. Sending only the changed
// fields would wipe the rest (tags, description, ...).
func (c *Client) Update(ctx context.Context, id string, edit func(snippet, status map[string]any)) error {
	var got struct {
		Items []struct {
			Snippet map[string]any `json:"snippet"`
			Status  map[string]any `json:"status"`
		} `json:"items"`
	}
	if err := c.call(ctx, http.MethodGet, apiBase+"/videos?part=snippet,status&id="+url.QueryEscape(id), nil, &got); err != nil {
		return err
	}
	if len(got.Items) == 0 {
		return fmt.Errorf("video %s not found", id)
	}
	v := got.Items[0]
	edit(v.Snippet, v.Status)
	body := map[string]any{"id": id, "snippet": v.Snippet, "status": v.Status}
	return c.call(ctx, http.MethodPut, apiBase+"/videos?part=snippet,status", body, nil)
}

func (c *Client) Delete(ctx context.Context, id string) error {
	return c.call(ctx, http.MethodDelete, apiBase+"/videos?id="+url.QueryEscape(id), nil, nil)
}

// SetThumbnail needs a verified channel (phone verification) or YouTube rejects it.
func (c *Client) SetThumbnail(ctx context.Context, id, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	ctype := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	u := uploadBase + "/thumbnails/set?uploadType=media&videoId=" + url.QueryEscape(id)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, f)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", ctype)
	resp, err := c.upload.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return readError(resp)
	}
	return nil
}

type Playlist struct {
	ID      string
	Title   string
	Privacy string
}

func (c *Client) Playlists(ctx context.Context) ([]Playlist, error) {
	var out []Playlist
	page := ""
	for {
		u := apiBase + "/playlists?part=snippet,status&mine=true&maxResults=50"
		if page != "" {
			u += "&pageToken=" + url.QueryEscape(page)
		}
		var resp struct {
			NextPageToken string `json:"nextPageToken"`
			Items         []struct {
				ID      string `json:"id"`
				Snippet struct {
					Title string `json:"title"`
				} `json:"snippet"`
				Status struct {
					PrivacyStatus string `json:"privacyStatus"`
				} `json:"status"`
			} `json:"items"`
		}
		if err := c.call(ctx, http.MethodGet, u, nil, &resp); err != nil {
			return nil, err
		}
		for _, it := range resp.Items {
			out = append(out, Playlist{it.ID, it.Snippet.Title, it.Status.PrivacyStatus})
		}
		if resp.NextPageToken == "" {
			return out, nil
		}
		page = resp.NextPageToken
	}
}

func (c *Client) CreatePlaylist(ctx context.Context, title, privacy string) (string, error) {
	body := map[string]any{
		"snippet": map[string]any{"title": title},
		"status":  map[string]any{"privacyStatus": privacy},
	}
	var out struct {
		ID string `json:"id"`
	}
	err := c.call(ctx, http.MethodPost, apiBase+"/playlists?part=snippet,status", body, &out)
	return out.ID, err
}

func (c *Client) AddToPlaylist(ctx context.Context, playlistID, videoID string) error {
	body := map[string]any{
		"snippet": map[string]any{
			"playlistId": playlistID,
			"resourceId": map[string]any{"kind": "youtube#video", "videoId": videoID},
		},
	}
	return c.call(ctx, http.MethodPost, apiBase+"/playlistItems?part=snippet", body, nil)
}

// ChannelComment is a top-level comment anywhere on a channel.
type ChannelComment struct {
	Comment
	VideoID string
}

// ChannelComments returns the newest top-level comments across all of a
// channel's videos in one call.
func (c *Client) ChannelComments(ctx context.Context, channelID string, n int) ([]ChannelComment, error) {
	q := url.Values{"part": {"snippet"}, "allThreadsRelatedToChannelId": {channelID}, "maxResults": {fmt.Sprint(min(n, 100))},
		"order": {"time"}, "textFormat": {"plainText"}}
	var r struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				VideoID string `json:"videoId"`
				Replies int64  `json:"totalReplyCount"`
				Top     struct {
					Snippet struct {
						Author    string `json:"authorDisplayName"`
						Text      string `json:"textDisplay"`
						Likes     int64  `json:"likeCount"`
						Published string `json:"publishedAt"`
					} `json:"snippet"`
				} `json:"topLevelComment"`
			} `json:"snippet"`
		} `json:"items"`
	}
	if err := c.call(ctx, http.MethodGet, apiBase+"/commentThreads?"+q.Encode(), nil, &r); err != nil {
		return nil, err
	}
	var out []ChannelComment
	for _, it := range r.Items {
		s := it.Snippet.Top.Snippet
		out = append(out, ChannelComment{Comment{ID: it.ID, Author: s.Author, Text: s.Text, Published: s.Published,
			Likes: s.Likes, Replies: it.Snippet.Replies}, it.Snippet.VideoID})
	}
	return out, nil
}
