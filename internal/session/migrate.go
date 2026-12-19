package session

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

// CurrentSchemaVersion is the session.json format this version writes. 1:
// connectedClusters, lastActiveContext, activeNamespaces and
// openTabs[].clusterContext hold context ids, not context names
// (docs/KUBECONFIG_IDENTITY.md).
const CurrentSchemaVersion = 1

var sessionType = reflect.TypeFor[Session]()

// LegacyContext is the state a migrated file kept under a context name no
// loaded context had, values as they were stored.
type LegacyContext struct {
	Connected       bool              `json:"connected,omitempty"`
	LastActive      bool              `json:"lastActive,omitempty"`
	ActiveNamespace json.RawMessage   `json:"activeNamespace,omitempty"`
	OpenTabs        []json.RawMessage `json:"openTabs,omitempty"`
}

func (s *Session) checkVersion(p string) {
	switch {
	case s.SchemaVersion > CurrentSchemaVersion:
		s.writeBlocked = fmt.Errorf("%s has schemaVersion %d, newer than this klados reads (%d), and is not saved over", p, s.SchemaVersion, CurrentSchemaVersion)
		slox.Warn(context.Background(), "session file is from a newer klados: using what this version understands, saving nothing", "path", p, "schemaVersion", s.SchemaVersion, "supported", CurrentSchemaVersion)
	case s.SchemaVersion < CurrentSchemaVersion:
		s.needsBackup = true
	}
}

// backupLocked copies a file from before CurrentSchemaVersion aside before
// its first rewrite. When that fails nothing is written to the file for the
// rest of this run.
func (s *Session) backupLocked() error {
	if !s.needsBackup {
		return nil
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		s.needsBackup = false
		return nil
	}
	if err == nil {
		var bak string
		if bak, err = statefile.Backup(s.path, data); err == nil {
			s.needsBackup = false
			slox.Info(context.Background(), "session backed up before this version rewrites it", "path", s.path, "backup", bak)
			return nil
		}
	}
	s.writeBlocked = fmt.Errorf("not saving %s: backing it up before its first rewrite by this version failed: %w", s.path, err)
	slox.Error(context.Background(), "session backup failed; the session file is not written this run", "path", s.path, "error", err)
	return s.writeBlocked
}

// currentLocked is what a save writes: the session with every member of the
// file that it does not declare kept.
func (s *Session) currentLocked() ([]byte, error) {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil || s.raw == nil {
		return data, err
	}
	return statefile.KeepUnknown(s.raw, data, sessionType)
}

// replaceLocked makes data the session, in memory.
func (s *Session) replaceLocked(data []byte) error {
	fresh := &Session{}
	if err := json.Unmarshal(data, fresh); err != nil {
		return err
	}
	dst, src := reflect.ValueOf(s).Elem(), reflect.ValueOf(fresh).Elem()
	for i := range dst.NumField() {
		if dst.Type().Field(i).IsExported() {
			dst.Field(i).Set(src.Field(i))
		}
	}
	s.raw = data
	return nil
}

// PendingContextKeys lists the context names a file from before context ids
// keeps state under, for MigrateContextKeys; nil once migrated.
func (s *Session) PendingContextKeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.SchemaVersion >= CurrentSchemaVersion {
		return nil
	}
	keys := map[string]bool{}
	for _, k := range s.ConnectedClusters {
		keys[k] = true
	}
	for k := range s.ActiveNamespaces {
		keys[k] = true
	}
	for _, t := range s.OpenTabs {
		keys[t.ClusterContext] = true
	}
	keys[s.LastActiveContext] = true
	delete(keys, "")
	return slices.Sorted(maps.Keys(keys))
}

// MigrateContextKeys moves the per-context state of a file from before
// context ids from names to ids: a name in ids moves to ids[name]; a name in
// held stays under the name (config.json lists the held names; ReleaseHeld
// moves it later); state under any other name is kept in LegacyContexts,
// open tabs included (they leave openTabs; activeTab follows the tab it
// pointed at, or its place). An activeNamespaces entry already under the id
// stays, and the name's becomes legacy. A migrated or newer file is left
// alone. The keys move in the JSON, so nothing the struct does not declare
// is lost; the file is backed up first and replaced in one rename. When the
// backup or the write fails the session is migrated in memory only and the
// next start migrates the file again.
func (s *Session) MigrateContextKeys(ids map[string]string, held []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.SchemaVersion >= CurrentSchemaVersion {
		return nil
	}
	obj, err := s.objectLocked()
	if err != nil {
		return err
	}
	moved, kept := moveContextKeys(obj, ids, func(k string) bool { return slices.Contains(held, k) }, false)
	obj.SetFirst("schemaVersion", json.RawMessage(fmt.Sprint(CurrentSchemaVersion)))
	err = s.writeObjectLocked(obj)
	slox.Info(context.Background(), "session migrated to context ids", "path", s.path, "moved", moved, "legacy", kept, "held", len(held), "saved", err == nil)
	return err
}

