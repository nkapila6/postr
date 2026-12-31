package main

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// logo: a clock as the source, three paths fanning out
func logo(p *ui.Painter, r ui.Rect) {
	k := r.W / 150
	at := func(x, y float32) (float32, float32) { return r.X + x*k, r.Y + y*k }
	p.Fill(r, brand, 34*k)
	var ring ui.Path
	cx, cy := at(50, 75)
	ring.Circle(cx, cy, 24*k)
	p.StrokePath(&ring, 7*k, white)
	var hands ui.Path
	hands.MoveTo(at(50, 62)).LineTo(at(50, 75)).LineTo(at(59, 80))
	p.StrokePath(&hands, 4.5*k, s.Hex("#c7d2fe"))
	for _, b := range []struct {
		y   float32
		col s.Color
	}{{44, white}, {75, s.Hex("#c7d2fe")}, {106, s.Hex("#a5b4fc")}} {
		var pth ui.Path
		x0, y0 := at(74, 75)
		x1, y1 := at(94, 75)
		x2, y2 := at(96, b.y)
		x3, y3 := at(118, b.y)
		pth.MoveTo(x0, y0).CubeTo(x1, y1, x2, y2, x3, y3)
		p.StrokePath(&pth, 6*k, b.col)
		var d ui.Path
		dx, dy := at(122, b.y)
		d.Circle(dx, dy, 6*k)
		p.FillPath(&d, b.col)
	}
}

func maxOf(vals []float64) float64 {
	m := 0.0
	for _, v := range vals {
		m = math.Max(m, v)
	}
	return m
}

// spark is a line with a soft fill under it. Flat or empty data draws a
// baseline, so a quiet account still reads as "nothing yet", not broken.
func spark(vals []float64, col s.Color) func(*ui.Painter, ui.Rect, int) {
	return func(p *ui.Painter, r ui.Rect, hi int) {
		mx := maxOf(vals)
		if len(vals) < 2 || mx == 0 {
			bl := (&ui.Path{}).MoveTo(r.X, r.Y+r.H-1).LineTo(r.X+r.W, r.Y+r.H-1)
			p.StrokePath(bl.Cap(ui.ButtCap).Dash(0, 3, 4), 1, line)
			return
		}
		pt := func(i int) (float32, float32) {
			return r.X + r.W*float32(i)/float32(len(vals)-1), r.Y + r.H - r.H*float32(vals[i]/mx)*0.9 - 1
		}
		var ln, area ui.Path
		for i := range vals {
			x, y := pt(i)
			if i == 0 {
				ln.MoveTo(x, y)
				area.MoveTo(x, r.Y+r.H).LineTo(x, y)
			} else {
				ln.LineTo(x, y)
				area.LineTo(x, y)
			}
		}
		area.LineTo(r.X+r.W, r.Y+r.H).Close()
		p.FillPathGradient(&area, ui.LinearGradient{Angle: 180, Oklab: true, Stops: []ui.GradientStop{{Color: col.Alpha(0.28), At: 0}, {Color: col.Alpha(0), At: 1}}})
		p.StrokePath(&ln, 1.6, col)
		if hi >= 0 && hi < len(vals) {
			x, y := pt(hi)
			g := (&ui.Path{}).MoveTo(x, r.Y).LineTo(x, r.Y+r.H)
			p.StrokePath(g.Cap(ui.ButtCap).Dash(0, 2, 3), 1, sub.Alpha(0.6))
			var d ui.Path
			d.Circle(x, y, 4.5)
			p.FillPath(&d, panel)
			p.StrokePath(&d, 2, col)
		}
	}
}

// sparkAt maps the pointer to the nearest point of a spark line.
func sparkAt(n int) func(x, y float32, r ui.Rect) int {
	return func(x, _ float32, r ui.Rect) int {
		if n < 2 {
			return -1
		}
		i := int(x/r.W*float32(n-1) + 0.5)
		return min(max(i, 0), n-1)
	}
}

type series struct {
	name string
	vals []float64
	col  s.Color
}

