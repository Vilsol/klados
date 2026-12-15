package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"reflect"
	"slices"

	"github.com/Vilsol/klados/internal/statefile"
	"github.com/Vilsol/slox"
)

// CurrentSchemaVersion is the config.json format this version writes. 1:
// per-context state (clusters, metrics, portForwards, startupCluster) is
// keyed by context id, not context name (docs/KUBECONFIG_IDENTITY.md).
const CurrentSchemaVersion = 1

// retiredFields are settings removed on purpose; a save drops them.
var retiredFields = []string{"experimental", "contextualAutocomplete"}

var configType = reflect.TypeFor[Config]()

// KnownContext mirrors cluster.KnownContext, which this package cannot import.
type KnownContext struct {
	ID      string `json:"id"`
	Source  string `json:"source"`
	Name    string `json:"name"`
	Server  string `json:"server,omitempty"`
	User    string `json:"user,omitempty"`
	Retired bool   `json:"retired,omitempty"`
}

// LegacyContext is the state a migrated file kept under a context name no
// loaded context had, each value as it was stored. PendingMigration marks
// state the migration held back because a listed kubeconfig did not load:
// once every listed file loads it moves as the migration would have moved
// it.
type LegacyContext struct {
	Cluster          json.RawMessage `json:"cluster,omitempty"`
	Metrics          json.RawMessage `json:"metrics,omitempty"`
	PortForwards     json.RawMessage `json:"portForwards,omitempty"`
	StartupCluster   bool            `json:"startupCluster,omitempty"`
	PendingMigration bool            `json:"pendingMigration,omitempty"`
}

// The context-keyed maps of the file and where their entries go in a
// LegacyContext.
var contextMaps = []struct{ field, legacy string }{
	{"clusters", "cluster"},
	{"metrics", "metrics"},
	{"portForwards", "portForwards"},
}

func (c *Config) checkVersion(p string) {
	switch {
	case c.SchemaVersion > CurrentSchemaVersion:
		c.writeBlocked = fmt.Errorf("%s has schemaVersion %d, newer than this klados reads (%d), and is not saved over", p, c.SchemaVersion, CurrentSchemaVersion)
		slox.Warn(context.Background(), "config file is from a newer klados: using what this version understands, saving nothing", "path", p, "schemaVersion", c.SchemaVersion, "supported", CurrentSchemaVersion)
	case c.SchemaVersion < CurrentSchemaVersion:
		c.needsBackup = true
	}
}

// backupLocked copies a file from before CurrentSchemaVersion aside before
// its first rewrite. When that fails nothing is written to the file for the
// rest of this run.
func (c *Config) backupLocked() error {
	if !c.needsBackup {
		return nil
	}
	data, err := os.ReadFile(c.path)
	if errors.Is(err, fs.ErrNotExist) {
		c.needsBackup = false
		return nil
	}
	if err == nil {
		var bak string
		if bak, err = statefile.Backup(c.path, data); err == nil {
			c.needsBackup = false
			slox.Info(context.Background(), "config backed up before this version rewrites it", "path", c.path, "backup", bak)
			return nil
		}
	}
	c.writeBlocked = fmt.Errorf("not saving %s: backing it up before its first rewrite by this version failed: %w", c.path, err)
	slox.Error(context.Background(), "config backup failed; the config file is not written this run", "path", c.path, "error", err)
	return c.writeBlocked
}

// currentLocked is what a save writes: the config with every member of the
// file that it does not declare kept.
func (c *Config) currentLocked() ([]byte, error) {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil || c.raw == nil {
		return data, err
	}
	return statefile.KeepUnknown(c.raw, data, configType, retiredFields...)
}

// replaceLocked makes data the config, in memory.
func (c *Config) replaceLocked(data []byte) error {
	fresh := &Config{}
	if err := json.Unmarshal(data, fresh); err != nil {
		return err
	}
	dst, src := reflect.ValueOf(c).Elem(), reflect.ValueOf(fresh).Elem()
	for i := range dst.NumField() {
		if dst.Type().Field(i).IsExported() {
			dst.Field(i).Set(src.Field(i))
		}
	}
	c.raw = data
	return nil
}

