// postr-gui is postr's native window: the same queue, accounts and numbers
// as the TUI, drawn with MyGo. It never posts; the scheduler does.
package main

import (
	"flag"
	"fmt"
	"github.com/nkapila6/postr/internal/queue"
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
	flag.StringVar(&layoutFlag, "layout", "", "frame for this run: sidebar, top, rail or side (default: the layout setting)")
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
	update(func(s *snap) { loadLocal(s); loadSched(s); loadSettings(s); loadCaps(s) })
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
	if err := hoverShots(dir); err != nil {
		return err
	}
	if err := actionShots(dir, true); err != nil {
		return err
	}
	return actionShots(dir, false)
}

func savePNG(tt *ui.Tester, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, tt.Image())
}

// actionShots draws the queue with rows picked and a post open. Nothing is
// clicked, so nothing is written.
func actionShots(dir string, dark bool) error {
	suf := ""
	if !dark {
		suf = "-light"
	}
	var first *queue.Job
	n := 0
	for _, j := range get().jobs {
		if j.Status == queue.Pending {
			if first == nil {
				first = j
			}
			if n < 2 {
				picked[j.ID] = true
				n++
			}
		}
	}
	page := ui.NewSignal("queue")
	tt := ui.NewTesterWith(app(page, ui.NewSignal(0), false), 1440, 1000, ui.TesterOptions{Dark: dark})
	tt.SetScale(2)
	tt.Frame()
	err := savePNG(tt, filepath.Join(dir, "queue-picked"+suf+".png"))
	clearPicks()
	if err == nil && first != nil {
		openJob.Set(first.ID)
		tt.Frame()
		tt.Frame()
		err = savePNG(tt, filepath.Join(dir, "queue-open"+suf+".png"))
		openJob.Set("")
	}
	tt.Close()
	if err != nil || first == nil {
		return err
	}
	// the calendar on the month of the next post, that day open
	calMonth.Set(first.At.Local().Format("2006-01"))
	calDay.Set(dayKey(first.At))
	page = ui.NewSignal("calendar")
	tt = ui.NewTesterWith(app(page, ui.NewSignal(0), false), 1440, 1200, ui.TesterOptions{Dark: dark})
	tt.SetScale(2)
	tt.Frame()
	err = savePNG(tt, filepath.Join(dir, "calendar-day"+suf+".png"))
	tt.Close()
	calDay.Set("")
	if err == nil {
		// the week view on the same week
		calView.Set(1)
		calWeek.Set(monday(first.At).Format("2006-01-02"))
		page = ui.NewSignal("calendar")
		tt = ui.NewTesterWith(app(page, ui.NewSignal(0), false), 1440, 1100, ui.TesterOptions{Dark: dark})
		tt.SetScale(2)
		tt.Frame()
		err = savePNG(tt, filepath.Join(dir, "calendar-week"+suf+".png"))
		tt.Close()
		calView.Set(0)
	}
	calMonth.Set(time.Now().Format("2006-01"))
	if err != nil {
		return err
	}
	// Home in edit mode, then with the views chart enlarged
	for _, st := range []struct {
		name string
		set  func()
	}{
		{"home-edit", func() { homeEdit.Set(true) }},
		{"home-zoom", func() { homeEdit.Set(false); zoomN.Set(2); zoom.Set("views") }},
		{"home-zoom-days", func() { zoomN.Set(2); zoom.Set("days") }},
		{"new-draft", func() { zoom.Set(""); startDraft("") }},
	} {
		page = ui.NewSignal("home")
		tt = ui.NewTesterWith(app(page, ui.NewSignal(0), false), 1440, 1100, ui.TesterOptions{Dark: dark})
		tt.SetScale(2)
		tt.Frame()
		st.set()
		tt.Frame()
		tt.Frame()
		err = savePNG(tt, filepath.Join(dir, st.name+suf+".png"))
		tt.Close()
		zoom.Set("")
		homeEdit.Set(false)
		newOpen.Set(false)
		if err != nil {
			return err
		}
	}
	return nil
}

// hoverShots draws Home with the pointer over each chart, to check the tips.
func hoverShots(dir string) error {
	type spot struct {
		name, label string
		fx, fy      float32 // where in the element, as fractions
	}
	spots := []spot{
		{"views", "chart youtube views", 0.52, 0.5},
		{"spark", "chart PostGradProcess", 0.8, 0.5},
		{"donut", "chart posts by account", 0.5, 0.08},
		{"heat", "chart posting days", 0.97, 0.3},
		{"last14", "chart last 14 days", 0.7, 0.5},
	}
	for _, sp := range spots {
		page := ui.NewSignal("home")
		tt := ui.NewTesterWith(app(page, ui.NewSignal(0), false), 1440, 1000, ui.TesterOptions{Dark: true})
		tt.SetScale(2)
		tt.Frame()
		r, ok := tt.Find(sp.label)
		if !ok {
			tt.Close()
			return fmt.Errorf("no chart labeled %q", sp.label)
		}
		tt.MoveTo(ui.Point{X: r.X + r.W*sp.fx, Y: r.Y + r.H*sp.fy})
		tt.Frame()
		f, err := os.Create(filepath.Join(dir, "hover-"+sp.name+".png"))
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
	return nil
}
