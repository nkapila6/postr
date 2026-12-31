package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/nkapila6/postr/internal/config"
)

// A Home block and how it sits. Sizes take 1, 2 or 3 of a row's three
// slots; "full" always gets a row to itself.
type block struct {
	ID     string `json:"id"`
	Size   string `json:"size"` // small, large, full
	Hidden bool   `json:"hidden,omitempty"`
}

type widget struct {
	name  string
	sizes []string // the sizes it can take, the first is its default
	card  bool     // drawn in a card the layout makes
	zoom  []int    // ranges it can be enlarged to, none if it can't
	unit  string
	draw  func(d snap, page *ui.Signal[string], head func())
	big   func(d snap, n int)
}

var widgets = map[string]widget{
	"summary":  {name: "Summary", sizes: []string{"full"}, draw: func(d snap, _ *ui.Signal[string], _ func()) { summaryRow(d) }},
	"accounts": {name: "Accounts", sizes: []string{"full"}, draw: func(d snap, _ *ui.Signal[string], _ func()) { accountsRow(d) }},
	"views": {name: "YouTube views", sizes: []string{"large", "small", "full"}, card: true, zoom: []int{7, 14, 28}, unit: "days",
		draw: func(d snap, _ *ui.Signal[string], head func()) { viewsBody(d, 28, 130, head) },
		big:  func(d snap, n int) { viewsBody(d, n, 360, nil) }},
	"share": {name: "Posts by account", sizes: []string{"small", "large", "full"}, card: true, zoom: []int{7, 30, 90}, unit: "days",
		draw: func(d snap, _ *ui.Signal[string], head func()) { shareBody(d, 30, 140, head) },
		big:  func(d snap, n int) { shareBody(d, n, 300, nil) }},
	"upnext": {name: "Up next", sizes: []string{"small", "large", "full"}, card: true,
		draw: func(d snap, page *ui.Signal[string], head func()) { upNextBody(d, page, 5, head) }},
	"top": {name: "Top YouTube posts", sizes: []string{"small", "large", "full"}, card: true, zoom: []int{7, 30, 90}, unit: "days",
		draw: func(d snap, _ *ui.Signal[string], head func()) { topBody(d, 30, 5, head) },
		big:  func(d snap, n int) { topBody(d, n, 15, nil) }},
	"days": {name: "Posting days", sizes: []string{"small", "large", "full"}, card: true, zoom: []int{13, 26, 52}, unit: "weeks",
		draw: func(d snap, _ *ui.Signal[string], head func()) { daysBody(d, 26, 118, head) },
		big:  func(d snap, n int) { daysBody(d, n, min(300, 7*1000/float32(n)), nil) }},
}

var defaultHome = []block{
	{"summary", "full", false}, {"accounts", "full", false},
	{"views", "large", false}, {"share", "small", false},
	{"upnext", "small", false}, {"top", "small", false}, {"days", "small", false},
}

var (
	homeEdit = ui.NewSignal(false)
	homeRev  = ui.NewSignal(0)  // bumps when the layout changes
	zoom     = ui.NewSignal("") // the block shown enlarged
	zoomN    = ui.NewSignal(1)  // index into its ranges
	layout   []block
)

func layoutPath() string {
	p, _ := config.Path("gui.json")
	return p
}

// loadLayout reads gui.json. Blocks it doesn't mention (new ones) go at the
// end; ones it names that no longer exist are dropped.
func loadLayout() []block {
	var saved struct {
		Home []block `json:"home"`
	}
	if b, err := os.ReadFile(layoutPath()); err == nil {
		json.Unmarshal(b, &saved)
	}
	var out []block
	seen := map[string]bool{}
	for _, b := range saved.Home {
		w, ok := widgets[b.ID]
		if !ok || seen[b.ID] {
			continue
		}
		if !slices.Contains(w.sizes, b.Size) {
			b.Size = w.sizes[0]
		}
		seen[b.ID] = true
		out = append(out, b)
	}
	for _, b := range defaultHome {
		if !seen[b.ID] {
			out = append(out, b)
		}
	}
	return out
}

func saveLayout() {
	b, _ := json.MarshalIndent(map[string]any{"home": layout}, "", "  ")
	if err := os.WriteFile(layoutPath(), append(b, '\n'), 0o600); err != nil {
		flash.Set("couldn't save the layout: " + err.Error())
	}
	homeRev.Set(homeRev.Peek() + 1)
}

func slots(size string) int {
	switch size {
	case "large":
		return 2
	case "full":
		return 3
	}
	return 1
}

// packRows puts the visible blocks into rows of three slots, in order.
func packRows(bs []block) [][]block {
	var rows [][]block
	used := 3
	for _, b := range bs {
		if b.Hidden {
			continue
		}
		n := slots(b.Size)
		if used+n > 3 {
			rows = append(rows, nil)
			used = 0
		}
		rows[len(rows)-1] = append(rows[len(rows)-1], b)
		used += n
	}
	return rows
}

// dragBlock is a Home block being moved in edit mode.
type dragBlock struct{ id string }

func moveBlock(id, before string) {
	i := slices.IndexFunc(layout, func(b block) bool { return b.ID == id })
	if i < 0 || id == before {
		return
	}
	b := layout[i]
	layout = slices.Delete(layout, i, i+1)
	j := slices.IndexFunc(layout, func(b block) bool { return b.ID == before })
	if j < 0 {
		j = len(layout)
	}
	layout = slices.Insert(layout, j, b)
	saveLayout()
}

