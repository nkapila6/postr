package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/progress"
)

// 8 MiB. Chunks must be multiples of 256 KiB; bigger means fewer round trips,
// smaller means less to resend after a drop.
const chunkSize = 32 * 256 * 1024

const maxRetries = 8

// Upload sends a video with the resumable protocol and returns its id.
// meta is the videos resource body (snippet + status).
func (c *Client) Upload(ctx context.Context, path string, meta any) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := st.Size()
	if size == 0 {
		return "", fmt.Errorf("%s is empty", path)
	}

	session, err := c.startSession(ctx, path, size, meta)
	if err != nil {
		return "", err
	}
	progress.Start("YouTube: "+filepath.Base(path), size)
	defer progress.Finish()

	var offset int64
	retries := 0
	lastPct := -1
	for {
		end := min(offset+chunkSize, size) - 1
		resp, err := c.putChunk(ctx, session, f, offset, end, size)

		if err == nil && resp.StatusCode < 500 {
			switch resp.StatusCode {
			case http.StatusOK, http.StatusCreated:
				return decodeID(resp)
			case http.StatusPermanentRedirect: // 308 "Resume Incomplete"
				resp.Body.Close()
				offset = nextOffset(resp.Header.Get("Range"))
				retries = 0
				if pct := int(offset * 100 / size); pct/10 != lastPct/10 {
					log.Printf("youtube: uploaded %d%% of %s", pct, filepath.Base(path))
					lastPct = pct
				}
				continue
			default:
				defer resp.Body.Close()
				return "", readError(resp)
			}
		}

		// network error or 5xx: back off, then ask the server where we are
		if resp != nil {
			err = readError(resp)
			resp.Body.Close()
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		retries++
		if retries > maxRetries {
			return "", fmt.Errorf("upload gave up after %d retries: %w", maxRetries, err)
		}
		wait := min(time.Second<<retries, time.Minute)
		log.Printf("youtube: chunk failed (%v), retry %d/%d in %s", err, retries, maxRetries, wait)
		if err := sleep(ctx, wait); err != nil {
			return "", err
		}
		id, off, qerr := c.queryOffset(ctx, session, size)
		if qerr != nil {
			continue // still offline, burn another retry
		}
		if id != "" {
			return id, nil // the last chunk had landed after all
		}
		offset = off
	}
}

func (c *Client) startSession(ctx context.Context, path string, size int64, meta any) (string, error) {
	b, err := json.Marshal(meta)
	if err != nil {
		return "", err
	}
	ctype := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	if !strings.HasPrefix(ctype, "video/") {
		ctype = "video/*"
	}
	url := uploadBase + "/videos?uploadType=resumable&part=snippet,status"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("X-Upload-Content-Length", strconv.FormatInt(size, 10))
	req.Header.Set("X-Upload-Content-Type", ctype)
	resp, err := c.upload.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", readError(resp)
	}
	loc := resp.Header.Get("Location")
	if loc == "" {
		return "", errors.New("youtube: no upload session in response")
	}
	return loc, nil
}

func (c *Client) putChunk(ctx context.Context, session string, f *os.File, start, end, size int64) (*http.Response, error) {
	// SectionReader reads a byte range without loading the whole file into memory
	body := &progress.Reader{R: io.NewSectionReader(f, start, end-start+1), Base: start}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, session, body)
	if err != nil {
		return nil, err
	}
	req.ContentLength = end - start + 1
	req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
	return c.upload.Do(req)
}

// queryOffset asks the session how many bytes it has. Returns the video id instead if it's done.
func (c *Client) queryOffset(ctx context.Context, session string, size int64) (string, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, session, nil)
	if err != nil {
		return "", 0, err
	}
	req.ContentLength = 0
	req.Header.Set("Content-Range", fmt.Sprintf("bytes */%d", size))
	resp, err := c.upload.Do(req)
	if err != nil {
		return "", 0, err
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated:
		id, err := decodeID(resp)
		return id, 0, err
	case http.StatusPermanentRedirect:
		resp.Body.Close()
		return "", nextOffset(resp.Header.Get("Range")), nil
	default:
		defer resp.Body.Close()
		return "", 0, readError(resp)
	}
}

// nextOffset turns "bytes=0-12345" into 12346. No header means nothing stored yet.
func nextOffset(rng string) int64 {
	_, last, ok := strings.Cut(rng, "-")
	if !ok {
		return 0
	}
	n, err := strconv.ParseInt(last, 10, 64)
	if err != nil {
		return 0
	}
	return n + 1
}

func decodeID(resp *http.Response) (string, error) {
	defer resp.Body.Close()
	var v struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return "", err
	}
	return v.ID, nil
}

// sleep is time.Sleep that wakes up early on cancel (Ctrl-C, daemon shutdown).
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
