// Package backup moves a postr setup to another machine: logins (with their
// Keychain secrets), the YouTube client file, the queue and the post history,
// sealed with a passphrase.
//
// File format: "POSTRBK1" | salt (16) | PBKDF2 rounds (uint32, big endian) |
// nonce (12) | AES-256-GCM ciphertext of a gzipped JSON bundle. The header is
// the GCM additional data, so changing the rounds or salt breaks decryption.
// Everything is in Go's standard library.
package backup

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/oauth"
	"github.com/nkapila6/postr/internal/queue"
)

const (
	magic = "POSTRBK1"
	// OWASP's 2023 figure for PBKDF2-HMAC-SHA256
	rounds = 600_000
	// MinPassphrase keeps the passphrase from being the weak part
	MinPassphrase = 12
)

// tokenPrefixes are the login files a backup carries.
var tokenPrefixes = []string{"youtube-", "instagram-", "linkedin-"}

// Account is a login without its secrets, for backups made with no tokens.
type Account struct {
	File     string `json:"file"`
	Provider string `json:"provider"`
	Label    string `json:"label,omitempty"`
	ClientID string `json:"client_id,omitempty"`
}

type Bundle struct {
	Version  int                    `json:"version"`
	Created  time.Time              `json:"created"`
	Tokens   map[string]oauth.Token `json:"tokens,omitempty"` // file name -> full token
	Accounts []Account              `json:"accounts,omitempty"`
	Files    map[string][]byte      `json:"files,omitempty"` // client_secret.json, queue.json, history.jsonl
}

