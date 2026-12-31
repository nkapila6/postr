package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

//go:embed appicon.png
var appIcon []byte

// cmdGUI starts postr-gui, the native window, and returns. It's a separate
// binary so the CLI doesn't carry a GPU renderer.
//
//	postr gui            open the window (and refresh the app entry first)
//	postr gui --install  only refresh the app entry; postr update runs this
func cmdGUI(args []string) error {
	bin, err := guiBin()
	if err != nil {
		return err
	}
	installOnly := len(args) > 0 && args[0] == "--install"
	app, appErr := installApp(bin)
	if installOnly {
		if appErr != nil {
			return appErr
		}
		if app != "" {
			fmt.Println("app:", app)
		}
		return nil
	}
	if appErr != nil {
		fmt.Fprintf(os.Stderr, "warning: app entry not updated: %v\n", appErr)
	}
	// through the bundle on macOS, so the Dock shows the app and its icon
	if runtime.GOOS == "darwin" && app != "" {
		return exec.Command("/usr/bin/open", append([]string{app, "--args"}, args...)...).Run()
	}
	return exec.Command(bin, args...).Start()
}

func guiBin() (string, error) {
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		if p := filepath.Join(filepath.Dir(exe), "postr-gui"); fileExists(p) {
			return p, nil
		}
	}
	if p, err := exec.LookPath("postr-gui"); err == nil {
		return p, nil
	}
	return "", errors.New("postr-gui isn't installed; it comes with the Homebrew formula and the curl script")
}

// installApp makes postr show up like any other app: ~/Applications/postr.app
// on macOS, a launcher entry on Linux. Built on this machine, so macOS has no
// download quarantine on it and opens it without a Developer ID.
func installApp(gui string) (string, error) {
	switch runtime.GOOS {
	case "darwin":
		return installMacApp(gui)
	case "linux":
		return installDesktopEntry(gui)
	}
	return "", nil
}

func installMacApp(gui string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	app := filepath.Join(home, "Applications", "postr.app")
	macos := filepath.Join(app, "Contents", "MacOS")
	res := filepath.Join(app, "Contents", "Resources")
	if err := os.MkdirAll(macos, 0o755); err != nil {
		return "", err
	}
	if err := os.MkdirAll(res, 0o755); err != nil {
		return "", err
	}

	// a copy, not a link: the bundle's executable has to live in the bundle
	// for macOS to tie the window to the app's name and icon
	data, err := os.ReadFile(gui)
	if err != nil {
		return "", err
	}
	dst := filepath.Join(macos, "postr-gui")
	if old, err := os.ReadFile(dst); err != nil || !bytes.Equal(old, data) {
		if err := swapBinary(dst, data); err != nil {
			return "", err
		}
	}
	// apps from Finder get a bare PATH, so tell the window where postr is;
	// a symlink out of the bundle would break its signature
	if cli, err := stableCLI(); err == nil {
		os.Remove(filepath.Join(macos, "postr")) // left by an earlier build
		if err := os.WriteFile(filepath.Join(res, "postr-path"), []byte(cli+"\n"), 0o644); err != nil {
			return "", err
		}
	}

	icns := filepath.Join(res, "postr.icns")
	if !fileExists(icns) {
		if err := makeIcns(icns); err != nil {
			return "", fmt.Errorf("icon: %w", err)
		}
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key><string>postr</string>
	<key>CFBundleDisplayName</key><string>postr</string>
	<key>CFBundleIdentifier</key><string>dev.postr.gui</string>
	<key>CFBundleExecutable</key><string>postr-gui</string>
	<key>CFBundleIconFile</key><string>postr</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleShortVersionString</key><string>%s</string>
	<key>CFBundleVersion</key><string>%s</string>
	<key>LSMinimumSystemVersion</key><string>12.0</string>
	<key>LSApplicationCategoryType</key><string>public.app-category.social-networking</string>
	<key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
`, version, version)
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		return "", err
	}
	// ad-hoc signature over the whole bundle, so macOS doesn't call it damaged
	exec.Command("/usr/bin/codesign", "--force", "--sign", "-", app).Run()
	// nudge Launchpad and Spotlight
	exec.Command("/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister", "-f", app).Run()
	return app, nil
}

func makeIcns(dst string) error {
	tmp, err := os.MkdirTemp("", "postr-icon")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	src := filepath.Join(tmp, "icon.png")
	if err := os.WriteFile(src, appIcon, 0o644); err != nil {
		return err
	}
	set := filepath.Join(tmp, "postr.iconset")
	if err := os.Mkdir(set, 0o755); err != nil {
		return err
	}
	for _, n := range []int{16, 32, 128, 256, 512} {
		for _, scale := range []int{1, 2} {
			name := fmt.Sprintf("icon_%dx%d.png", n, n)
			if scale == 2 {
				name = fmt.Sprintf("icon_%dx%d@2x.png", n, n)
			}
			px := fmt.Sprint(n * scale)
			if out, err := exec.Command("/usr/bin/sips", "-z", px, px, src, "--out", filepath.Join(set, name)).CombinedOutput(); err != nil {
				return fmt.Errorf("sips: %v: %s", err, out)
			}
		}
	}
	if out, err := exec.Command("/usr/bin/iconutil", "-c", "icns", set, "-o", dst).CombinedOutput(); err != nil {
		return fmt.Errorf("iconutil: %v: %s", err, out)
	}
	return nil
}

func installDesktopEntry(gui string) (string, error) {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		data = filepath.Join(home, ".local", "share")
	}
	iconDir := filepath.Join(data, "icons", "hicolor", "1024x1024", "apps")
	appsDir := filepath.Join(data, "applications")
	for _, d := range []string{iconDir, appsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return "", err
		}
	}
	icon := filepath.Join(iconDir, "postr.png")
	if err := os.WriteFile(icon, appIcon, 0o644); err != nil {
		return "", err
	}
	entry := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=postr
Comment=Schedule posts to YouTube, Instagram and LinkedIn
Exec=%q
Icon=%s
Terminal=false
Categories=Network;Utility;
StartupWMClass=postr-gui
`, gui, icon)
	path := filepath.Join(appsDir, "postr.desktop")
	if err := os.WriteFile(path, []byte(entry), 0o644); err != nil {
		return "", err
	}
	exec.Command("update-desktop-database", appsDir).Run()
	return path, nil
}

// stableCLI is the postr path that survives upgrades (Homebrew's bin link,
// not the versioned Cellar path).
func stableCLI() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return agentExe(exe)
}
