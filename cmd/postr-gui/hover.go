package main

import (
	"os/exec"
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// hover is a drawn chart that knows which item is under the pointer. It
// repaints with that item picked out and floats a tip next to the pointer.
type hover struct {
	h, w    float32 // w 0 fills the row
	n       int     // items, read as n equal columns when at is nil
	at      func(x, y float32, r ui.Rect) int
	draw    func(p *ui.Painter, r ui.Rect, hi int)
	tip     func(i int) (string, []tipRow)
	click   func(i int)
	overlay func(i int) // drawn over the chart, e.g. a donut's middle
	label   string
}

type tipRow struct {
	col          s.Color
	label, value string
}

func (h hover) show() {
	hi := ui.NewSignal(-1)
	px := ui.NewSignal[float32](0)
	py := ui.NewSignal[float32](0)
	var box ui.Element
	var last ui.Rect
	pick := func(x, y float32) int {
		if last.W <= 0 {
			return -1
		}
		if h.at != nil {
			return h.at(x, y, ui.Rect{W: last.W, H: last.H})
		}
		if h.n == 0 {
			return -1
		}
		i := int(x / last.W * float32(h.n))
		return min(max(i, 0), h.n-1)
	}
	st := []s.Attr{s.Height(h.h), s.Position(s.Relative)}
	if h.w > 0 {
		st = append(st, s.Width(h.w))
	} else {
		st = append(st, s.Width(s.Fill))
	}
	if h.click != nil {
		st = append(st, s.Cursor(s.CursorPointer))
	}
	el := ui.Box().Ref(&box).Style(st...).
		Draw(func(p *ui.Painter, r ui.Rect) {
			last = r
			h.draw(p, r, hi.Peek())
		}).
		OnPointerMove(func(x, y float32) {
			px.Set(x)
			py.Set(y)
			hi.Set(pick(x, y))
		}).
		OnHover(func(in bool) {
			if !in {
				hi.Set(-1)
			}
		})
	if h.label != "" {
		el = el.Label(h.label)
	}
	if h.click != nil {
		el = el.OnClick(func() {
			if i := hi.Peek(); i >= 0 {
				h.click(i)
			}
		})
	}
	el.Children(func() {
		if h.overlay != nil {
			ui.Dynamic(func() { h.overlay(hi.Get()) })
		}
		if h.tip == nil {
			return
		}
		ui.Dynamic(func() {
			i := hi.Get()
			if i < 0 {
				return
			}
			title, rows := h.tip(i)
			if title == "" && len(rows) == 0 {
				return
			}
			// a point at the pointer for the tip to hang off; AttachTo keeps it
			// above everything and inside the window
			pt := ui.Box().Style(s.Position(s.Absolute), s.Left(px.Get()), s.Top(py.Get()), s.Width(1), s.Height(1))
			ui.AttachTo(pt, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 12}, func(ui.Element) {
				tipBox(title, rows)
			})
		})
	})
	ui.Effect(func() {
		hi.Get()
		box.Repaint()
	})
}

func tipBox(title string, rows []tipRow, pos ...s.Attr) {
	ui.Column().Style(append([]s.Attr{
		s.Gap(4), s.Padding(8, 10), s.Radius(9), s.MinWidth(120),
		s.Background(tipBg), s.BorderWidth(1), s.BorderColor(line),
		s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.Hex("#000000").Alpha(0.22)}),
	}, pos...)...).Children(func() {
		if title != "" {
			ui.Text(title).Style(s.FontSize(11.5), s.TextColor(sub), s.NoWrap(true))
		}
		for _, r := range rows {
			ui.Row().Style(rowS, s.Gap(7)).Children(func() {
				if r.col != (s.Color{}) {
					dot(r.col, 7)
				}
				ui.Text(r.label).Style(s.FontSize(12), s.TextColor(ink), s.NoWrap(true), s.Grow(1))
				ui.Text(r.value).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(ink), s.NoWrap(true))
			})
		}
	})
}

// openURL hands a link to the system browser.
func openURL(u string) {
	if u == "" {
		return
	}
	cmd := "xdg-open"
	if runtime.GOOS == "darwin" {
		cmd = "/usr/bin/open"
	}
	exec.Command(cmd, u).Start()
}
