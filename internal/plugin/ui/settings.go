package ui

import (
	"slices"
)

// The settings slot (4.11): forms over the plugin's settings. It is about no
// cluster and no object, and does nothing but save them.

// settingsActions are what a settings template may offer beside its submit.
var settingsActions = []string{"copy", "external"}

// checkSettings reports what a settings template cannot have.
func (w *tw) checkSettings(root *node) {
	if w.slot != "settings" {
		return
	}
	for _, key := range []string{"data", "views", "dialogs"} {
		if root.has(key) {
			w.problem(root.keyNode(key), -1, []string{key}, 4, SeverityError, "a settings template has no "+key+": it shows no cluster, and does nothing but save the settings", "leave it out; read host.settings")
		}
	}
	if m := w.p.in.Manifest; m == nil || m.Permissions == nil || m.Permissions.Storage == nil || !*m.Permissions.Storage {
		w.problem(root, -1, nil, 5, SeverityError, "the settings are kept in the plugin's storage, which it does not declare", `add "storage": true to permissions in manifest.json`)
	}
}

// settingsForms are the forms of a settings template that save.
func (t *Template) settingsForms() []*pnode {
	if t.Slot != "settings" {
		return nil
	}
	var out []*pnode
	var walk func(nodes []*pnode)
	walk = func(nodes []*pnode) {
		for _, n := range nodes {
			if n == nil {
				continue
			}
			if form := n.child("form"); form != nil && form.child("submit") != nil {
				out = append(out, form)
			}
			walk(n.frag)
			for _, f := range n.f {
				walk(f.list)
				walk([]*pnode{f.node})
			}
		}
	}
	walk(t.getPlan().root.list("blocks"))
	return out
}

// SecretSettings are the settings that the plugin's settings template takes as
// sensitive: they are given to its program and to nobody else.
func (s *Set) SecretSettings() []string {
	var out []string
	if s == nil {
		return nil
	}
	for _, t := range s.Templates {
		for _, form := range t.settingsForms() {
			for _, n := range form.list("inputs") {
				if n.litBool("sensitive", false) {
					out = append(out, n.litString("id"))
				}
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// setting is the value that a settings form begins with in an input: what is
// saved, else what the settings' schema says.
func (r *formRun) setting(f *fieldRun) (any, bool) {
	h := r.ev.in.Host
	for _, from := range []map[string]any{h.Settings, h.SettingDefaults} {
		if v, ok := from[f.id]; ok {
			if v, ok := typedValue(f.n, defaultValue(f.n, v)); ok {
				return v, true
			}
		}
	}
	return nil, false
}

// savedSecret: a sensitive setting has a value that the window does not get.
func (r *formRun) savedSecret(f *fieldRun) bool {
	return r.settings && f.n.litBool("sensitive", false) && slices.Contains(r.ev.in.Host.SecretsSaved, f.id) && isEmptyValue(f.value)
}
