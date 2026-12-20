package ui

import (
	"fmt"
	"strings"
	"time"
)

// check runs the checks of one map node and returns the scope its keys
// start from.
func (w *tw) check(elem string, n *node, path []string, sc scope, parentOwner, key string) scope {
	if w.isBad(path) {
		return sc
	}
	switch elem {
	case "Dialog":
		ids := inputIDs(n.get("form").get("inputs"))
		for id := range stepInputs(n.get("steps")) {
			ids[id] = true
		}
		d := w.panelBase()
		d.params = true
		d.where = "a dialog"
		if len(ids) > 0 {
			d = d.withInputs(ids)
		}
		if live := liveInputs(n.get("blocks")); len(live) > 0 {
			d = d.withInputs(live)
		}
		return d
	case "Include":
		w.include(n, path, sc)
	}
	return sc
}

// panelBase is the template's panel scope without anything a block added.
func (w *tw) panelBase() scope {
	sc := scope{where: describeSlot(w.slot), object: objectSlots[w.slot], gvr: w.gvr, host: true, data: true, views: true, params: w.slot == "page"}
	if w.slot == "command" && w.tmplRoot().get("target") != nil {
		sc.object = true
	}
	if l := w.tmplRoot().get("let"); l != nil && l.kind == mapNode {
		sc = sc.withLets(keysOf(l))
	}
	return sc
}

func (w *tw) tmplRoot() *node { return w.p.files[w.tmpl.File].root }

func (w *tw) minDuration(n *node, path []string, min time.Duration, field string) {
	s, ok := n.str()
	if !ok {
		return
	}
	d, err := time.ParseDuration(s)
	if err == nil && d < min {
		w.problem(n, -1, path, 4, SeverityError, fmt.Sprintf("%s is %s; the shortest allowed is %s", field, s, min), fmt.Sprintf("write %s: %s or longer", field, shortDuration(min)))
	}
}

func shortDuration(d time.Duration) string {
	s := d.String()
	s = strings.TrimSuffix(s, "0s")
	if strings.HasSuffix(s, "m") || strings.HasSuffix(s, "h") {
		return s
	}
	return d.String()
}
