package cache

// A small disk cache for API answers, so opening postr a few times in a row
// doesn't refetch everything. Each entry is a JSON file under
// ~/.config/postr/cache with the time it was saved. The app's r skips it.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/config"
)

const (
	ListTTL  = 15 * time.Minute // post lists: they change when you post
	StatsTTL = 6 * time.Hour    // analytics lag two days anyway
	RetTTL   = 24 * time.Hour
)

type cacheEntry struct {
	Saved time.Time       `json:"saved"`
	Data  json.RawMessage `json:"data"`
}

func path(key string) (string, error) {
	safe := strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r == ' ' {
			return '_'
		}
		return r
	}, key)
	return config.Path(filepath.Join("cache", safe+".json"))
}

// Get fills v from the cache if the entry is younger than ttl.
func Get(key string, ttl time.Duration, v any) bool {
	p, err := path(key)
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

func Set(key string, v any) {
	p, err := path(key)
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