// stacked draws one bar per day with each series stacked on the last.
func stacked(ss []series, days int) func(*ui.Painter, ui.Rect, int) {
	return func(p *ui.Painter, r ui.Rect, hi int) {
		for _, g := range []float32{0, 0.5, 1} {
			y := r.Y + r.H*g
			gl := (&ui.Path{}).MoveTo(r.X, y).LineTo(r.X+r.W, y)
			p.StrokePath(gl.Cap(ui.ButtCap).Dash(0, 3, 4), 1, line)
		}
		mx := 0.0
		for i := 0; i < days; i++ {
			t := 0.0
			for _, sr := range ss {
				if i < len(sr.vals) {
					t += sr.vals[i]
				}
			}
			mx = math.Max(mx, t)
		}
		bw := r.W / float32(days)
		if hi >= 0 {
			p.Fill(ui.Rect{X: r.X + float32(hi)*bw, Y: r.Y, W: bw, H: r.H}, panel2, 4)
		}
		if mx == 0 {
			return
		}
		for i := 0; i < days; i++ {
			x := r.X + float32(i)*bw + 2
			y := r.Y + r.H
			for _, sr := range ss {
				if i >= len(sr.vals) || sr.vals[i] == 0 {
					continue
				}
				h := r.H * 0.95 * float32(sr.vals[i]/mx)
				y -= h
				col := sr.col
				if hi >= 0 && hi != i {
					col = col.Alpha(0.45)
				}
				p.Fill(ui.Rect{X: x, Y: y, W: max(bw-4, 1), H: max(h-1, 1)}, col, 2)
			}
		}
	}
}

// pairBars is two thin bars per day side by side, each on its own scale.
func pairBars(a, b []float64, ca, cb s.Color) func(*ui.Painter, ui.Rect, int) {
	return func(p *ui.Painter, r ui.Rect, hi int) {
		n := max(len(a), len(b))
		if n == 0 {
			return
		}
		ma, mb := maxOf(a), maxOf(b)
		step := r.W / float32(n)
		bw := step - 6
		if hi >= 0 {
			p.Fill(ui.Rect{X: r.X + float32(hi)*step, Y: r.Y, W: step, H: r.H}, panel2, 4)
		}
		for i := 0; i < n; i++ {
			x := r.X + float32(i)*step + 3
			fa, fb := ca, cb
			if hi >= 0 && hi != i {
				fa, fb = ca.Alpha(0.4), cb.Alpha(0.4)
			}
			if i < len(a) && ma > 0 {
				h := max(r.H*float32(a[i]/ma), 2)
				p.Fill(ui.Rect{X: x, Y: r.Y + r.H - h, W: bw/2 - 1, H: h}, fa, 3)
			}
			if i < len(b) && mb > 0 {
				h := max(r.H*float32(b[i]/mb), 2)
				p.Fill(ui.Rect{X: x + bw/2 + 1, Y: r.Y + r.H - h, W: bw/2 - 1, H: h}, fb, 3)
			}
		}
	}
}

type slice struct {
	v   float64
	col s.Color
}

func donut(parts []slice) func(*ui.Painter, ui.Rect, int) {
	return func(p *ui.Painter, r ui.Rect, hi int) {
		total := 0.0
		for _, x := range parts {
			total += x.v
		}
		cx, cy, rad := r.X+r.W/2, r.Y+r.H/2, r.W/2-12
		if total == 0 {
			var c ui.Path
			c.Circle(cx, cy, rad)
			p.StrokePath(&c, 16, panel2)
			return
		}
		gap := 0.03
		if len(parts) == 1 {
			gap = 0
		}
		a0 := -math.Pi / 2
		for i, x := range parts {
			a1 := a0 + 2*math.Pi*x.v/total
			var arc ui.Path
			for t := 0; t <= 48; t++ {
				ang := a0 + gap + (a1-a0-2*gap)*float64(t)/48
				px, py := cx+rad*float32(math.Cos(ang)), cy+rad*float32(math.Sin(ang))
				if t == 0 {
					arc.MoveTo(px, py)
				} else {
					arc.LineTo(px, py)
				}
			}
			w, col := float32(16), x.col
			if hi >= 0 {
				if hi == i {
					w = 22
				} else {
					col = col.Alpha(0.3)
				}
			}
			p.StrokePath(arc.Cap(ui.ButtCap), w, col)
			a0 = a1
		}
	}
}