// PendingContextKeys lists the context names a file from before context ids
// keeps state under, for MigrateContextKeys; nil once migrated.
func (c *Config) PendingContextKeys() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.SchemaVersion >= CurrentSchemaVersion {
		return nil
	}
	keys := map[string]bool{}
	for k := range c.Clusters {
		keys[k] = true
	}
	for k := range c.Metrics {
		keys[k] = true
	}
	for k := range c.PortForwards {
		keys[k] = true
	}
	if c.StartupCluster != "" {
		keys[c.StartupCluster] = true
	}
	return slices.Sorted(maps.Keys(keys))
}

// MigrateContextKeys moves the per-context state of a file from before
// context ids from names to ids: a key in ids moves to ids[key]; any other
// key is kept in LegacyContexts under its name, marked PendingMigration when
// pending. An entry already under the id stays, and the name's entry becomes
// legacy. A migrated or newer file is left alone. The keys move in the JSON,
// so nothing the struct does not declare is lost; the file is backed up
// first and replaced in one rename. When the backup or the write fails the
// config is migrated in memory only and the next start migrates the file
// again.
func (c *Config) MigrateContextKeys(ids map[string]string, pending bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.SchemaVersion >= CurrentSchemaVersion {
		return nil
	}
	cur, err := c.currentLocked()
	if err != nil {
		return err
	}
	obj, err := statefile.ParseObject(cur)
	if err != nil {
		return err
	}
	legacy := subObject(obj, "legacyContexts")
	var moved, kept int
	for _, m := range contextMaps {
		raw, ok := obj.Get(m.field)
		if !ok {
			continue
		}
		entries, err := statefile.ParseObject(raw)
		if err != nil {
			continue
		}
		taken := map[string]bool{}
		for _, k := range entries.Keys() {
			if ids[k] == k {
				taken[k] = true
			}
		}
		for _, k := range entries.Keys() {
			id, ok := ids[k]
			switch {
			case ok && id == k:
			case ok && !taken[id]:
				entries.Rename(k, id)
				taken[id] = true
				moved++
			default:
				v, _ := entries.Get(k)
				entries.Delete(k)
				setLegacy(legacy, k, m.legacy, v)
				kept++
			}
		}
		setJSON(obj, m.field, entries)
	}
	if raw, ok := obj.Get("startupCluster"); ok {
		var name string
		if json.Unmarshal(raw, &name) == nil && name != "" {
			if id, ok := ids[name]; ok {
				setJSON(obj, "startupCluster", id)
				moved++
			} else {
				obj.Delete("startupCluster")
				setLegacy(legacy, name, "startupCluster", json.RawMessage("true"))
				kept++
			}
		}
	}
	if pending {
		markPending(legacy)
	}
	if legacy.Len() > 0 {
		setJSON(obj, "legacyContexts", legacy)
	}
	obj.SetFirst("schemaVersion", json.RawMessage(fmt.Sprint(CurrentSchemaVersion)))
	out, err := obj.MarshalJSON()
	if err != nil {
		return err
	}
	if err := c.replaceLocked(out); err != nil {
		return err
	}
	err = c.saveLocked()
	slox.Info(context.Background(), "config migrated to context ids", "path", c.path, "moved", moved, "legacy", kept, "saved", err == nil)
	return err
}

// LegacyNames lists the context names that have legacy state.
func (c *Config) LegacyNames() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Sorted(maps.Keys(c.LegacyContexts))
}

