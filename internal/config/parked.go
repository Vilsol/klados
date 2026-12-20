package config

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/Vilsol/klados/internal/statefile"
	"github.com/Vilsol/slox"
)

// Parked state is per-context state kept under a context name, in
// LegacyContexts: a file from before context ids kept it under a name, and
// either no loaded context had the name or a listed file that did not load
// came before its first definer (a held name, HeldContextNames). It applies
// to no context; the one exception is the read-only guard of a held name
// (HeldReadOnly). It leaves the park only by MergeParked or DiscardParked.

// Park parks the state stored under names in the per-context maps and the
// startup cluster, keys that are no context id (an interrupted start, a
// file an older build wrote, a copy restored from a backup), and holds the
// names, in one write.
func (c *Config) Park(names []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.SchemaVersion != CurrentSchemaVersion || len(names) == 0 {
		return nil
	}
	park := map[string]bool{}
	held := slices.Clone(c.HeldContextNames)
	for _, n := range names {
		park[n] = true
		if !slices.Contains(held, n) {
			held = append(held, n)
		}
	}
	obj, err := c.objectLocked()
	if err != nil {
		return err
	}
	_, kept := moveContextKeys(obj, nil, func(k string) bool { return !park[k] })
	if kept == 0 && len(held) == len(c.HeldContextNames) {
		return nil
	}
	slices.Sort(held)
	setJSON(obj, "heldContextNames", held)
	return c.writeObjectLocked(obj)
}

// HeldReadOnly reports whether name is held and its parked settings resolve
// to read-only, as the build before context ids resolved them: their own
// flag, else the global one. Every loaded context of that name is then
// read-only (services.AppService.ReadOnly).
func (c *Config) HeldReadOnly(name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Contains(c.HeldContextNames, name) {
		return false
	}
	if l := c.LegacyContexts[name]; l != nil && len(l.Cluster) > 0 {
		var p ClusterPrefs
		if json.Unmarshal(l.Cluster, &p) == nil && p.ReadOnly != nil {
			return *p.ReadOnly
		}
	}
	return c.ReadOnly
}

// MergeParked merges what is parked under name into the context id's own
// settings, conservatively: the context's own values win field by field,
// the parked ones fill only what it has not set, read-only is the more
// protective of the two, saved port-forwards join disabled, and the startup
// cluster does not carry over. The name is no longer parked or held. When
// the file cannot be written nothing changes, in memory either.
func (c *Config) MergeParked(name, id string) error {
	return c.changeParked(name, "merged into "+id, func(obj *statefile.Object, entry *statefile.Object) {
		for _, m := range contextMaps {
			v, ok := entry.Get(m.legacy)
			if !ok {
				continue
			}
			target := subObject(obj, m.field)
			own, _ := target.Get(id)
			target.Set(id, mergeMember(m.legacy, own, v, c.ReadOnly, true))
			setJSON(obj, m.field, target)
		}
	})
}

// DiscardParked deletes what is parked under name and ends its hold.
func (c *Config) DiscardParked(name string) error {
	return c.changeParked(name, "discarded", func(*statefile.Object, *statefile.Object) {})
}

// Unhold ends the hold of name and leaves what is parked under it parked:
// no file defines the name any more, so nothing is in doubt.
func (c *Config) Unhold(name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Contains(c.HeldContextNames, name) {
		return nil
	}
	obj, err := c.objectLocked()
	if err != nil {
		return err
	}
	setHeld(obj, slices.DeleteFunc(slices.Clone(c.HeldContextNames), func(n string) bool { return n == name }))
	return c.writeObjectLocked(obj)
}

// changeParked takes name's parked entry out of the park, after apply has
// put it where it goes, and ends the name's hold.
func (c *Config) changeParked(name, what string, apply func(obj, entry *statefile.Object)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	held := slices.Contains(c.HeldContextNames, name)
	if c.SchemaVersion != CurrentSchemaVersion || (c.LegacyContexts[name] == nil && !held) {
		return nil
	}
	prev, err := c.currentLocked()
	if err != nil {
		return err
	}
	obj, err := statefile.ParseObject(prev)
	if err != nil {
		return err
	}
	legacy := subObject(obj, "legacyContexts")
	if raw, ok := legacy.Get(name); ok {
		entry, err := statefile.ParseObject(raw)
		if err != nil {
			entry = statefile.NewObject()
		}
		apply(obj, entry)
		legacy.Delete(name)
		if legacy.Len() == 0 {
			obj.Delete("legacyContexts")
		} else {
			setJSON(obj, "legacyContexts", legacy)
		}
	}
	setHeld(obj, slices.DeleteFunc(slices.Clone(c.HeldContextNames), func(n string) bool { return n == name }))
	if err := c.writeObjectLocked(obj); err != nil {
		_ = c.replaceLocked(prev)
		slox.Warn(context.Background(), "config: parked context settings not changed: the file cannot be written", "path", c.path, "context", name, "error", err)
		return err
	}
	slox.Info(context.Background(), "config: parked context settings "+what, "path", c.path, "context", name)
	return nil
}