// Collect reads the setup in dir. Without tokens it keeps only the account
// names and app ids, so the backup can't post as you if it leaks.
func Collect(dir string, withTokens bool) (*Bundle, error) {
	b := &Bundle{Version: 1, Created: time.Now(), Files: map[string][]byte{}}
	if withTokens {
		b.Tokens = map[string]oauth.Token{}
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	sort.Strings(paths)
	for _, p := range paths {
		name := filepath.Base(p)
		if !isToken(name) {
			continue
		}
		t, err := oauth.Load(p) // pulls the secrets out of the Keychain
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if withTokens {
			t.Keychain = false
			b.Tokens[name] = *t
		} else {
			b.Accounts = append(b.Accounts, Account{File: name, Provider: t.Provider, Label: t.Label, ClientID: t.ClientID})
		}
	}
	extra := []string{"client_secret.json"}
	if withTokens {
		extra = append(extra, "queue.json", "history.jsonl")
	}
	for _, name := range extra {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err == nil {
			b.Files[name] = data
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return b, nil
}

func isToken(name string) bool {
	for _, p := range tokenPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// Seal encrypts the bundle with the passphrase.
func Seal(b *Bundle, pass string) ([]byte, error) {
	if len([]rune(pass)) < MinPassphrase {
		return nil, fmt.Errorf("passphrase needs at least %d characters", MinPassphrase)
	}
	var plain bytes.Buffer
	zw := gzip.NewWriter(&plain)
	if err := json.NewEncoder(zw).Encode(b); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	header := make([]byte, 0, len(magic)+16+4+12)
	header = append(header, magic...)
	salt := make([]byte, 16)
	rand.Read(salt)
	header = append(header, salt...)
	header = binary.BigEndian.AppendUint32(header, rounds)
	nonce := make([]byte, 12)
	rand.Read(nonce)
	header = append(header, nonce...)
	gcm, err := aead(pass, salt, rounds)
	if err != nil {
		return nil, err
	}
	return gcm.Seal(header, nonce, plain.Bytes(), header), nil
}

// Open decrypts a backup. A wrong passphrase and a damaged file look the same.
func Open(data []byte, pass string) (*Bundle, error) {
	hl := len(magic) + 16 + 4 + 12
	if len(data) < hl || string(data[:len(magic)]) != magic {
		return nil, errors.New("not a postr backup")
	}
	header := data[:hl]
	salt := header[len(magic) : len(magic)+16]
	n := binary.BigEndian.Uint32(header[len(magic)+16:])
	nonce := header[len(magic)+20:]
	if n < 100_000 || n > 50_000_000 {
		return nil, errors.New("not a postr backup")
	}
	gcm, err := aead(pass, salt, int(n))
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, data[hl:], header)
	if err != nil {
		return nil, errors.New("wrong passphrase, or the file is damaged")
	}
	zr, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return nil, err
	}
	var b Bundle
	if err := json.NewDecoder(io.LimitReader(zr, 64<<20)).Decode(&b); err != nil {
		return nil, err
	}
	if b.Version != 1 {
		return nil, fmt.Errorf("backup version %d is newer than this postr", b.Version)
	}
	return &b, nil
}

func aead(pass string, salt []byte, n int) (cipher.AEAD, error) {
	key, err := pbkdf2.Key(sha256.New, pass, salt, n, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

type RestoreOpts struct {
	Force     bool // overwrite logins and files that already exist
	WithQueue bool // take the queued posts too
	DryRun    bool // report only
}

// Restore writes the bundle into dir and says what it did, one line per item.
// Tokens go through oauth.Save, so on macOS the secrets land in this
// machine's Keychain.
func Restore(b *Bundle, dir string, o RestoreOpts) ([]string, error) {
	var out []string
	say := func(f string, a ...any) { out = append(out, fmt.Sprintf(f, a...)) }
	names := make([]string, 0, len(b.Tokens))
	for n := range b.Tokens {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		if !isToken(name) || name != filepath.Base(name) {
			say("skipped %s: not a login file", name)
			continue
		}
		t := b.Tokens[name]
		label := strings.TrimSuffix(name, ".json") + labelOf(t)
		p := filepath.Join(dir, name)
		if exists(p) && !o.Force {
			say("kept %s: already logged in here (--force replaces it)", label)
			continue
		}
		if o.DryRun {
			say("would add login %s", label)
			continue
		}
		if err := oauth.Save(p, &t); err != nil {
			return out, fmt.Errorf("%s: %w", name, err)
		}
		say("added login %s", label)
	}
	for _, a := range b.Accounts {
		say("log in again: %s%s (this backup has no tokens)", strings.TrimSuffix(a.File, ".json"), labelOf(oauth.Token{Label: a.Label}))
	}
	if data, ok := b.Files["client_secret.json"]; ok {
		p := filepath.Join(dir, "client_secret.json")
		switch {
		case exists(p) && !o.Force:
			say("kept client_secret.json: one is already here")
		case o.DryRun:
			say("would add client_secret.json (YouTube app)")
		default:
			if err := os.WriteFile(p, data, 0o600); err != nil {
				return out, err
			}
			say("added client_secret.json (YouTube app)")
		}
	}
	if data, ok := b.Files["history.jsonl"]; ok {
		n, err := mergeLines(filepath.Join(dir, "history.jsonl"), data, o.DryRun)
		if err != nil {
			return out, err
		}
		say("history: %d entries added", n)
	}
	if data, ok := b.Files["queue.json"]; ok {
		if !o.WithQueue {
			say("queue left out: if both machines ran the scheduler, every post would go out twice")
		} else {
			n, err := mergeQueue(data, o.DryRun)
			if err != nil {
				return out, err
			}
			say("queue: %d waiting post(s) added", n)
		}
	}
	return out, nil
}

func labelOf(t oauth.Token) string {
	if t.Label != "" {
		return " (" + t.Label + ")"
	}
	return ""
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// mergeLines appends lines from data that path doesn't have yet.
func mergeLines(path string, data []byte, dry bool) (int, error) {
	have := map[string]bool{}
	if cur, err := os.ReadFile(path); err == nil {
		for _, l := range strings.Split(string(cur), "\n") {
			have[l] = true
		}
	}
	var add []string
	for _, l := range strings.Split(string(data), "\n") {
		if l != "" && !have[l] {
			add = append(add, l)
			have[l] = true
		}
	}
	if dry || len(add) == 0 {
		return len(add), nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	_, err = f.WriteString(strings.Join(add, "\n") + "\n")
	return len(add), err
}

// mergeQueue adds the backup's pending jobs that this queue doesn't have.
func mergeQueue(data []byte, dry bool) (int, error) {
	var jobs []*queue.Job
	if err := json.Unmarshal(data, &jobs); err != nil {
		return 0, fmt.Errorf("queue in backup: %w", err)
	}
	store, err := queue.Open()
	if err != nil {
		return 0, err
	}
	n := 0
	err = store.Update(func(cur []*queue.Job) ([]*queue.Job, error) {
		have := map[string]bool{}
		for _, j := range cur {
			have[j.ID] = true
		}
		for _, j := range jobs {
			if j.Status == queue.Pending && !have[j.ID] {
				cur = append(cur, j)
				n++
			}
		}
		if dry {
			return nil, errDry
		}
		return cur, nil
	})
	if errors.Is(err, errDry) {
		err = nil
	}
	return n, err
}

var errDry = errors.New("dry run")