// PendingLegacyNames lists the names whose legacy state the migration held
// back (LegacyContext.PendingMigration).
func (c *Config) PendingLegacyNames() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for name, l := range c.LegacyContexts {
		if l != nil && l.PendingMigration {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// SettleLegacy drops every PendingMigration mark: what is still legacy from
// now on attaches only by the rule for legacy state.
func (c *Config) SettleLegacy() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.SchemaVersion != CurrentSchemaVersion || !slices.ContainsFunc(slices.Collect(maps.Values(c.LegacyContexts)), func(l *LegacyContext) bool { return l != nil && l.PendingMigration }) {
		return nil
	}
	cur, err := c.currentLocked()
	if err != nil {
		return err
	}
	obj, err := statefile.ParseObject(cur)
	if err != nil {
		return err
	}
	legacy := subObject(obj, "legacyContexts")
	settlePending(legacy)
	if legacy.Len() == 0 {
		obj.Delete("legacyContexts")
	} else {
		setJSON(obj, "legacyContexts", legacy)
	}
	out, err := obj.MarshalJSON()
	if err != nil {
		return err
	}
	if err := c.replaceLocked(out); err != nil {
		return err
	}
	return c.saveLocked()
}

// AttachLegacy moves the legacy state of each name in ids to ids[name]
// (callers pass only names exactly one loaded context has, decision 4, or
// names the migration held back). An entry the id already has stays and the
// legacy one is kept. Nothing attached starts anything on its own: saved
// port-forwards attach disabled and a legacy startupCluster is dropped.
func (c *Config) AttachLegacy(ids map[string]string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.SchemaVersion != CurrentSchemaVersion {
		return nil
	}
	var names []string
	for _, name := range slices.Sorted(maps.Keys(c.LegacyContexts)) {
		if _, ok := ids[name]; ok {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	cur, err := c.currentLocked()
	if err != nil {
		return err
	}
	obj, err := statefile.ParseObject(cur)
	if err != nil {
		return err
	}
	legacy := subObject(obj, "legacyContexts")
	attached, removed := 0, 0
	for _, name := range names {
		id := ids[name]
		entry := subObject(legacy, name)
		entry.Delete("pendingMigration")
		for _, m := range contextMaps {
			v, ok := entry.Get(m.legacy)
			if !ok {
				continue
			}
			target := subObject(obj, m.field)
			if _, taken := target.Get(id); taken {
				continue
			}
			if m.field == "portForwards" {
				v = disabledForwards(v)
			}
			target.Set(id, v)
			setJSON(obj, m.field, target)
			entry.Delete(m.legacy)
			attached++
		}
		if _, ok := entry.Get("startupCluster"); ok {
			removed++
			entry.Delete("startupCluster")
		}
		if entry.Len() == 0 {
			legacy.Delete(name)
		} else {
			setJSON(legacy, name, entry)
		}
	}
	if legacy.Len() == 0 {
		obj.Delete("legacyContexts")
	} else {
		setJSON(obj, "legacyContexts", legacy)
	}
	if attached == 0 && removed == 0 {
		return nil
	}
	out, err := obj.MarshalJSON()
	if err != nil {
		return err
	}
	if err := c.replaceLocked(out); err != nil {
		return err
	}
	err = c.saveLocked()
	slox.Info(context.Background(), "config: legacy context state attached", "path", c.path, "contexts", names, "attached", attached, "saved", err == nil)
	return err
}

// disabledForwards is a saved port-forward list with every forward
// disabled, each one's other members as they were.
func disabledForwards(v json.RawMessage) json.RawMessage {
	var list []json.RawMessage
	if json.Unmarshal(v, &list) != nil {
		return v
	}
	for i, raw := range list {
		if fwd, err := statefile.ParseObject(raw); err == nil {
			setJSON(fwd, "enabled", false)
			list[i] = mustJSON(fwd)
		}
	}
	return mustJSON(list)
}

func markPending(legacy *statefile.Object) {
	for _, name := range legacy.Keys() {
		setLegacy(legacy, name, "pendingMigration", json.RawMessage("true"))
	}
}

func settlePending(legacy *statefile.Object) {
	for _, name := range legacy.Keys() {
		entry := subObject(legacy, name)
		entry.Delete("pendingMigration")
		if entry.Len() == 0 {
			legacy.Delete(name)
		} else {
			setJSON(legacy, name, entry)
		}
	}
}

// subObject is the object under key, or an empty one.
func subObject(o *statefile.Object, key string) *statefile.Object {
	if raw, ok := o.Get(key); ok {
		if sub, err := statefile.ParseObject(raw); err == nil {
			return sub
		}
	}
	return statefile.NewObject()
}

func setLegacy(legacy *statefile.Object, name, key string, v json.RawMessage) {
	entry := subObject(legacy, name)
	entry.Set(key, v)
	setJSON(legacy, name, entry)
}

// setJSON sets key to v, whose encoding cannot fail: strings, raw JSON
// already parsed, and Objects of it.
func setJSON(o *statefile.Object, key string, v any) {
	o.Set(key, mustJSON(v))
}

func mustJSON(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}