func homeLayout(d snap, page *ui.Signal[string]) {
	if layout == nil {
		layout = loadLayout()
	}
	ui.DynamicOn(func() string { return fmt.Sprint(homeRev.Get(), homeEdit.Get()) }, func(string) {
		editing := homeEdit.Peek()
		ui.Row().Style(rowS).Children(func() {
			if editing {
				ui.Text("Drag a block by its handle to move it. Sizes and hiding stick, in ~/.config/postr/gui.json.").Style(small)
			}
			ui.Spacer()
			flashLine(curRev)
			if editing {
				btn("Reset", false, func() { layout = slices.Clone(defaultHome); saveLayout() })
				btn("Done", true, func() { homeEdit.Set(false) })
			} else {
				ui.Text("Edit layout").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(sub), s.Cursor(s.CursorPointer), s.Hover(s.TextColor(ink))).
					Label("Edit layout").Focusable().OnClick(func() { homeEdit.Set(true) })
			}
		})
		for _, row := range packRows(layout) {
			ui.Row().Style(s.Gap(14), s.Align(s.Stretch)).Children(func() {
				for _, b := range row {
					drawBlock(d, page, b, editing)
				}
			})
		}
		if editing {
			var hidden []block
			for _, b := range layout {
				if b.Hidden {
					hidden = append(hidden, b)
				}
			}
			if len(hidden) > 0 {
				ui.Row().Style(rowS, s.Gap(8), s.Padding(10, 14), s.Radius(12), s.BorderWidth(1), s.BorderColor(line)).Children(func() {
					ui.Text("Hidden").Style(label)
					for _, b := range hidden {
						id := b.ID
						btn("+ "+widgets[id].name, false, func() { setBlock(id, func(b *block) { b.Hidden = false }) })
					}
				})
			}
		}
	})
	zoomDialog(d)
}

func setBlock(id string, fn func(*block)) {
	for i := range layout {
		if layout[i].ID == id {
			fn(&layout[i])
		}
	}
	saveLayout()
}

func drawBlock(d snap, page *ui.Signal[string], b block, editing bool) {
	w := widgets[b.ID]
	grow := float32(slots(b.Size))
	if b.Size == "large" {
		grow = 2.2 // a touch wider than two cards plus their gap looks right
	}
	var head func()
	if w.zoom != nil && !editing {
		id := b.ID
		head = func() {
			ui.Box().Style(s.Padding(3), s.Radius(6), s.Cursor(s.CursorPointer), s.Hover(s.Background(panel2))).
				Label("Enlarge " + w.name).Tooltip("enlarge").Focusable().
				OnClick(func() { zoomN.Set(len(w.zoom) - 1); zoom.Set(id) }).
				Children(func() { ui.Icon(icExpand).Style(s.Width(13), s.Height(13), s.TextColor(faint)) })
		}
	}
	over := ui.NewSignal(false)
	box := ui.Column().Style(s.Grow(grow), s.Basis(0), s.MinWidth(0), s.Gap(10))
	if w.card {
		box.Style(cardS, s.Grow(grow), s.Basis(0), s.MinWidth(0))
	}
	if editing {
		box.Style(s.Dynamic(func() s.Attr {
			if over.Get() {
				return s.Of(s.BorderWidth(2), s.BorderColor(brand))
			}
			return s.Of(s.BorderWidth(1), s.BorderColor(brand.Alpha(0.35)))
		}), s.Radius(14), s.Padding(10, 12)).
			OnDragOver(func(_ dragBlock, in bool) { over.Set(in) }).
			OnDrop(func(x dragBlock, _ ui.Point) { over.Set(false); moveBlock(x.id, b.ID) })
	}
	box.Children(func() {
		if editing {
			editBar(b, w)
		}
		w.draw(d, page, head)
	})
}

func editBar(b block, w widget) {
	id := b.ID
	ui.Row().Style(rowS, s.Gap(6), s.Padding(0, 0, 6, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(line)).Children(func() {
		ui.Row().Style(rowS, s.Gap(6), s.Padding(3, 6), s.Radius(6), s.Cursor(s.CursorGrab), s.Hover(s.Background(panel2))).
			Label("move "+id).Drag(dragBlock{id}).DragStartDistance(4).
			DragLook(s.Opacity(0.9), s.Background(panel), s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.35)})).
			Children(func() {
				ui.Icon(icGrip).Style(s.Width(13), s.Height(13), s.TextColor(sub))
				ui.Text(w.name).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(ink))
			})
		ui.Spacer()
		if len(w.sizes) > 1 {
			next := w.sizes[(slices.Index(w.sizes, b.Size)+1)%len(w.sizes)]
			btn(map[string]string{"small": "Small", "large": "Large", "full": "Full width"}[b.Size], false, func() {
				setBlock(id, func(b *block) { b.Size = next })
			}).Tooltip("change size")
		}
		btn("Hide", false, func() { setBlock(id, func(b *block) { b.Hidden = true }) })
	})
}

// zoomDialog shows a block big, with its range.
func zoomDialog(d snap) {
	ui.DialogFor(zoom, func(id string, panel ui.Element) {
		w := widgets[id]
		panel.Label(w.name).Style(s.Width(1040))
		var names []string
		for _, n := range w.zoom {
			names = append(names, itoa(n)+" "+w.unit)
		}
		ui.Row().Style(rowS, s.Gap(10)).Children(func() {
			ui.Text(w.name).Style(s.FontSize(17), s.FontWeight(s.Semibold), s.TextColor(ink))
			ui.Spacer()
			ui.Segmented(zoomN, names...).Style(s.Width(s.MaxContent))
			btn("Close", false, func() { zoom.Set("") })
		})
		ui.Dynamic(func() {
			i := zoomN.Get()
			ui.Column().Style(s.Gap(10), s.Padding(8, 0, 0, 0)).Children(func() { w.big(d, w.zoom[min(i, len(w.zoom)-1)]) })
		})
	})
}