func setHeld(obj *statefile.Object, held []string) {
	if len(held) == 0 {
		obj.Delete("heldContextNames")
	} else {
		setJSON(obj, "heldContextNames", held)
	}
}

// ParkedSettings is what is parked under a name, for the kubeconfig issues
// panel: the kinds of settings and counts, never their values.
type ParkedSettings struct {
	// Settings are the cluster settings kept (readOnly, displayName, ...).
	Settings       []string `json:"settings,omitempty"`
	PrometheusURL  bool     `json:"prometheusUrl,omitempty"`
	Forwards       int      `json:"forwards,omitempty"`
	StartupCluster bool     `json:"startupCluster,omitempty"`
}

// ParkedNames lists the names with parked settings or a hold.
func (c *Config) ParkedNames() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	names := slices.Clone(c.HeldContextNames)
	for n := range c.LegacyContexts {
		names = append(names, n)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// Parked describes what is parked under name.
func (c *Config) Parked(name string) ParkedSettings {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out ParkedSettings
	l := c.LegacyContexts[name]
	if l == nil {
		return out
	}
	if o, err := statefile.ParseObject(l.Cluster); err == nil {
		out.Settings = o.Keys()
		slices.Sort(out.Settings)
	}
	var m MetricsConfig
	out.PrometheusURL = json.Unmarshal(l.Metrics, &m) == nil && m.PrometheusURL != ""
	var fwds []json.RawMessage
	if json.Unmarshal(l.PortForwards, &fwds) == nil {
		out.Forwards = len(fwds)
	}
	out.StartupCluster = l.StartupCluster
	return out
}

// mergeMember merges a parked member of a legacy entry (key: cluster,
// metrics, portForwards, startupCluster) into own, which wins field by
// field at any depth of objects; parked fills what own has not set. For
// cluster settings read-only is the more protective of the two, global
// being the global setting either follows while it sets none. disable
// turns the parked port-forwards off.
func mergeMember(key string, own, parked json.RawMessage, global, disable bool) json.RawMessage {
	switch key {
	case "portForwards":
		return mergeForwards(own, parked, disable)
	case "startupCluster":
		return json.RawMessage("true")
	}
	p, err := statefile.ParseObject(parked)
	if err != nil {
		if len(own) > 0 {
			return own
		}
		return parked
	}
	o := statefile.NewObject()
	if len(own) > 0 && string(own) != "null" {
		if o, err = statefile.ParseObject(own); err != nil {
			return own
		}
	}
	if key == "cluster" {
		pro, oro := flag(p, "readOnly"), flag(o, "readOnly")
		p.Delete("readOnly")
		if (isTrue(pro) && !isTrue(oro)) || (pro == nil && global && oro != nil && !*oro) {
			setJSON(o, "readOnly", true)
		}
	}
	fillMissing(o, p)
	return mustJSON(o)
}

// fillMissing sets in o every member of p that o has not set, and fills
// members that are objects on both sides the same way.
func fillMissing(o, p *statefile.Object) {
	for _, k := range p.Keys() {
		pv, _ := p.Get(k)
		ov, ok := o.Get(k)
		if !ok || string(ov) == "null" {
			o.Set(k, pv)
			continue
		}
		oo, err1 := statefile.ParseObject(ov)
		po, err2 := statefile.ParseObject(pv)
		if err1 == nil && err2 == nil {
			fillMissing(oo, po)
			setJSON(o, k, oo)
		}
	}
}

// mergeForwards is own's saved port-forwards and then each parked one own
// has none with the same id of, disabled when disable says so.
func mergeForwards(own, parked json.RawMessage, disable bool) json.RawMessage {
	var mine, theirs []json.RawMessage
	_ = json.Unmarshal(own, &mine)
	if json.Unmarshal(parked, &theirs) != nil {
		if len(own) > 0 {
			return own
		}
		return parked
	}
	ids := map[string]bool{}
	for _, raw := range mine {
		var f struct{ ID string }
		if json.Unmarshal(raw, &f) == nil && f.ID != "" {
			ids[f.ID] = true
		}
	}
	out := slices.Clone(mine)
	if out == nil {
		out = []json.RawMessage{}
	}
	for _, raw := range theirs {
		fwd, err := statefile.ParseObject(raw)
		if err != nil {
			continue
		}
		var f struct{ ID string }
		if json.Unmarshal(raw, &f) == nil && f.ID != "" && ids[f.ID] {
			continue
		}
		if disable {
			setJSON(fwd, "enabled", false)
		}
		out = append(out, mustJSON(fwd))
	}
	return mustJSON(out)
}

func flag(o *statefile.Object, key string) *bool {
	raw, ok := o.Get(key)
	if !ok {
		return nil
	}
	var b *bool
	if json.Unmarshal(raw, &b) != nil {
		return nil
	}
	return b
}

func isTrue(b *bool) bool { return b != nil && *b }
