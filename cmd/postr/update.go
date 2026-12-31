package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	repo        = "nkapila6/postr"
	brewFormula = "nkapila6/tap/postr"
)

// cmdUpdate replaces this binary with the latest release, the same way it
// was installed, then reinstalls the scheduler so it runs the new build.
func cmdUpdate(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	force := fs.Bool("force", false, "reinstall even if the version is the same (a release rebuilt under the same number)")
	parse(fs, args)

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	stable, err := agentExe(exe)
	if err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	before := fullVersion() // with the commit, so a rebuild under the same number counts
	if strings.Contains(real, "/Cellar/") {
		err = brewUpdate(ctx, *force)
	} else {
		err = releaseUpdate(ctx, real, *force)
	}
	if errors.Is(err, errUpToDate) {
		fmt.Printf("postr %s is the latest\n", before)
		return nil
	}
	if err != nil {
		return err
	}
	after := binVersion(ctx, stable)
	// a failed lookup above lands here too, so trust the binary: no new
	// version means nothing to restart
	if after == before && !*force {
		fmt.Printf("postr %s is the latest\n", before)
		return nil
	}
	fmt.Printf("postr %s -> %s\n", before, after)
	// the new binary refreshes the app entry with the new window inside
	app := exec.CommandContext(ctx, stable, "gui", "--install")
	app.Stdout, app.Stderr = os.Stdout, os.Stderr
	if err := app.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "warning: app not refreshed: %v\n", err)
	}
	svc, err := newService()
	if err != nil {
		return nil
	}
	if _, err := os.Stat(svc.file); err != nil {
		return nil // no scheduler installed, nothing to restart
	}
	// the new binary installs itself, so its own install guards run
	fmt.Println("restarting the scheduler on the new build")
	cmd := exec.CommandContext(ctx, stable, "daemon", "install")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

var errUpToDate = errors.New("up to date")

func brewUpdate(ctx context.Context, force bool) error {
	if _, err := exec.LookPath("brew"); err != nil {
		return errors.New("postr came from Homebrew but brew isn't on PATH")
	}
	// one broken tap anywhere makes brew update fail, and the upgrade below
	// still works from what's already fetched, so this only warns
	if err := run(ctx, "brew", "update", "--quiet"); err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v, carrying on with what brew already has\n", err)
	}
	if !force {
		latest, err := latestRelease(ctx)
		if err == nil {
			if c, ok := cmpVersion(latest, version); ok && c <= 0 {
				return errUpToDate
			}
		}
		return run(ctx, "brew", "upgrade", brewFormula)
	}
	// the same version number again: brew only notices with a reinstall,
	// and its cached download would be the old file
	run(ctx, "brew", "fetch", "--force", brewFormula)
	return run(ctx, "brew", "reinstall", brewFormula)
}

// releaseUpdate is install.sh in Go: download, check the checksum, swap.
func releaseUpdate(ctx context.Context, dest string, force bool) error {
	latest, err := latestRelease(ctx)
	if err != nil {
		return fmt.Errorf("finding the latest release: %w", err)
	}
	if c, ok := cmpVersion(latest, version); ok && c <= 0 && !force {
		return errUpToDate
	}
	file := fmt.Sprintf("postr_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	base := "https://github.com/" + repo + "/releases/download/" + latest + "/"
	sums, err := fetch(ctx, base+"checksums.txt")
	if err != nil {
		return err
	}
	want := checksumFor(string(sums), file)
	if want == "" {
		return fmt.Errorf("%s isn't in the release's checksums", file)
	}
	tgz, err := fetch(ctx, base+file)
	if err != nil {
		return err
	}
	if got := sha256.Sum256(tgz); hex.EncodeToString(got[:]) != want {
		return fmt.Errorf("checksum mismatch for %s, not installing", file)
	}
	bin, err := untarFile(tgz, "postr")
	if err != nil {
		return err
	}
	if err := swapBinary(dest, bin); err != nil {
		return err
	}
	// the window ships in the same archive from v0.0.8 on; keep it in step
	if gui, err := untarFile(tgz, "postr-gui"); err == nil {
		if err := swapBinary(filepath.Join(filepath.Dir(dest), "postr-gui"), gui); err != nil {
			fmt.Fprintf(os.Stderr, "warning: postr-gui not updated: %v\n", err)
		}
	}
	return nil
}

// swapBinary writes next to the target and renames, so a failed write leaves
// the old binary.
func swapBinary(dest string, bin []byte) error {
	tmp := dest + ".new"
	if err := os.WriteFile(tmp, bin, 0o755); err != nil {
		return err
	}
	return os.Rename(tmp, dest)
}

// latestRelease reads the tag github.com's /releases/latest redirects to,
// which isn't rate limited like the API (60 an hour per IP without a token).
// The API is the fallback.
func latestRelease(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://github.com/"+repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	noFollow := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	if resp, err := noFollow.Do(req); err == nil {
		resp.Body.Close()
		if tag := tagFromURL(resp.Header.Get("Location")); tag != "" {
			return tag, nil
		}
	}
	data, err := fetch(ctx, "https://api.github.com/repos/"+repo+"/releases/latest")
	if err != nil {
		return "", err
	}
	var r struct {
		Tag string `json:"tag_name"`
	}
	if err := json.Unmarshal(data, &r); err != nil || r.Tag == "" {
		return "", fmt.Errorf("unexpected release info: %v", err)
	}
	return r.Tag, nil
}

// tagFromURL pulls v1.2.3 out of .../releases/tag/v1.2.3.
func tagFromURL(u string) string {
	_, tag, ok := strings.Cut(u, "/releases/tag/")
	if !ok || strings.ContainsAny(tag, "/?#") {
		return ""
	}
	if _, ok := parseVersion(tag); !ok {
		return ""
	}
	return tag
}

func checksumFor(sums, file string) string {
	for _, line := range strings.Split(sums, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == file {
			return f[0]
		}
	}
	return ""
}

func untarFile(tgz []byte, name string) ([]byte, error) {
	zr, err := gzip.NewReader(strings.NewReader(string(tgz)))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("%s not in the archive", name)
		}
		if err != nil {
			return nil, err
		}
		if filepath.Base(h.Name) == name && h.Typeflag == tar.TypeReg {
			return io.ReadAll(io.LimitReader(tr, 256<<20))
		}
	}
}

var updateClient = &http.Client{Timeout: 2 * time.Minute}

func fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := updateClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 256<<20))
}

func run(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func binVersion(ctx context.Context, exe string) string {
	out, err := exec.CommandContext(ctx, exe, "--version").Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(out)), "postr"))
}
