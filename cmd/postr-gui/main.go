// postr-gui is postr's native window: the same queue, accounts and numbers
// as the TUI, drawn with MyGo. It never posts; the scheduler does.
package main

import (
	"flag"
	"fmt"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var version = "dev"

func main() {
	shot := flag.String("shot", "", "render every page to PNGs in this folder and exit, no window")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *showVersion {
		fmt.Println("postr-gui", version)
		return
	}
	if *shot != "" {
		if err := screenshots(*shot); err != nil {
			log.Fatal(err)
		}
		return
	}
	page := ui.NewSignal("home")
	rev := ui.NewSignal(0)
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:         "postr",
			Width:         1440,
			Height:        940,
			StateKey:      "main",
			TitleBarStyle: mygo.TitleBarHiddenInset,
			Content:       ui.View(app(page, rev, true)),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// screenshots loads everything once, then draws each page in light and dark
// without opening a window. Used for the README and for checking the UI.
func screenshots(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	update(func(s *snap) { loadLocal(s); loadSched(s); loadSettings(s) })
	yt, ig, st, errs := loadNet(loadCtx, get().accts, false)
	update(func(s *snap) { s.yt, s.ig, s.stats, s.netErr, s.netAt = yt, ig, st, errs, time.Now() })
	for _, p := range pages {
		for _, dark := range []bool{true, false} {
			page := ui.NewSignal(p.id)
			rev := ui.NewSignal(0)
			h := float32(1000)
			if p.id == "queue" {
				h = 1300
			}
			tt := ui.NewTesterWith(app(page, rev, false), 1440, h, ui.TesterOptions{Dark: dark})
			tt.SetScale(2)
			tt.Frame()
			name := p.id + "-light.png"
			if dark {
				name = p.id + "-dark.png"
			}
			f, err := os.Create(filepath.Join(dir, name))
			if err != nil {
				return err
			}
			err = png.Encode(f, tt.Image())
			f.Close()
			tt.Close()
			if err != nil {
				return err
			}
		}
	}
	return nil
}