// donutAt finds the slice under the pointer from its angle, on the ring only.
func donutAt(parts []slice) func(x, y float32, r ui.Rect) int {
	return func(x, y float32, r ui.Rect) int {
		total := 0.0
		for _, p := range parts {
			total += p.v
		}
		dx, dy := float64(x-r.W/2), float64(y-r.H/2)
		d := math.Hypot(dx, dy)
		rad := float64(r.W/2 - 12)
		if total == 0 || d < rad-18 || d > rad+18 {
			return -1
		}
		ang := math.Atan2(dy, dx) + math.Pi/2
		if ang < 0 {
			ang += 2 * math.Pi
		}
		acc := 0.0
		for i, p := range parts {
			acc += 2 * math.Pi * p.v / total
			if ang <= acc {
				return i
			}
		}
		return len(parts) - 1
	}
}

// heat is posts per day, a column per week, newest at the right.
func heat(counts []int, weeks int) func(*ui.Painter, ui.Rect, int) {
	return func(p *ui.Painter, r ui.Rect, hi int) {
		cell := heatCell(r, weeks)
		for w := 0; w < weeks; w++ {
			for d := 0; d < 7; d++ {
				i := w*7 + d
				col := panel2
				if i < len(counts) {
					switch n := counts[i]; {
					case n >= 3:
						col = brand
					case n == 2:
						col = brand.Alpha(0.65)
					case n == 1:
						col = brand.Alpha(0.35)
					}
				}
				c := ui.Rect{X: r.X + float32(w)*(cell+3), Y: r.Y + float32(d)*(cell+3), W: cell, H: cell}
				p.Fill(c, col, 3)
				if i == hi {
					var o ui.Path
					o.MoveTo(c.X-1.5, c.Y-1.5).LineTo(c.X+c.W+1.5, c.Y-1.5).LineTo(c.X+c.W+1.5, c.Y+c.H+1.5).LineTo(c.X-1.5, c.Y+c.H+1.5).Close()
					p.StrokePath(&o, 1.5, ink)
				}
			}
		}
	}
}

func heatCell(r ui.Rect, weeks int) float32 { return min(r.H/7-3, r.W/float32(weeks)-3) }

func heatAt(weeks int) func(x, y float32, r ui.Rect) int {
	return func(x, y float32, r ui.Rect) int {
		step := heatCell(r, weeks) + 3
		w, d := int(x/step), int(y/step)
		if w < 0 || w >= weeks || d < 0 || d >= 7 {
			return -1
		}
		return w*7 + d
	}
}

func meter(frac float64, col s.Color) func(*ui.Painter, ui.Rect) {
	return func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, panel2, r.H/2)
		if frac > 0 {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(r.W*float32(min(frac, 1)), r.H), H: r.H}, col, r.H/2)
		}
	}
}

// thumbTile is a coloured tile with a play mark, for a post with no picture.
func thumbTile(col s.Color, video bool) func(*ui.Painter, ui.Rect) {
	return func(p *ui.Painter, r ui.Rect) {
		p.FillGradient(r, ui.LinearGradient{From: col.Alpha(0.85), To: col.Alpha(0.35), Angle: 135, Oklab: true}, 8)
		if video {
			var tri ui.Path
			tri.MoveTo(r.X+r.W*0.42, r.Y+r.H*0.33).LineTo(r.X+r.W*0.68, r.Y+r.H*0.5).LineTo(r.X+r.W*0.42, r.Y+r.H*0.67).Close()
			p.FillPath(&tri, white.Alpha(0.9))
		}
	}
}
