package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/statefile"
	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"
	"github.com/sasha-s/go-deadlock"
)

type Session struct {
	// SchemaVersion is CurrentSchemaVersion once per-context state is keyed by
	// context id (migrate.go); a file without one predates ids.
	SchemaVersion     int      `json:"schemaVersion"`
	ConnectedClusters []string `json:"connectedClusters"`
	LastActiveContext string   `json:"lastActiveContext,omitempty"`
	// ActiveNamespaces has the selected namespace of a context if it is
	// exactly one, else "".
	ActiveNamespaces map[string]string `json:"activeNamespaces"`
	// SelectedNamespaces has the selection of a context if it is several.
	// Only the native client keeps these, always with an ActiveNamespaces
	// entry.
	SelectedNamespaces map[string][]string `json:"selectedNamespaces,omitempty"`
	// Settings is what the user changed over config.json, which the native client
	// does not write, by context id ("" for all) and path. The next four were it in
	// older builds (takeOver).
	Settings           config.Overlay                               `json:"settings,omitempty"`
	Columns            map[string]map[string]*config.GVRColumnPrefs `json:"columns,omitempty"`
	CompactRows        map[string]bool                              `json:"compactRows,omitempty"`
	FavoriteNamespaces map[string][]string                          `json:"favoriteNamespaces,omitempty"`
	Theme              string                                       `json:"theme,omitempty"`
	// Filters are the saved filters made there, by context, "" for all, and
	// GVR. RecentNamespaces are by context, the last used one first.
	// PortForwards are by context too, and KubeconfigPaths the files that were
	// added there. FavoriteContexts are at the top of the list of clusters, whose
	// order is ContextOrder. Only the native client keeps these.
	Filters          map[string]map[string][]config.SavedFilter `json:"filters,omitempty"`
	RecentNamespaces map[string][]string                        `json:"recentNamespaces,omitempty"`
	PortForwards     map[string][]config.SavedPortForward       `json:"portForwards,omitempty"`
	KubeconfigPaths  []string                                   `json:"kubeconfigPaths,omitempty"`
	FavoriteContexts []string                                   `json:"favoriteContexts,omitempty"`
	// ParkedChoices is what the user decided there of what config.json keeps under a
	// context name, by that name.
	ParkedChoices    map[string]ParkedChoice `json:"parkedChoices,omitempty"`
	ContextOrder     string                  `json:"contextOrder,omitempty"`
	OpenTabs         []TabState              `json:"openTabs"`
	ActiveTab        int                     `json:"activeTab"`
	SidebarCollapsed bool                    `json:"sidebarCollapsed"`
	TerminalFontSize int                     `json:"terminalFontSize"`
	SidebarWidth     int                     `json:"sidebarWidth,omitempty"`
	Window           WindowState             `json:"window"`
	// SidebarOpen has the groups of the sidebar that the user opened or closed,
	// and FavoriteKinds the GVRs that they have at its top. Only the native
	// client keeps these too.
	SidebarOpen   map[string]bool `json:"sidebarOpen,omitempty"`
	FavoriteKinds []string        `json:"favoriteKinds,omitempty"`
	// BottomPanel is that of the native client, nil until it was opened.
	BottomPanel *BottomPanel `json:"bottomPanel,omitempty"`
	BottomLogs  []BottomLog  `json:"bottomLogs,omitempty"`
	// LegacyContexts is per-context state parked under a context name, by
	// that name (parked.go).
	LegacyContexts map[string]*LegacyContext `json:"legacyContexts,omitempty"`
	// PendingTabs are parked tabs merged into a context while klados ran;
	// they reopen at the next start (RestorePendingTabs).
	PendingTabs []TabState `json:"pendingTabs,omitempty"`

	mu deadlock.Mutex
	// path is set only by Load and TakeOver; a Session built any other way lives
	// in memory and Save writes nothing.
	path string
	// theirs is the file as it was, nil unless this is that of a second klados
	// (LoadSecond).
	theirs []byte
	// owner says before each save whether the file is this klados' (askOwnerLocked),
	// and mark whether it was since the last one. Without an owner it is.
	owner    *statefile.Owner
	mark     string
	debounce *time.Timer
	closed   bool
	// debounced, when set (tests), runs after each debounced save.
	debounced func()
	// raw is the file as last read or written; saves keep what it has that
	// this version does not declare (statefile.KeepUnknown).
	raw []byte
	// needsBackup: the file on disk is from before CurrentSchemaVersion and
	// is copied aside before this process first rewrites it.
	needsBackup bool
	// writeBlocked, when set, refuses every save: the file is from a newer
	// version, or its backup failed.
	writeBlocked error
}