// ReleaseHeld ends the hold of names, whatever the session keeps under them
// (the held names are listed in config.json only): a name in ids moves to
// ids[name], one in legacy becomes legacy state. The held entry was in
// effect during the hold, so it wins over an activeNamespaces entry the id
// has meanwhile, which goes to legacy state under the name.
func (s *Session) ReleaseHeld(ids map[string]string, legacy []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.SchemaVersion != CurrentSchemaVersion || len(ids)+len(legacy) == 0 {
		return nil
	}
	release := map[string]bool{}
	for name := range ids {
		release[name] = true
	}
	for _, name := range legacy {
		release[name] = true
	}
	obj, err := s.objectLocked()
	if err != nil {
		return err
	}
	moved, kept := moveContextKeys(obj, ids, func(k string) bool { return !release[k] }, true)
	if moved+kept == 0 {
		return nil
	}
	err = s.writeObjectLocked(obj)
	slox.Info(context.Background(), "session: held context state moved", "path", s.path, "contexts", slices.Sorted(maps.Keys(release)), "moved", moved, "legacy", kept, "saved", err == nil)
	return err
}

// ContextKeys lists the context keys of a file at CurrentSchemaVersion:
// activeNamespaces, connectedClusters and lastActiveContext (not tabs: the
// frontend's, which may name a gone context).
func (s *Session) ContextKeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.SchemaVersion != CurrentSchemaVersion {
		return nil
	}
	keys := map[string]bool{}
	for k := range s.ActiveNamespaces {
		keys[k] = true
	}
	for _, k := range s.ConnectedClusters {
		keys[k] = true
	}
	if s.LastActiveContext != "" {
		keys[s.LastActiveContext] = true
	}
	return slices.Sorted(maps.Keys(keys))
}

// ForgetHeld deletes the state of held names, as removing their file
// deleted a name's state before context ids. Tabs are the frontend's.
func (s *Session) ForgetHeld(names []string) {
	s.Update(func(s *Session) {
		for _, n := range names {
			s.ConnectedClusters = slices.DeleteFunc(s.ConnectedClusters, func(c string) bool { return c == n })
			delete(s.ActiveNamespaces, n)
			if s.LastActiveContext == n {
				s.LastActiveContext = ""
			}
		}
	})
}

// moveContextKeys moves the per-context members of obj: a name in ids to
// ids[name]; a key keep says stays; any other name, and a name whose id
// already has an activeNamespaces entry, to legacyContexts.
func moveContextKeys(obj *statefile.Object, ids map[string]string, keep func(string) bool, nameWins bool) (moved, kept int) {
	legacy := subObject(obj, "legacyContexts")

	if raw, ok := obj.Get("connectedClusters"); ok {
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) == nil && list != nil {
			out := []json.RawMessage{}
			seen := map[string]bool{}
			for _, item := range list {
				var name string
				if json.Unmarshal(item, &name) != nil || name == "" {
					out = append(out, item)
					continue
				}
				id, ok := ids[name]
				if !ok && keep(name) {
					id, ok = name, true
				}
				if !ok {
					setLegacy(legacy, name, "connected", json.RawMessage("true"))
					kept++
					continue
				}
				if id != name {
					moved++
				}
				if !seen[id] {
					seen[id] = true
					out = append(out, mustJSON(id))
				}
			}
			setJSON(obj, "connectedClusters", out)
		}
	}

	if raw, ok := obj.Get("lastActiveContext"); ok {
		var name string
		if json.Unmarshal(raw, &name) == nil && name != "" {
			if id, ok := ids[name]; ok {
				if id != name {
					moved++
				}
				setJSON(obj, "lastActiveContext", id)
			} else if !keep(name) {
				obj.Delete("lastActiveContext")
				setLegacy(legacy, name, "lastActive", json.RawMessage("true"))
				kept++
			}
		}
	}

	if raw, ok := obj.Get("activeNamespaces"); ok {
		if entries, err := statefile.ParseObject(raw); err == nil {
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
				case ok && taken[id] && nameWins:
					v, _ := entries.Get(id)
					entries.Delete(id)
					entries.Rename(k, id)
					setLegacy(legacy, k, "activeNamespace", v)
					moved++
					kept++
				case ok && !taken[id]:
					entries.Rename(k, id)
					taken[id] = true
					moved++
				default:
					v, _ := entries.Get(k)
					entries.Delete(k)
					setLegacy(legacy, k, "activeNamespace", v)
					kept++
				}
			}
			setJSON(obj, "activeNamespaces", entries)
		}
	}

	if raw, ok := obj.Get("openTabs"); ok {
		var tabs []json.RawMessage
		if json.Unmarshal(raw, &tabs) == nil && tabs != nil {
			var active int
			if a, ok := obj.Get("activeTab"); ok {
				_ = json.Unmarshal(a, &active)
			}
			removedBefore := 0
			out := []json.RawMessage{}
			for i, raw := range tabs {
				tab, err := statefile.ParseObject(raw)
				var name string
				if err == nil {
					if v, ok := tab.Get("clusterContext"); ok {
						_ = json.Unmarshal(v, &name)
					}
				}
				if _, moving := ids[name]; name == "" || (!moving && keep(name)) {
					out = append(out, raw)
					continue
				}
				if id, ok := ids[name]; ok {
					if id != name {
						moved++
					}
					setJSON(tab, "clusterContext", id)
					out = append(out, mustJSON(tab))
					continue
				}
				entry := subObject(legacy, name)
				var legacyTabs []json.RawMessage
				if v, ok := entry.Get("openTabs"); ok {
					_ = json.Unmarshal(v, &legacyTabs)
				}
				setLegacy(legacy, name, "openTabs", mustJSON(append(legacyTabs, raw)))
				kept++
				if i < active {
					removedBefore++
				}
			}
			setJSON(obj, "openTabs", out)
			if want := max(0, min(active-removedBefore, len(out)-1)); len(out) < len(tabs) && want != active {
				setJSON(obj, "activeTab", want)
			}
		}
	}

	if legacy.Len() > 0 {
		setJSON(obj, "legacyContexts", legacy)
	}
	return moved, kept
}

