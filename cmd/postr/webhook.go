package main

// The webhook setting sends the scheduler's notifications to a URL, so you
// hear about a failed or held post when you're away from the Mac.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func validWebhook(v string) error {
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("a URL starting with https://, or off")
	}
	return nil
}

func webhookURL() string {
	if v := settingValue("webhook"); v != "off" {
		return v
	}
	return ""
}

// maskURL shows where a webhook goes without its secret path.
func maskURL(v string) string {
	u, err := url.Parse(v)
	if err != nil || u.Host == "" {
		return v
	}
	if u.Path == "" || u.Path == "/" {
		return u.Scheme + "://" + u.Host
	}
	return u.Scheme + "://" + u.Host + "/..."
}

// quiet events fire on every restart or post; the webhook is for what needs you
var webhookQuiet = map[string]bool{"Posting": true, "Scheduler running": true}

func webhookNotify(title, msg string) {
	u := webhookURL()
	if u == "" || webhookQuiet[title] {
		return
	}
	if err := sendWebhook(u, title, msg); err != nil {
		log.Printf("webhook: %v", err)
	}
}

func isNtfy(u *url.URL) bool {
	return u.Host == "ntfy.sh" || strings.HasPrefix(u.Host, "ntfy.")
}

// sendWebhook posts one notification. ntfy gets plain text with a Title
// header so it reads well on a phone; anything else gets JSON, with the text
// also under "text" (Slack) and "content" (Discord) so those work as-is.
func sendWebhook(raw, title, msg string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("bad webhook URL")
	}
	var body []byte
	ctype := "application/json"
	if isNtfy(u) {
		body, ctype = []byte(msg), "text/plain; charset=utf-8"
	} else {
		host, _ := os.Hostname()
		text := "postr: " + title + "\n" + msg
		body, _ = json.Marshal(map[string]string{
			"title": title, "message": msg, "text": text, "content": text,
			"host": host, "time": time.Now().Format(time.RFC3339),
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, raw, bytes.NewReader(body))
	if err != nil {
		return errors.New("bad webhook URL")
	}
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("User-Agent", "postr/"+version)
	if isNtfy(u) {
		req.Header.Set("Title", "postr: "+title)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		// url.Error repeats the URL, and a webhook URL is a secret
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("sending to %s: %v", maskURL(raw), err)
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s answered %s", maskURL(raw), resp.Status)
	}
	return nil
}
