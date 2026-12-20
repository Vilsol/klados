package main

import (
	"fmt"
	"sync/atomic"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/spikes/nativeui/shell"
	"github.com/Vilsol/klados/spikes/nativeui/terminal"
	"github.com/Vilsol/klados/spikes/nativeui/terminal/demo/kconn"
	tgui "github.com/Vilsol/klados/spikes/nativeui/terminal/gogui"
	"github.com/Vilsol/klados/spikes/nativeui/terminal/logview"
)

// termPage is the terminal spike's widget in a panel tab: a shell in the
// pod through klados' exec path (kconn, the fake cluster's podstreams).
type termPage struct {
	term  *terminal.Terminal
	tw    *tgui.Terminal
	exec  *kconn.Exec
	ended atomic.Bool
}

func newTermPage(d *demo, t shell.PanelTab) *termPage {
	p := &termPage{}
	p.term = terminal.New(terminal.Options{Cols: 120, Rows: 30, Reply: func(b []byte) {
		if p.exec != nil {
			p.exec.Write(b)
		}
	}})
	p.tw = tgui.New(p.term, tgui.Options{
		ID:          fmt.Sprintf("term:%d", t.ID),
		CursorBlink: true,
		FontSize:    float32(d.app.TerminalFontSize),
		Input: func(b []byte) {
			if p.exec != nil {
				p.exec.Write(b)
			}
		},
		OnResize: func(cols, rows int) {
			if p.exec != nil {
				p.exec.Resize(cols, rows)
			}
		},
		OnOpenLink: func(uri string) { d.app.Toast(shell.ToastInfo, "Link", uri) },
	})
	ex, err := kconn.OpenExec(d.kdeps(), t.Context, t.Namespace, t.Name, firstNonEmpty(t.Container, "app"), d.shellName, func(b []byte) {
		p.term.Write(b)
		p.tw.Wake()
	}, func() {
		p.ended.Store(true)
		p.term.WriteString("\r\n\x1b[2m[session ended]\x1b[0m\r\n")
		p.tw.Wake()
	})
	if err != nil {
		p.term.WriteString("exec failed: " + err.Error() + "\r\n")
		return p
	}
	p.exec = ex
	cols, rows := p.term.Size()
	ex.Resize(cols, rows)
	return p
}

func (p *termPage) View(w *gui.Window) gui.View { return p.tw.View(w) }

func (p *termPage) Close() {
	if p.exec != nil {
		p.exec.Close()
	}
}

// logsPage is the terminal spike's log view in a panel tab, following
// the pod's logs through klados' log path.
type logsPage struct {
	store *logview.Store
	lv    *tgui.LogView
	logs  *kconn.Logs
	err   string
}

func newLogsPage(d *demo, t shell.PanelTab) *logsPage {
	p := &logsPage{store: logview.NewStore(2_000_000, true)}
	p.lv = tgui.NewLogView(logview.NewView(p.store), fmt.Sprintf("logs:%d", t.ID), float32(d.app.TerminalFontSize))
	l, err := kconn.OpenLogs(d.kdeps(), t.Context, t.Namespace, t.Name, logs.LogOptions{Follow: true, Timestamps: true}, func(b []byte) {
		p.store.Append(b)
		p.lv.Wake()
	}, func() { p.store.Flush(); p.lv.Wake() })
	if err != nil {
		p.err = err.Error()
		return p
	}
	p.logs = l
	return p
}

func (p *logsPage) View(w *gui.Window) gui.View { return p.lv.View(w) }

func (p *logsPage) Close() {
	if p.logs != nil {
		p.logs.Close()
	}
}
