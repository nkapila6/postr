package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// a generic endpoint gets JSON that Slack and Discord read as-is
func TestWebhookJSON(t *testing.T) {
	var got map[string]string
	var ctype string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctype = r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
	}))
	defer srv.Close()
	if err := sendWebhook(srv.URL+"/hook", "Post failed", "job abc: boom"); err != nil {
		t.Fatal(err)
	}
	if ctype != "application/json" || got["title"] != "Post failed" || got["message"] != "job abc: boom" {
		t.Errorf("got %s %v", ctype, got)
	}
	if got["text"] == "" || got["text"] != got["content"] {
		t.Errorf("text and content should both carry the message: %v", got)
	}
}

// errors must not print the URL's secret path
func TestWebhookErrorHidesSecret(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	err := sendWebhook(srv.URL+"/s3cret-token", "t", "m")
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("want an error without the token, got %v", err)
	}
	srv.Close()
	err = sendWebhook(srv.URL+"/s3cret-token", "t", "m")
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("want an error without the token, got %v", err)
	}
}

func TestIsNtfy(t *testing.T) {
	for s, want := range map[string]bool{
		"https://ntfy.sh/topic": true, "https://ntfy.example.com/t": true,
		"https://hooks.slack.com/services/x": false, "https://example.com/ntfy": false,
	} {
		u, _ := url.Parse(s)
		if isNtfy(u) != want {
			t.Errorf("isNtfy(%s) = %v", s, !want)
		}
	}
}
