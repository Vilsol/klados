// Package plugins is what the window knows of the plugins, without drawing it:
// what each adds in which slot, and the page that manages them
// (docs/NATIVE_PORT_PLAN.md, N7.6 and N7.13).
package plugins

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/builtin"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// The slots of templates (docs/PLUGIN_UI.md, 4.11).
const (
	DetailTab     = "detailTab"
	OverviewField = "overviewField"
	ListColumn    = "listColumn"
	ContextMenu   = "contextMenu"
	ObjectAction  = "objectAction"
	Command       = "command"
	SidebarEntry  = "sidebarEntry"
	Page          = "page"
	HeaderWidget  = "headerWidget"
	StatusBar     = "statusBar"
	OverviewCard  = "overviewCard"
	ListBanner    = "listBanner"
	CreateForm    = "createForm"
	Settings      = "settings"
)

// Entry is a template of a plugin that runs.
type Entry struct {
	Plugin string
	ui.Slot
}

// Key tells it from every other one.
func (e Entry) Key() string { return e.Plugin + "/" + e.Slot.Slot + "/" + e.ID + "/" + e.GVR }

// Mark says whose it is, which nothing that a plugin says may leave open.
func Mark(name string) string { return "From the plugin " + name }

// Store follows the plugins, for as long as its ctx. It belongs to the UI
// goroutine.
type Store struct {
	// Now is all that is known, which is nothing until Known.
	Now   backend.Plugins
	Known bool

	entries []Entry
}

// Follow keeps a Store up to date. changed runs after each change.
func Follow(ctx context.Context, b backend.Backend, changed func()) *Store {
	s := &Store{}
	b.WatchPlugins(ctx, func(now backend.Plugins) {
		s.Now, s.Known, s.entries = now, true, entries(now.List)
		changed()
	})
	return s
}

// entries are those of the plugins that run, also of one that is just being
// loaded anew: it has the status that it had.
func entries(list []plugin.PluginInfo) []Entry {
	var out []Entry
	for _, p := range list {
		if p.Status != string(plugin.StatusActive) || p.UI == nil {
			continue
		}
		for _, s := range p.UI.Slots {
			out = append(out, Entry{Plugin: p.Name, Slot: s})
		}
	}
	slices.SortStableFunc(out, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(a.Order, b.Order), cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// In are the entries of a slot in their order, for a kind if gvr is not "".
func (s *Store) In(slot, gvr string) []Entry {
	var out []Entry
	for _, e := range s.entries {
		if e.Slot.Slot == slot && (gvr == "" || e.GVR == gvr || e.GVR == "*") {
			out = append(out, e)
		}
	}
	return out
}

// Columns are those that plugins add to the lists of a kind.
func (s *Store) Columns(gvr string) []panelview.PluginColumn {
	var out []panelview.PluginColumn
	for _, e := range s.In(ListColumn, gvr) {
		if e.Column != nil && e.Column.Cell != nil {
			out = append(out, panelview.NewPluginColumn(e.Plugin, e.Plugin+"/"+e.ID, e.Column))
		}
	}
	return out
}

// Find is one of them, or of klados' own.
func (s *Store) Find(name, slot, id string) (Entry, bool) {
	if name == ui.App {
		for _, own := range builtin.Set().Slots {
			if own.Slot == slot && own.ID == id {
				return Entry{name, own}, true
			}
		}
		return Entry{}, false
	}
	i := slices.IndexFunc(s.entries, func(e Entry) bool { return e.Plugin == name && e.Slot.Slot == slot && e.ID == id })
	if i < 0 {
		return Entry{}, false
	}
	return s.entries[i], true
}

// Has says whether the entry is still there, as it was.
func (s *Store) Has(e Entry) bool {
	now, ok := s.Find(e.Plugin, e.Slot.Slot, e.ID)
	return ok && now.GVR == e.GVR
}

// Plugin is an installed plugin.
func (s *Store) Plugin(name string) (plugin.PluginInfo, bool) {
	i := slices.IndexFunc(s.Now.List, func(p plugin.PluginInfo) bool { return p.Name == name })
	if i < 0 {
		return plugin.PluginInfo{}, false
	}
	return s.Now.List[i], true
}

// lately is how long an operation that ended stays in sight.
const lately = 10 * time.Second

// Operations are those of a plugin, "" for all, that the window shows by itself:
// what runs, and what ended a moment ago, but for those in seen.
func (s *Store) Operations(now time.Time, seen map[string]bool) (out []services.Operation, wake time.Duration) {
	for _, op := range s.Now.Operations {
		if seen[op.ID] {
			continue
		}
		if op.Status != services.ActionRunning {
			left := lately - now.Sub(op.Ended)
			// What did not go well stays until somebody has seen it.
			if op.Status == services.ActionDone && left <= 0 {
				continue
			}
			if op.Status == services.ActionDone && (wake == 0 || left < wake) {
				wake = left
			}
		}
		out = append(out, op)
	}
	return out, wake
}
