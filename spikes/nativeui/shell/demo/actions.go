package main

import (
	"fmt"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/shell"
)

// focusPanel gives a new terminal tab the keyboard once it is drawn.
func (d *demo) focusPanel(id int) {
	d.sh.Window().QueueCommand(func(w *gui.Window) { w.SetFocus(fmt.Sprintf("term:%d", id)) })
}

func (d *demo) focusSearch() {
	if lp, ok := d.sh.ActivePage().(*listPage); ok {
		d.sh.Window().SetFocus(lp.filterID())
	}
}

func (d *demo) openFile() { d.app.Toast(shell.ToastInfo, "Open file: not wired yet", "") }
func (d *demo) saveFile() { d.app.Toast(shell.ToastInfo, "Save file: not wired yet", "") }