// objectLocked is what a save would write, as an ordered JSON object.
func (s *Session) objectLocked() (*statefile.Object, error) {
	cur, err := s.currentLocked()
	if err != nil {
		return nil, err
	}
	return statefile.ParseObject(cur)
}

// writeObjectLocked makes obj the session and saves it.
func (s *Session) writeObjectLocked(obj *statefile.Object) error {
	out, err := obj.MarshalJSON()
	if err != nil {
		return err
	}
	if err := s.replaceLocked(out); err != nil {
		return err
	}
	return s.saveLocked()
}

// LegacyNames lists the context names that have legacy state.
func (s *Session) LegacyNames() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.LegacyContexts))
}

// AttachLegacy moves the legacy state of each name in ids to ids[name]
// (callers pass only names exactly one loaded context has, decision 4). An
// activeNamespaces entry the id already
// has stays and the legacy one is kept. Nothing attached connects on its
// own: a legacy connected or lastActive is dropped. Tabs attach only when
// withTabs: a connected frontend saves its own tab list over the file, so
// they wait for a start.
func (s *Session) AttachLegacy(ids map[string]string, withTabs bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.SchemaVersion != CurrentSchemaVersion {
		return nil
	}
	var names []string
	for _, name := range slices.Sorted(maps.Keys(s.LegacyContexts)) {
		if _, ok := ids[name]; ok {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	cur, err := s.currentLocked()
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
		for _, key := range []string{"connected", "lastActive"} {
			if _, ok := entry.Get(key); ok {
				removed++
				entry.Delete(key)
			}
		}
		if v, ok := entry.Get("activeNamespace"); ok {
			target := subObject(obj, "activeNamespaces")
			if _, taken := target.Get(id); !taken {
				target.Set(id, v)
				setJSON(obj, "activeNamespaces", target)
				entry.Delete("activeNamespace")
				attached++
			}
		}
		if v, ok := entry.Get("openTabs"); ok && withTabs {
			var tabs, legacyTabs []json.RawMessage
			if raw, ok := obj.Get("openTabs"); ok {
				_ = json.Unmarshal(raw, &tabs)
			}
			if json.Unmarshal(v, &legacyTabs) == nil {
				for _, raw := range legacyTabs {
					tab, err := statefile.ParseObject(raw)
					if err != nil {
						continue
					}
					setJSON(tab, "clusterContext", id)
					tabs = append(tabs, mustJSON(tab))
					attached++
				}
				setJSON(obj, "openTabs", tabs)
				entry.Delete("openTabs")
			}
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
	if err := s.replaceLocked(out); err != nil {
		return err
	}
	err = s.saveLocked()
	slox.Info(context.Background(), "session: legacy context state attached", "path", s.path, "contexts", names, "attached", attached, "saved", err == nil)
	return err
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

// setJSON sets key to v, whose encoding cannot fail: strings, ints, raw
// JSON already parsed, and Objects of it.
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
