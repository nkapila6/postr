package main

// A small disk cache for API answers, so opening postr a few times in a row
// doesn't refetch everything. Each entry is a JSON file under
// ~/.config/postr/cache with the time it was saved. r in the app skips it.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/instagram"
)

type igCached struct {
	Media       []instagram.Media
	Used, Total int
}

const (
	listTTL  = 15 * time.Minute // post lists: they change when you post
	statsTTL = 6 * time.Hour    // analytics lag two days anyway
	retTTL   = 24 * time.Hour
)

type cacheEntry struct {
	Saved time.Time       `json:"saved"`
	Data  json.RawMessage `json:"data"`
}

func cachePath(key string) (string, error) {
	safe := strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r == ' ' {
			return '_'
		}
		return r
	}, key)
	return config.Path(filepath.Join("cache", safe+".json"))
}

// cacheGet fills v from the cache if the entry is younger than ttl.
func cacheGet(key string, ttl time.Duration, v any) bool {
	p, err := cachePath(key)
	if err != nil {
		return false
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	var e cacheEntry
	if json.Unmarshal(b, &e) != nil || time.Since(e.Saved) > ttl {
		return false
	}
	return json.Unmarshal(e.Data, v) == nil
}

func cacheSet(key string, v any) {
	p, err := cachePath(key)
	if err != nil {
		return
	}
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	b, _ := json.Marshal(cacheEntry{time.Now(), data})
	if os.MkdirAll(filepath.Dir(p), 0o700) != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, p)
	}
}
