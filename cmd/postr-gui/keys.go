package main

import (
	"github.com/egoist/mygo/ui"
)

var focusSearch bool // Cmd+F: the queue page focuses its search as it's made

// shortcuts are the window's keys. Cmd is Ctrl on Linux. A text field
// keeps the keys it types, so Delete there deletes text.
func shortcuts(page *ui.Signal[string], rev *ui.Signal[int]) {
	digits := []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5}
	for i, p := range pages {
		if i < len(digits) {
			id := p.id
			ui.Shortcut(ui.Cmd, digits[i], func() { page.Set(id) })
		}
	}
	ui.Shortcut(ui.Cmd, ui.KeyN, func() { startDraft("") })
	ui.Shortcut(ui.Cmd, ui.KeyF, func() {
		focusSearch = true
		if page.Peek() == "queue" {
			rev.Set(rev.Peek() + 1) // remake the page so the search takes focus
		}
		page.Set("queue")
	})
	ui.Shortcut(ui.Cmd, ui.KeyR, func() { refreshNet(rev, true) })
	ui.Shortcut(ui.Cmd, ui.KeyZ, func() { undo(rev) })
	del := func() {
		if len(pickedIDs()) > 0 {
			bulkConfirm.Set(true)
		}
	}
	ui.Shortcut(0, ui.KeyDelete, del)
	ui.Shortcut(0, ui.KeyBackspace, del)
	ui.Shortcut(0, ui.KeyEscape, func() {
		switch {
		case bulkConfirm.Peek():
			bulkConfirm.Set(false)
		case len(picked) > 0:
			clearPicks()
		case homeEdit.Peek():
			homeEdit.Set(false)
		case calDay.Peek() != "":
			calDay.Set("")
		}
	})
}
