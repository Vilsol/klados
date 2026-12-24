package config

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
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

// HeldContext is what a held name's state is known to belong to.
type HeldContext struct {
	// ID is the context the state belongs to, as recorded when the name was
	// parked; empty when that is not known (any more).
	ID string `json:"id,omitempty"`
	// Doubt are the files (canonical paths) listed before ID's file that did
	// not load and that the id memory knew nothing of: any may define the
	// name and be its owner. One leaves when it loads without the name.
	Doubt []string `json:"doubt,omitempty"`
	// Contested are doubtful files that loaded defining the name: the state
	// may be theirs, so only the user decides.
	Contested []string `json:"contested,omitempty"`
}

// Settled reports whether the state's context is known and nothing is in
// doubt: the hold may end by merging into ID.
func (h HeldContext) Settled() bool {
	return h.ID != "" && len(h.Doubt) == 0 && len(h.Contested) == 0
}

// ParkedOutcome is a merge into a context (Into) or a discard, decided and
// done in config.json, whose session.json part is still to do.
type ParkedOutcome struct {
	Into    string `json:"into,omitempty"`
	Discard bool   `json:"discard,omitempty"`
}

// Park parks the state stored under names in the per-context maps and the
// startup cluster, keys that are no context id (an interrupted start, a
// file an older build wrote, a copy restored from a backup), in one write.
// A name in held is held, recording its HeldContext unless it has one.
func (c *Config) Park(names []string, held map[string]HeldContext) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.SchemaVersion != CurrentSchemaVersion || len(names)+len(held) == 0 {
		return nil
	}
	park := map[string]bool{}
	for _, n := range names {
		park[n] = true
	}
	list := slices.Clone(c.HeldContextNames)
	records := map[string]*HeldContext{}
	maps.Copy(records, c.HeldContexts)
	for n, rec := range held {
		if !slices.Contains(list, n) {
			list = append(list, n)
		}
		if records[n] == nil {
			records[n] = &rec
		}
	}
	obj, err := c.objectLocked()
	if err != nil {
		return err
	}
	_, kept := moveContextKeys(obj, nil, func(k string) bool { return !park[k] }, c.ReadOnly)
	if kept == 0 && len(list) == len(c.HeldContextNames) && len(records) == len(c.HeldContexts) {
		return nil
	}
	slices.Sort(list)
	setHeld(obj, list, records)
	return c.writeObjectLocked(obj)
}

// Held is held name's record, and whether one was ever recorded (a held
// name of an earlier build has none).
func (c *Config) Held(name string) (HeldContext, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.HeldContexts[name]; r != nil && slices.Contains(c.HeldContextNames, name) {
		return *r, true
	}
	return HeldContext{}, false
}

// SetHeld records what a held name's state is known to belong to.
func (c *Config) SetHeld(name string, rec HeldContext) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Contains(c.HeldContextNames, name) {
		return nil
	}
	obj, err := c.objectLocked()
	if err != nil {
		return err
	}
	records := maps.Clone(c.HeldContexts)
	if records == nil {
		records = map[string]*HeldContext{}
	}
	records[name] = &rec
	setHeld(obj, c.HeldContextNames, records)
	return c.writeObjectLocked(obj)
}

// Outcomes lists the merges and discards whose session.json part is to do.
func (c *Config) Outcomes() map[string]ParkedOutcome {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]ParkedOutcome{}
	for n, o := range c.ParkedOutcomes {
		if o != nil {
			out[n] = *o
		}
	}
	return out
}

