package session

import (
	"context"
	"encoding/json"

	"github.com/Vilsol/klados/internal/statefile"
	"github.com/Vilsol/slox"
)

// Parked state is session state kept under a context name, in
// LegacyContexts (config.Config's parked.go has the rule). It applies to no
// context: nothing connects to it, no tab of it opens, no namespace of it
// is selected.

// Park parks the state stored under names: connections, the last active
// context, active namespaces and open tabs, keys that are no context id.
func (s *Session) Park(names []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.SchemaVersion != CurrentSchemaVersion || len(names) == 0 {
		return nil
	}
	park := map[string]bool{}
	for _, n := range names {
		park[n] = true
	}
	obj, err := s.objectLocked()
	if err != nil {
		return err
	}
	if _, kept := moveContextKeys(obj, nil, func(k string) bool { return !park[k] }); kept == 0 {
		return nil
	}
	return s.writeObjectLocked(obj)
}

// ParkedChoice is a merge or a discard that is done again at each start of a
// klados that does not write config.json.
type ParkedChoice struct {
	// Into is the context, "" for a discard, and Of the config.Config.ParkedMark of
	// what it was about.
	Into string `json:"into,omitempty"`
	Of   string `json:"of"`
}

// MergeParked merges what is parked under name into the context id's
// state: an active namespace where the id has none; never a connection or
// the last active context. Open tabs reopen on the context: with withTabs
// (a start, before the frontend reads the session) at once, else at the
// next start (PendingTabs), since a running frontend saves its own tabs
// over the file.
func (s *Session) MergeParked(name, id string, withTabs bool) error {
	return s.changeParked(name, func(obj, entry *statefile.Object) {
		if v, ok := entry.Get("activeNamespace"); ok {
			target := subObject(obj, "activeNamespaces")
			if _, taken := target.Get(id); !taken {
				target.Set(id, v)
				setJSON(obj, "activeNamespaces", target)
			}
		}
		v, ok := entry.Get("openTabs")
		if !ok {
			return
		}
		field := "pendingTabs"
		if withTabs {
			field = "openTabs"
		}
		var tabs, parked []json.RawMessage
		if raw, ok := obj.Get(field); ok {
			_ = json.Unmarshal(raw, &tabs)
		}
		_ = json.Unmarshal(v, &parked)
		for _, raw := range parked {
			if tab, err := statefile.ParseObject(raw); err == nil {
				setJSON(tab, "clusterContext", id)
				tabs = append(tabs, mustJSON(tab))
			}
		}
		setJSON(obj, field, tabs)
	})
}

// DiscardParked deletes what is parked under name.
func (s *Session) DiscardParked(name string) error {
	return s.changeParked(name, func(*statefile.Object, *statefile.Object) {})
}

func (s *Session) changeParked(name string, apply func(obj, entry *statefile.Object)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.SchemaVersion != CurrentSchemaVersion || s.LegacyContexts[name] == nil {
		return nil
	}
	obj, err := s.objectLocked()
	if err != nil {
		return err
	}
	legacy := subObject(obj, "legacyContexts")
	raw, _ := legacy.Get(name)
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
	err = s.writeObjectLocked(obj)
	slox.Info(context.Background(), "session: parked context state changed", "path", s.path, "context", name, "saved", err == nil)
	return err
}

// RestorePendingTabs reopens the tabs MergeParked left for a start; call it
// before the frontend reads the session.
func (s *Session) RestorePendingTabs() {
	s.Update(func(s *Session) {
		s.OpenTabs = append(s.OpenTabs, s.PendingTabs...)
		s.PendingTabs = nil
	})
}

// ParkedState is what is parked under a name, for the kubeconfig issues
// panel.
type ParkedState struct {
	Namespace bool `json:"namespace,omitempty"`
	Tabs      int  `json:"tabs,omitempty"`
	Connected bool `json:"connected,omitempty"`
}

// Parked describes what is parked under name.
func (s *Session) Parked(name string) ParkedState {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.LegacyContexts[name]
	if l == nil {
		return ParkedState{}
	}
	return ParkedState{Namespace: len(l.ActiveNamespace) > 0, Tabs: len(l.OpenTabs), Connected: l.Connected || l.LastActive}
}

// MergePreview is what merging a parked entry into a context would do to
// session.json: the namespace it would set (or drop, the context has its
// own) and the tabs it would reopen.
type MergePreview struct {
	NamespaceFills bool `json:"namespaceFills,omitempty"`
	NamespaceDrops bool `json:"namespaceDrops,omitempty"`
	Tabs           int  `json:"tabs,omitempty"`
}

// PreviewMerge is what MergeParked(name, id, ...) would do.
func (s *Session) PreviewMerge(name, id string) MergePreview {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.LegacyContexts[name]
	if l == nil {
		return MergePreview{}
	}
	out := MergePreview{Tabs: len(l.OpenTabs)}
	if len(l.ActiveNamespace) > 0 {
		if s.ActiveNamespaces[id] != "" {
			out.NamespaceDrops = true
		} else {
			out.NamespaceFills = true
		}
	}
	return out
}
