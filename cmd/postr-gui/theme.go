package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func ld(light, dark string) s.Color { return s.LightDark(s.Hex(light), s.Hex(dark)) }

var (
	bg     = ld("#f6f5f2", "#0c0d10")
	panel  = ld("#ffffff", "#15171c")
	panel2 = ld("#f0efeb", "#1b1e24")
	tipBg  = ld("#ffffff", "#20242b")
	sideBg = ld("#ebe9e3", "#08090c")
	line   = ld("#e4e2dc", "#252830")
	ink    = ld("#16181d", "#eceef2")
	sub    = ld("#6b6f7a", "#8d93a1")
	faint  = ld("#a4a7b0", "#555b68")
	good   = ld("#15803d", "#4ade80")
	goodBg = ld("#dcfce7", "#12291b")
	bad    = ld("#b91c1c", "#f87171")
	badBg  = ld("#fee2e2", "#2c1414")
	warn   = ld("#b45309", "#f5b83d")
	warnBg = ld("#fef3c7", "#2b2210")
	brand  = s.Hex("#4f46e5")
	white  = s.Hex("#ffffff")
	green  = s.Hex("#22c55e")
)

// one colour per account, in the order they're listed, like the TUI
var acctPalette = []s.Color{
	s.Hex("#a78bfa"), s.Hex("#2dd4bf"), s.Hex("#f5b83d"), s.Hex("#60a5fa"),
	s.Hex("#f472b6"), s.Hex("#fb7185"), s.Hex("#4ade80"), s.Hex("#fb923c"),
}

var (
	cardS  = s.Of(s.Background(panel), s.Radius(14), s.BorderWidth(1), s.BorderColor(line), s.Padding(16, 18), s.Gap(10))
	label  = s.Of(s.FontSize(12), s.TextColor(sub), s.FontWeight(s.Medium))
	bigNum = s.Of(s.FontSize(26), s.FontWeight(s.Semibold), s.TextColor(ink), s.LetterSpacing(-0.5))
	small  = s.Of(s.FontSize(12), s.TextColor(sub))
	tiny   = s.Of(s.FontSize(11), s.TextColor(faint))
	body   = s.Of(s.FontSize(12.5), s.TextColor(ink))
	h2     = s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(ink))
	rowS   = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8))
)

func card(grow float32, fn func()) ui.Element {
	return ui.Column().Style(cardS, s.Grow(grow), s.Basis(0)).Children(fn)
}

func dot(col s.Color, size float32) {
	ui.Box().Style(s.Width(size), s.Height(size), s.Radius(size/2), s.Background(col))
}

func chip(text string, fg, bgc s.Color) {
	ui.Text(text).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(fg), s.Background(bgc), s.Padding(2, 7), s.Radius(6), s.NoWrap(true))
}

func cardHead(title, note string) { cardHeadX(title, note, nil) }

// cardHeadX ends with extra, the Home layout's buttons.
func cardHeadX(title, note string, extra func()) {
	ui.Row().Style(rowS).Children(func() {
		ui.Text(title).Style(h2)
		ui.Spacer()
		ui.Text(note).Style(small)
		if extra != nil {
			extra()
		}
	})
}

// btn is a quiet button; primary fills it with the brand colour.
func btn(text string, primary bool, onClick func()) ui.Element {
	st := s.Of(rowS, s.Padding(6, 12), s.Radius(8), s.BorderWidth(1), s.BorderColor(line), s.Background(panel), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(panel2)))
	fg := ink
	if primary {
		st = s.Of(st, s.Background(brand), s.BorderColor(brand), s.Hover(s.Background(s.Hex("#4338ca"))))
		fg = white
	}
	return ui.Row().Style(st).Label(text).Focusable().OnClick(onClick).Children(func() {
		ui.Text(text).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(fg), s.NoWrap(true))
	})
}

func empty(text string) {
	ui.Column().Style(s.Padding(28, 0), s.Align(s.Center)).Children(func() {
		ui.Text(text).Style(small)
	})
}

func svg(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

var (
	icHome    = svg(`<path d="M4 11l8-7 8 7v8a1 1 0 0 1-1 1h-4v-6H9v6H5a1 1 0 0 1-1-1z"/>`)
	icQueue   = svg(`<path d="M4 6h16M4 12h16M4 18h10"/>`)
	icCal     = svg(`<rect x="3" y="5" width="18" height="16" rx="2"/><path d="M16 3v4M8 3v4M3 11h18"/>`)
	icUser    = svg(`<circle cx="12" cy="8" r="4"/><path d="M4 21a8 8 0 0 1 16 0"/>`)
	icGear    = svg(`<circle cx="12" cy="12" r="3"/><path d="M12 2v3M12 19v3M2 12h3M19 12h3M5 5l2 2M17 17l2 2M5 19l2-2M17 7l2-2"/>`)
	icRefresh = svg(`<path d="M20 11a8 8 0 1 0-2.3 5.7M20 4v7h-7"/>`)
	icLeft    = svg(`<path d="M15 6l-6 6 6 6"/>`)
	icRight   = svg(`<path d="M9 6l6 6-6 6"/>`)
	icExpand  = svg(`<path d="M14 4h6v6M10 20H4v-6M20 4l-7 7M4 20l7-7"/>`)
	icGrip    = svg(`<circle cx="9" cy="6" r="1"/><circle cx="15" cy="6" r="1"/><circle cx="9" cy="12" r="1"/><circle cx="15" cy="12" r="1"/><circle cx="9" cy="18" r="1"/><circle cx="15" cy="18" r="1"/>`)
)