// ClearOutcome forgets name's outcome once session.json has its part.
func (c *Config) ClearOutcome(name string) error {
	return c.changeObject(func(obj *statefile.Object) bool {
		outcomes := subObject(obj, "parkedOutcomes")
		if _, ok := outcomes.Get(name); !ok {
			return false
		}
		outcomes.Delete(name)
		setOrDelete(obj, "parkedOutcomes", outcomes)
		return true
	})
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
// protective of the two, saved port-forwards join disabled, and neither the
// startup cluster nor skipped TLS verification carries over. The name is no longer parked or held, and an
// outcome records the merge for session.json (ClearOutcome), in the same
// write. When the file cannot be written nothing changes, in memory either.
func (c *Config) MergeParked(name, id string) error {
	return c.inLayers(func(c *Config) error { return c.mergeParked(name, id) })
}

func (c *Config) mergeParked(name, id string) error {
	return c.changeParked(name, ParkedOutcome{Into: id}, func(obj *statefile.Object, entry *statefile.Object) {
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

// DiscardParked deletes what is parked under name and ends its hold, with
// an outcome for session.json.
func (c *Config) DiscardParked(name string) error {
	return c.inLayers(func(c *Config) error {
		return c.changeParked(name, ParkedOutcome{Discard: true}, func(*statefile.Object, *statefile.Object) {})
	})
}

// inLayers does the same with what an Overlay over c takes for config.json.
func (c *Config) inLayers(change func(*Config) error) error {
	if err := change(c); err != nil {
		return err
	}
	c.mu.Lock()
	l := c.layers
	c.mu.Unlock()
	if l == nil {
		return nil
	}
	return l.changeFile(change)
}

// Detached reports whether changes never leave this process (LoadDetached).
func (c *Config) Detached() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.detached && c.theirs == nil
}

// ParkedMark tells what is parked under name from what may be parked there later.
func (c *Config) ParkedMark(name string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, _ := json.Marshal(c.LegacyContexts[name])
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// changeParked takes name's parked entry out of the park, after apply has
// put it where it goes, ends the name's hold and records the outcome.
func (c *Config) changeParked(name string, outcome ParkedOutcome, apply func(obj, entry *statefile.Object)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.SchemaVersion != CurrentSchemaVersion {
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
		setOrDelete(obj, "legacyContexts", legacy)
	}
	records := maps.Clone(c.HeldContexts)
	delete(records, name)
	setHeld(obj, slices.DeleteFunc(slices.Clone(c.HeldContextNames), func(n string) bool { return n == name }), records)
	outcomes := subObject(obj, "parkedOutcomes")
	setJSON(outcomes, name, outcome)
	setJSON(obj, "parkedOutcomes", outcomes)
	if err := c.writeObjectLocked(obj); err != nil {
		_ = c.replaceLocked(prev)
		slox.Warn(context.Background(), "config: parked context settings not changed: the file cannot be written", "path", c.path, "context", name, "error", err)
		return err
	}
	slox.Info(context.Background(), "config: parked context settings left the park", "path", c.path, "context", name, "into", outcome.Into, "discarded", outcome.Discard)
	return nil
}

// changeObject applies change to the file as an object and saves it when
// change says it changed something.
func (c *Config) changeObject(change func(obj *statefile.Object) bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.SchemaVersion != CurrentSchemaVersion {
		return nil
	}
	obj, err := c.objectLocked()
	if err != nil {
		return err
	}
	if !change(obj) {
		return nil
	}
	return c.writeObjectLocked(obj)
}

func setHeld(obj *statefile.Object, held []string, records map[string]*HeldContext) {
	if len(held) == 0 {
		obj.Delete("heldContextNames")
	} else {
		setJSON(obj, "heldContextNames", held)
	}
	kept := map[string]*HeldContext{}
	for _, n := range held {
		if r := records[n]; r != nil {
			kept[n] = r
		}
	}
	if len(kept) == 0 {
		obj.Delete("heldContexts")
	} else {
		setJSON(obj, "heldContexts", kept)
	}
}

func setOrDelete(obj *statefile.Object, key string, sub *statefile.Object) {
	if sub.Len() == 0 {
		obj.Delete(key)
	} else {
		setJSON(obj, key, sub)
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
		// A merge never takes the check of the certificate away.
		p.Delete(skipTLSVerify)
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

// MergePreview is what merging a parked entry into a context would do to
// config.json: the cluster settings (keys) and Prometheus URL it would
// fill, those the context's own values would drop, the saved
// port-forwards it would add (disabled) and whether a startup cluster
// would be dropped. Values are never part of it.
type MergePreview struct {
	Fills          []string `json:"fills,omitempty"`
	Drops          []string `json:"drops,omitempty"`
	Forwards       int      `json:"forwards,omitempty"`
	StartupCluster bool     `json:"startupCluster,omitempty"`
}

// PreviewMerge is what MergeParked(name, id) would do; aside from read-only,
// which the caller resolves, and skipTLSVerify, which never joins.
func (c *Config) PreviewMerge(name, id string) MergePreview {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out MergePreview
	l := c.LegacyContexts[name]
	if l == nil {
		return out
	}
	if p, err := statefile.ParseObject(l.Cluster); err == nil {
		own := map[string]json.RawMessage{}
		if cp := c.Clusters[id]; cp != nil {
			data, _ := json.Marshal(cp)
			_ = json.Unmarshal(data, &own)
		}
		for _, k := range p.Keys() {
			if k == "readOnly" || k == skipTLSVerify {
				continue
			}
			if v, ok := own[k]; ok && string(v) != "null" {
				out.Drops = append(out.Drops, k)
			} else {
				out.Fills = append(out.Fills, k)
			}
		}
	}
	var m MetricsConfig
	if json.Unmarshal(l.Metrics, &m) == nil && m.PrometheusURL != "" {
		if mc := c.Metrics[id]; mc != nil && mc.PrometheusURL != "" {
			out.Drops = append(out.Drops, "prometheusUrl")
		} else {
			out.Fills = append(out.Fills, "prometheusUrl")
		}
	}
	var fwds []json.RawMessage
	if json.Unmarshal(l.PortForwards, &fwds) == nil {
		out.Forwards = len(fwds)
	}
	out.StartupCluster = l.StartupCluster
	return out
}

// MergedReadOnly is whether the context id would be read-only by its own
// settings after MergeParked(name, id).
func (c *Config) MergedReadOnly(name, id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	var own json.RawMessage
	if cp := c.Clusters[id]; cp != nil {
		own, _ = json.Marshal(cp)
	}
	if l := c.LegacyContexts[name]; l != nil && len(l.Cluster) > 0 {
		own = mergeMember("cluster", own, l.Cluster, c.ReadOnly, true)
	}
	var p ClusterPrefs
	if json.Unmarshal(own, &p) == nil && p.ReadOnly != nil {
		return *p.ReadOnly
	}
	return c.ReadOnly
}
