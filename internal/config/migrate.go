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
	Emptied bool   `json:"emptied,omitempty"`
}

// LegacyContext is the state a migrated file kept under a context name no
// loaded context had, each value as it was stored.
type LegacyContext struct {
	Cluster        json.RawMessage `json:"cluster,omitempty"`
	Metrics        json.RawMessage `json:"metrics,omitempty"`
	PortForwards   json.RawMessage `json:"portForwards,omitempty"`
	StartupCluster bool            `json:"startupCluster,omitempty"`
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
// key is parked in LegacyContexts under its name, and the names in held
// (the migration could not tell which context they meant) are listed in
// HeldContextNames in the same write. An entry already under the id stays,
// and the name's is parked. A migrated or newer file is left alone. The
// keys move in the JSON, so nothing the struct does not declare is lost;
// the file is backed up first and replaced in one rename. When the backup
// or the write fails the config is migrated in memory only and the next
// start migrates the file again.
func (c *Config) MigrateContextKeys(ids map[string]string, held map[string]HeldContext) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.SchemaVersion >= CurrentSchemaVersion {
		return nil
	}
	obj, err := c.objectLocked()
	if err != nil {
		return err
	}
	moved, kept := moveContextKeys(obj, ids, func(string) bool { return false }, c.ReadOnly)
	if len(held) > 0 {
		records := map[string]*HeldContext{}
		for n, rec := range held {
			records[n] = &rec
		}
		setHeld(obj, slices.Sorted(maps.Keys(held)), records)
	}
	obj.SetFirst("schemaVersion", json.RawMessage(fmt.Sprint(CurrentSchemaVersion)))
	err = c.writeObjectLocked(obj)
	slox.Info(context.Background(), "config migrated to context ids", "path", c.path, "moved", moved, "legacy", kept, "held", len(held), "saved", err == nil)
	return err
}

// HeldNames lists the held context names (HeldContextNames): the one list
// of them, for config.json and session.json alike.
func (c *Config) HeldNames() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.HeldContextNames)
}

// ContextKeys lists the keys of the per-context maps of a file at
// CurrentSchemaVersion (not startupCluster: free text the settings page
// stores as typed).
func (c *Config) ContextKeys() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.SchemaVersion != CurrentSchemaVersion {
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
	return slices.Sorted(maps.Keys(keys))
}

// CanHold reports whether Park records names: the file is at
// CurrentSchemaVersion. A newer file is never changed, so it holds nothing.
func (c *Config) CanHold() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.SchemaVersion == CurrentSchemaVersion
}

// moveContextKeys moves the context-keyed members of obj: a key in ids to
// ids[key] (parked when the id already has an entry); a key keep says
// stays; any other key is parked in legacyContexts. global is the global
// read-only setting, for a member parked twice.
func moveContextKeys(obj *statefile.Object, ids map[string]string, keep func(string) bool, global bool) (moved, kept int) {
	legacy := subObject(obj, "legacyContexts")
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
			if id, ok := ids[k]; (ok && id == k) || (!ok && keep(k)) {
				taken[k] = true
			}
		}
		for _, k := range entries.Keys() {
			id, ok := ids[k]
			switch {
			case ok && id == k, !ok && keep(k):
			case ok && !taken[id]:
				entries.Rename(k, id)
				taken[id] = true
				moved++
			default:
				v, _ := entries.Get(k)
				entries.Delete(k)
				setLegacy(legacy, k, m.legacy, v, global)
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
			} else if !keep(name) {
				obj.Delete("startupCluster")
				setLegacy(legacy, name, "startupCluster", json.RawMessage("true"), global)
				kept++
			}
		}
	}
	if legacy.Len() > 0 {
		setJSON(obj, "legacyContexts", legacy)
	}
	return moved, kept
}

// objectLocked is what a save would write, as an ordered JSON object.
func (c *Config) objectLocked() (*statefile.Object, error) {
	cur, err := c.currentLocked()
	if err != nil {
		return nil, err
	}
	return statefile.ParseObject(cur)
}

// writeObjectLocked makes obj the config and saves it.
func (c *Config) writeObjectLocked(obj *statefile.Object) error {
	out, err := obj.MarshalJSON()
	if err != nil {
		return err
	}
	if err := c.replaceLocked(out); err != nil {
		return err
	}
	return c.saveLocked()
}

// LegacyNames lists the context names that have legacy state.
func (c *Config) LegacyNames() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Sorted(maps.Keys(c.LegacyContexts))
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

// setLegacy parks v as member key of name's legacy entry. A member parked
// before (a downgraded run wrote the name again) is merged in: v wins field
// by field, the earlier one fills what v lacks, and read-only is the more
// protective of the two, as resolved under the global setting.
func setLegacy(legacy *statefile.Object, name, key string, v json.RawMessage, global bool) {
	entry := subObject(legacy, name)
	if prev, ok := entry.Get(key); ok {
		v = mergeMember(key, v, prev, global, false)
	}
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