type TabState struct {
	ClusterContext string  `json:"clusterContext"`
	GVR            string  `json:"gvr"`
	Namespace      string  `json:"namespace"`
	Name           string  `json:"name"`
	ScrollPosition float64 `json:"scrollPosition,omitempty"`
	// Filter and Object, what was open over the list, are the native client's,
	// whose tabs are lists.
	Filter string      `json:"filter,omitempty"`
	Object *OpenObject `json:"object,omitempty"`
}

// OpenObject is an object that was open, and which tab of it.
type OpenObject struct {
	GVR       string `json:"gvr"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Tab       string `json:"tab,omitempty"`
	Full      bool   `json:"full,omitempty"`
}

// BottomLog is a log that was open in the bottom panel of the native client.
type BottomLog struct {
	ClusterContext string `json:"clusterContext"`
	Namespace      string `json:"namespace"`
	Pod            string `json:"pod"`
}

// WindowState is where a window is when it is not maximised. X and Y say so only with
// Placed: older builds wrote there what GTK says on Wayland, which is no place.
type WindowState struct {
	X         int  `json:"x"`
	Y         int  `json:"y"`
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	Placed    bool `json:"placed,omitempty"`
	Maximised bool `json:"maximised,omitempty"`
}

type BottomPanel struct {
	Height int  `json:"height"`
	Open   bool `json:"open"`
}

func defaultSession() *Session {
	return &Session{
		SchemaVersion:     CurrentSchemaVersion,
		ConnectedClusters: []string{},
		ActiveNamespaces:  map[string]string{},
		OpenTabs:          []TabState{},
		Window: WindowState{
			Width:  1280,
			Height: 800,
		},
	}
}

func sessionPath(name string) (string, error) {
	return xdg.StateFile(filepath.Join("klados", name))
}

const (
	file       = "session.json"
	nativeFile = "session-native.json"
)

// Load reads session.json, the state of the desktop app and `klados serve`, for
// the one klados that may write it (services.LoadState).
func Load() (*Session, error) { return load(file, false) }

// LoadNative reads session-native.json, the native client's own state: both
// clients may run at once, and each saves its whole session.
func LoadNative() (*Session, error) {
	s, err := load(nativeFile, false)
	if err == nil {
		s.takeOver()
	}
	return s, err
}

// takeOver moves the settings that older builds of the native client had in
// fields of their own.
func (s *Session) takeOver() {
	keep := func(id, path string, value any) {
		if text, err := json.Marshal(value); err == nil {
			s.KeepSetting(id, path, text)
		}
	}
	for id, kinds := range s.Columns {
		for gvr, prefs := range kinds {
			keep(id, "columnPrefs/"+gvr, prefs)
		}
	}
	for id, on := range s.CompactRows {
		keep(id, "compactRows", on)
	}
	for id, namespaces := range s.FavoriteNamespaces {
		keep(id, "favoriteNamespaces", namespaces)
	}
	if s.Theme != "" {
		keep("", "theme", s.Theme)
	}
	s.Columns, s.CompactRows, s.FavoriteNamespaces, s.Theme = nil, nil, nil, ""
}

// KeepSetting has a value in Settings, nil for none.
func (s *Session) KeepSetting(id, path string, value json.RawMessage) {
	if value == nil {
		if delete(s.Settings[id], path); len(s.Settings[id]) == 0 {
			delete(s.Settings, id)
		}
		return
	}
	if s.Settings == nil {
		s.Settings = config.Overlay{}
	}
	if s.Settings[id] == nil {
		s.Settings[id] = map[string]json.RawMessage{}
	}
	s.Settings[id][path] = value
}

func load(name string, second bool) (*Session, error) {
	p, err := sessionPath(name)
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			slox.Info(context.Background(), "session not found, using defaults", "path", p)
			s := defaultSession()
			s.path = p
			return s, nil
		}
		return nil, err
	}

	s := defaultSession()
	// A file without a schemaVersion predates it.
	s.SchemaVersion = 0
	if err := json.Unmarshal(data, s); err != nil && second {
		slox.Warn(context.Background(), "session file is corrupt, left as it is; started with defaults", "path", p, "error", err)
		s = defaultSession()
	} else if err != nil {
		aside, moveErr := statefile.SetAside(p)
		if moveErr != nil {
			return nil, fmt.Errorf("session %s is corrupt (%w) and could not be moved aside: %w", p, err, moveErr)
		}
		slox.Warn(context.Background(), "session file is corrupt, moved it aside and started with defaults", "path", p, "movedTo", aside, "error", err)
		s = defaultSession()
	} else {
		s.raw = data
		s.checkVersion(p)
	}
	s.path = p
	slox.Debug(context.Background(), "session loaded", "path", p)
	return s, nil
}

func (s *Session) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

// Close stops the debounced save and writes the current state. Changes made
// after Close are saved immediately instead of being debounced.
func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.debounce != nil {
		s.debounce.Stop()
		s.debounce = nil
	}
	return s.saveLocked()
}

func (s *Session) saveLocked() error {
	if s.path == "" {
		return nil
	}
	if s.writeBlocked == nil {
		if err := s.askOwnerLocked(); err != nil || s.path == "" {
			return err
		}
	}
	if s.writeBlocked != nil {
		return s.writeBlocked
	}

	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	if err := s.backupLocked(); err != nil {
		return err
	}

	data, err := s.currentLocked()
	if err != nil {
		return err
	}

	if err := statefile.Write(s.path, data, statefile.Mode(s.path, 0o600)); err != nil {
		slox.Error(context.Background(), "session save failed", "path", s.path, "error", err)
		return err
	}
	s.raw = data
	return nil
}

// Update applies fn under the lock and schedules a debounced save. It is the
// only way to change a Session that other goroutines can see.
func (s *Session) Update(fn func(*Session)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
	s.saveDebouncedLocked()
}

func (s *Session) Read(fn func(*Session)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
}

// SelectNamespaces keeps the namespaces selected in the context id, none for
// all of them, for NamespaceSelections.
func (s *Session) SelectNamespaces(id string, namespaces []string) {
	s.Update(func(s *Session) {
		one := ""
		delete(s.SelectedNamespaces, id)
		switch {
		case len(namespaces) == 1:
			one = namespaces[0]
		case len(namespaces) > 1:
			if s.SelectedNamespaces == nil {
				s.SelectedNamespaces = map[string][]string{}
			}
			s.SelectedNamespaces[id] = slices.Clone(namespaces)
		}
		if s.ActiveNamespaces == nil {
			s.ActiveNamespaces = map[string]string{}
		}
		s.ActiveNamespaces[id] = one
	})
}

// NamespaceSelections is the selected namespaces by context id, without the
// contexts that have all selected.
func (s *Session) NamespaceSelections() map[string][]string {
	out := map[string][]string{}
	s.Read(func(s *Session) {
		for id, one := range s.ActiveNamespaces {
			if one != "" {
				out[id] = []string{one}
			} else if several := s.SelectedNamespaces[id]; len(several) > 0 {
				out[id] = slices.Clone(several)
			}
		}
	})
	return out
}

// Snapshot is a deep copy of a Session for readers. It has none of Session's
// methods, so it can never be saved over the real file.
type Snapshot Session

func (s *Session) Snapshot() (*Snapshot, error) {
	s.mu.Lock()
	data, err := json.Marshal(s)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	snap := &Snapshot{}
	if err := json.Unmarshal(data, snap); err != nil {
		return nil, err
	}
	return snap, nil
}

func (s *Session) saveDebouncedLocked() {
	if s.closed {
		_ = s.saveLocked()
		return
	}
	if s.debounce != nil {
		s.debounce.Stop()
	}

	s.debounce = time.AfterFunc(500*time.Millisecond, s.debouncedSave)
}

func (s *Session) debouncedSave() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	slox.Debug(context.Background(), "session debounced save triggered")
	_ = s.saveLocked()
	if s.debounced != nil {
		s.debounced()
	}
}
