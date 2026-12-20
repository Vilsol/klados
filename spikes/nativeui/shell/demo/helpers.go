package main

import "github.com/go-gui-org/go-gui/gui"

func (d *demo) button(id, label, tip string, run func()) gui.View {
	return d.sh.Button(id, label, tip, run)
}
func (d *demo) muted(s string) gui.View              { return d.sh.Muted(s) }
func (d *demo) title(s string) gui.View              { return d.sh.Title(s) }
func (d *demo) kv(k, v string) gui.View              { return d.sh.KV(k, v) }
func (d *demo) badge(s string, c gui.Color) gui.View { return d.sh.Badge(s, c) }
