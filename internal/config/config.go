package config

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/Vilsol/klados/internal/statefile"
	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"
	"github.com/sasha-s/go-deadlock"
)

type MetricsConfig struct {
	PrometheusURL string `json:"prometheusUrl,omitempty"`
}

type ResourceReqs struct {
	Requests map[string]string `json:"requests,omitempty"`
	Limits   map[string]string `json:"limits,omitempty"`
}

type VolumeBrowserConfig struct {
	Image                  string            `json:"image,omitempty"`
	MountPath              string            `json:"mountPath,omitempty"`
	ReadOnly               *bool             `json:"readOnly,omitempty"`
	ActiveDeadlineSeconds  *int64            `json:"activeDeadlineSeconds,omitempty"`
	Resources              *ResourceReqs     `json:"resources,omitempty"`
	NodeSelector           map[string]string `json:"nodeSelector,omitempty"`
	Tolerations            []map[string]any  `json:"tolerations,omitempty"`
	PromptBeforeSpawn      *bool             `json:"promptBeforeSpawn,omitempty"`
	OrphanCleanupOnStartup string            `json:"orphanCleanupOnStartup,omitempty"`
}

func defaultVolumeBrowser() VolumeBrowserConfig {
	deadline := int64(3600)
	readOnly := false
	promptBeforeSpawn := false
	return VolumeBrowserConfig{
		Image:                  "alpine:3.25",
		MountPath:              "/mnt/volume",
		ReadOnly:               &readOnly,
		ActiveDeadlineSeconds:  &deadline,
		PromptBeforeSpawn:      &promptBeforeSpawn,
		OrphanCleanupOnStartup: "prompt",
	}
}

// ContainerStateColors overrides the hues of the container-square states.
// Empty means "use the stylesheet default". Only the three positive states are
// overridable: the failure and inactive states reuse the theme-wide destructive
// and muted tokens, which are not this preference's to recolour.
type ContainerStateColors struct {
	Creating string `json:"creating,omitempty"`
	Starting string `json:"starting,omitempty"`
	Healthy  string `json:"healthy,omitempty"`
}

type ColumnSettings struct {
	Width int `json:"width,omitempty"`
}

type SortPrefs struct {
	Column    string `json:"column"`
	Direction string `json:"direction"`
}

type GVRColumnPrefs struct {
	Columns map[string]ColumnSettings `json:"columns"`
	Order   []string                  `json:"order"`
	Sort    *SortPrefs                `json:"sort,omitempty"`
	Pinned  []string                  `json:"pinned,omitempty"`
	// KnownColumns is every column the descriptor offered when these prefs were
	// saved. It lets the client tell "the user hid this" from "this did not
	// exist yet", so newly added columns can appear without resurrecting ones
	// the user deliberately removed.
	KnownColumns []string `json:"knownColumns,omitempty"`
}

type ClusterPrefs struct {
	ReadOnly      *bool                      `json:"readOnly,omitempty"`
	CompactRows   *bool                      `json:"compactRows,omitempty"`
	AccentColor   *string                    `json:"accentColor,omitempty"`
	DisplayName   *string                    `json:"displayName,omitempty"`
	Metrics       *MetricsConfig             `json:"metrics,omitempty"`
	ColumnPrefs   map[string]*GVRColumnPrefs `json:"columnPrefs,omitempty"`
	FavoriteNS    []string                   `json:"favoriteNamespaces,omitempty"`
	SavedFilters  map[string][]SavedFilter   `json:"savedFilters,omitempty"`
	VolumeBrowser *VolumeBrowserConfig       `json:"volumeBrowser,omitempty"`
	// Overrides of RealtimeConfig for this cluster; nil inherits.
	Realtime *ClusterRealtimeConfig `json:"realtime,omitempty"`
	// InsecureSkipTLSVerify has klados not check the certificate of this
	// cluster's API server. No other setting stands in for it: nil is false.
	InsecureSkipTLSVerify *bool `json:"insecureSkipTLSVerify,omitempty"`
}

// ClusterRealtimeConfig is clusters.<context>.realtime.
type ClusterRealtimeConfig struct {
	Loading *LoadingConfig `json:"loading,omitempty"`
}

// LoadingConfig is realtime.loading, and clusters.<context>.realtime.loading
// (docs/REALTIME_REDESIGN.md, section 22.9): how the list engine loads
// kinds. Unset fields inherit the global value (per cluster) or take the
// default; values are never mutated in place, a change replaces them.
type LoadingConfig struct {
	// A metadata-only sweep before the full one; default false.
	MetadataFirst *bool `json:"metadataFirst,omitempty"`
	// When the full sweep after a metadata-first sweep runs: FullSweepAlways
	// (default), FullSweepOnDemand or FullSweepAuto; "" and any other value
	// are unset (inherit, else the default).
	FullSweep string `json:"fullSweep,omitempty"`
}

// LoadingConfig.FullSweep values.
const (
	FullSweepAlways   = "always"
	FullSweepOnDemand = "onDemand"
	FullSweepAuto     = "auto"
)

// IsFullSweep reports whether s is one of the LoadingConfig.FullSweep values.
func IsFullSweep(s string) bool {
	return s == FullSweepAlways || s == FullSweepOnDemand || s == FullSweepAuto
}

func (l LoadingConfig) clone() LoadingConfig {
	l.MetadataFirst = cloneBoolPtr(l.MetadataFirst)
	return l
}

// LoadingSettings is realtime.loading and the loading override of every
// cluster that has one, deep-copied.
type LoadingSettings struct {
	Global   LoadingConfig
	Clusters map[string]LoadingConfig
}

// ResolvedLoading is the loading settings in force for one context.
type ResolvedLoading struct {
	MetadataFirst bool
	// FullSweepAlways, FullSweepOnDemand or FullSweepAuto.
	FullSweep string
}

// For resolves contextName's settings field by field: the cluster's value
// when set, else the global one, else the default (off, always).
func (s LoadingSettings) For(contextName string) ResolvedLoading {
	out := ResolvedLoading{FullSweep: FullSweepAlways}
	for _, l := range []LoadingConfig{s.Global, s.Clusters[contextName]} {
		if l.MetadataFirst != nil {
			out.MetadataFirst = *l.MetadataFirst
		}
		if IsFullSweep(l.FullSweep) {
			out.FullSweep = l.FullSweep
		}
	}
	return out
}

func (c *Config) LoadingSettings() LoadingSettings {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := LoadingSettings{Global: c.Realtime.Loading.clone(), Clusters: map[string]LoadingConfig{}}
	for name, p := range c.Clusters {
		if p != nil && p.Realtime != nil && p.Realtime.Loading != nil {
			out.Clusters[name] = p.Realtime.Loading.clone()
		}
	}
	return out
}

// SetRealtimeLoading replaces realtime.loading with a copy of l. A FullSweep
// that is neither empty nor a known value is refused.
func (c *Config) SetRealtimeLoading(l LoadingConfig) error {
	if l.FullSweep != "" && !IsFullSweep(l.FullSweep) {
		return fmt.Errorf("unknown fullSweep %q", l.FullSweep)
	}
	l = l.clone()
	return c.Update(func(cfg *Config) { cfg.Realtime.Loading = l })
}

type SavedFilter struct {
	Name        string            `json:"name"`
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
	Search      string            `json:"search,omitempty"`
}

// dropFilterCopies removes what the web app did until December 2026: saving a
// filter wrote those of all clusters and those of the cluster into the chosen
// one of the two lists, so that a list showed them twice. Which of the two a
// copy was saved for is not known, so that of all clusters stays. It is done once
// (FilterCopiesDropped): what is in both lists later, the user saved for both.
func (c *Config) dropFilterCopies() {
	if c.FilterCopiesDropped {
		return
	}
	c.FilterCopiesDropped = true
	without := func(lists map[string][]SavedFilter, all map[string][]SavedFilter) {
		for gvr, filters := range lists {
			var kept []SavedFilter
			for _, f := range filters {
				same := func(o SavedFilter) bool {
					return o.Name == f.Name && o.Search == f.Search && maps.Equal(o.Labels, f.Labels) && maps.Equal(o.Annotations, f.Annotations)
				}
				if !slices.ContainsFunc(kept, same) && !slices.ContainsFunc(all[gvr], same) {
					kept = append(kept, f)
				}
			}
			if lists[gvr] = kept; len(kept) == 0 {
				delete(lists, gvr)
			}
		}
	}
	without(c.SavedFilters, nil)
	for _, cp := range c.Clusters {
		if cp != nil {
			without(cp.SavedFilters, c.SavedFilters)
		}
	}
}

type SavedPortForward struct {
	ID         string `json:"id"`
	Namespace  string `json:"namespace"`
	Resource   string `json:"resource"`
	TargetKind string `json:"targetKind"`
	TargetName string `json:"targetName"`
	TargetGVR  string `json:"targetGVR,omitempty"`
	LocalPort  int    `json:"localPort"`
	// Address is the local one it listens on, "" for the loopback ones.
	Address    string `json:"address,omitempty"`
	RemotePort int    `json:"remotePort"`
	Enabled    bool   `json:"enabled"`
}

// RealtimeConfig tunes the server-side list engine (docs/REALTIME_REDESIGN.md,
// sections 3.3 and 5.4). Zero values mean the defaults; read it through
// RealtimeSettings.
type RealtimeConfig struct {
	// Estimated bytes all caches may hold together; negative disables the
	// budget.
	CacheBudgetBytes int64 `json:"cacheBudgetBytes,omitempty"`
	// How long an unused cache stays warm.
	GraceSeconds int `json:"graceSeconds,omitempty"`
	// User-defined CEL columns by GVR ("core.v1.pods"), computed on the
	// server like descriptor columns.
	UserColumns map[string][]UserColumn `json:"userColumns,omitempty"`
	// WatchList takes initial snapshots with a streaming watch
	// (sendInitialEvents) instead of a list from the API server's watch
	// cache. Read when the engine starts.
	WatchList bool `json:"watchList,omitempty"`
	// Load plans' global defaults; ClusterPrefs.Realtime overrides them.
	Loading LoadingConfig `json:"loading,omitzero"`
}

// UserColumn mirrors resource.Column, which this package cannot import.
type UserColumn struct {
	ID         string            `json:"id,omitempty"`
	Name       string            `json:"name"`
	Expr       string            `json:"expr"`
	RenderType string            `json:"renderType,omitempty"`
	Width      int               `json:"width,omitempty"`
	Align      string            `json:"align,omitempty"`
	Hidden     bool              `json:"hidden,omitempty"`
	SortExpr   string            `json:"sortExpr,omitempty"`
	Inputs     map[string]string `json:"inputs,omitempty"`
}

const (
	DefaultCacheBudgetBytes int64 = 1 << 30
	DefaultGraceSeconds           = 120
)

// RealtimeSettings is RealtimeConfig with defaults applied, deep-copied.
func (c *Config) RealtimeSettings() RealtimeConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.Realtime
	if out.CacheBudgetBytes == 0 {
		out.CacheBudgetBytes = DefaultCacheBudgetBytes
	}
	if out.GraceSeconds <= 0 {
		out.GraceSeconds = DefaultGraceSeconds
	}
	out.UserColumns = copyUserColumns(c.Realtime.UserColumns)
	if v := c.Realtime.Loading.MetadataFirst; v != nil {
		out.Loading.MetadataFirst = new(*v)
	}
	return out
}

func copyUserColumns(m map[string][]UserColumn) map[string][]UserColumn {
	out := make(map[string][]UserColumn, len(m))
	for gvr, cols := range m {
		out[gvr] = slices.Clone(cols)
		for i := range cols {
			out[gvr][i].Inputs = maps.Clone(cols[i].Inputs)
		}
	}
	return out
}

type Config struct {
	// SchemaVersion is CurrentSchemaVersion once per-context state is keyed by
	// context id (migrate.go); a file without one predates ids.
	SchemaVersion   int      `json:"schemaVersion"`
	Theme           string   `json:"theme"`
	KubeconfigPaths []string `json:"kubeconfigPaths"`
	TerminalWebGL   bool     `json:"terminalWebGL"`
	// DisabledPlugins is where they were kept once: plugins.json has them now, for
	// every klados on the computer (plugin.Consents.AdoptDisabled).
	DisabledPlugins    []string `json:"disabledPlugins,omitempty"`
	InsecureRegistries []string `json:"insecureRegistries,omitempty"`
	// KladosColumns are the kinds whose lists show klados' own columns and not
	// those of a plugin's descriptor.
	KladosColumns []string `json:"kladosColumns,omitempty"`
	// InsecureSkipTLSVerify was one switch for every cluster once. Nothing but
	// SplitSkipTLSVerify reads it, which takes it out of the file.
	InsecureSkipTLSVerify bool                          `json:"insecureSkipTLSVerify,omitempty"`
	TLSNotice             *TLSNotice                    `json:"tlsNotice,omitempty"`
	Metrics               map[string]*MetricsConfig     `json:"metrics,omitempty"`
	ColumnPrefs           map[string]*GVRColumnPrefs    `json:"columnPrefs,omitempty"`
	CompactRows           bool                          `json:"compactRows,omitempty"`
	ReadOnly              bool                          `json:"readOnly,omitempty"`
	PortForwards          map[string][]SavedPortForward `json:"portForwards,omitempty"`
	Clusters              map[string]*ClusterPrefs      `json:"clusters,omitempty"`
	Keybindings           map[string]string             `json:"keybindings,omitempty"`
	SavedFilters          map[string][]SavedFilter      `json:"savedFilters,omitempty"`
	FilterCopiesDropped   bool                          `json:"filterCopiesDropped,omitempty"`
	StartupBehavior       string                        `json:"startupBehavior,omitempty"`
	StartupCluster        string                        `json:"startupCluster,omitempty"`
	AccentColor           string                        `json:"accentColor,omitempty"`
	FontSize              int                           `json:"fontSize,omitempty"`
	VolumeBrowser         VolumeBrowserConfig           `json:"volumeBrowser,omitempty"`
	ContainerStateColors  *ContainerStateColors         `json:"containerStateColors,omitempty"`
	Realtime              RealtimeConfig                `json:"realtime,omitzero"`
	Native                NativeConfig                  `json:"native,omitzero"`
	// KnownContexts is the cluster Manager's id memory (cluster.KnownContext).
	KnownContexts []KnownContext `json:"knownContexts,omitempty"`
	// HeldContextNames are the parked names the migration could not tell
	// the context of: a listed file that did not load comes before the
	// name's first definer (parked.go). The one list for both files.
	HeldContextNames []string `json:"heldContextNames,omitempty"`
	// HeldContexts records, per held name, the context its state belongs to
	// and what keeps that in doubt (parked.go).
	HeldContexts map[string]*HeldContext `json:"heldContexts,omitempty"`
	// ParkedOutcomes are merges and discards decided and done in this file
	// whose session.json part is not done yet (parked.go).
	ParkedOutcomes map[string]*ParkedOutcome `json:"parkedOutcomes,omitempty"`
	// LegacyContexts is per-context state parked under a context name, by
	// that name (parked.go).
	LegacyContexts map[string]*LegacyContext `json:"legacyContexts,omitempty"`

	mu   deadlock.Mutex
	path string
	emit func(string, any)
	// raw is the file as last read or written; saves keep what it has that
	// this version does not declare (statefile.KeepUnknown).
	raw []byte
	// needsBackup: the file on disk is from before CurrentSchemaVersion and
	// is copied aside before this process first rewrites it.
	needsBackup bool
	// writeBlocked, when set, refuses every save: the file is from a newer
	// version, or its backup failed.
	writeBlocked error
	// unsaved: the last save failed, so this process has what the file lacks.
	unsaved bool
	// detached: LoadDetached; a save changes only this process.
	detached bool
	// theirs is what the klados that has the file saved last, as of seen, the file's
	// text; nil unless this is a second one (LoadSecond).
	theirs, seen []byte
	// loaded is what LoadDetached read, for a Layered that follows the file.
	loaded []byte
	// owner says before each save whether the file is this klados' (askOwnerLocked),
	// and mark whether it was since the last one. Without an owner it is.
	owner *statefile.Owner
	mark  string
	// layers has an Overlay over this Config, nil for none.
	layers *Layered
}

// NativeConfig is for the native client alone.
type NativeConfig struct {
	// Sizes are those of its components that the user changed, in pixels, by their ids
	// (internal/native/look/sizes.go).
	Sizes map[string]float64 `json:"sizes,omitempty"`
}

func DefaultConfig() *Config {
	return &Config{
		SchemaVersion:       CurrentSchemaVersion,
		Theme:               "system",
		KubeconfigPaths:     []string{},
		VolumeBrowser:       defaultVolumeBrowser(),
		FilterCopiesDropped: true,
	}
}

func configPath() (string, error) {
	return xdg.ConfigFile(filepath.Join("klados", "config.json"))
}

// Load reads config.json, for the one klados that may write it
// (services.LoadState).
func Load() (*Config, error) { return load(false) }

// LoadDetached reads config.json as Load does, for a process that runs beside
// the klados that owns the file: the file is never written, backed up or moved
// aside. A change (a migration, the id memory, Update) applies to this process
// only and succeeds, so that everything works as usual until it exits. What the
// owner writes later comes in with Layered.Follow only.
//
// Two owners would undo each other's changes: a save writes the whole config
// as this process knows it.
func LoadDetached() (*Config, error) {
	c, err := load(true)
	if err != nil {
		return nil, err
	}
	c.seen = c.raw
	c.loaded, err = c.currentLocked()
	return c, err
}

func load(detached bool) (*Config, error) {
	p, err := configPath()
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			slox.Info(context.Background(), "config not found, using defaults", "path", p)
			cfg := DefaultConfig()
			cfg.path, cfg.detached = p, detached
			return cfg, nil
		}
		return nil, err
	}

	cfg := &Config{}
	if err := json.Unmarshal(data, cfg); err != nil && detached {
		slox.Error(context.Background(), "config file is corrupt, left as it is; started with defaults", "path", p, "error", err)
		cfg = DefaultConfig()
	} else if err != nil {
		aside, moveErr := statefile.SetAside(p)
		if moveErr != nil {
			return nil, fmt.Errorf("config %s is corrupt (%w) and could not be moved aside: %w", p, err, moveErr)
		}
		slox.Error(context.Background(), "config file is corrupt, moved it aside and started with defaults", "path", p, "movedTo", aside, "error", err)
		cfg = DefaultConfig()
	} else {
		if reflect.ValueOf(cfg.VolumeBrowser).IsZero() { // a file from before there was one
			cfg.VolumeBrowser = defaultVolumeBrowser()
		}
		cfg.dropFilterCopies()
		cfg.raw = data
		cfg.checkVersion(p)
	}
	cfg.path, cfg.detached = p, detached
	slox.Debug(context.Background(), "config loaded", "path", p)
	return cfg, nil
}

func (c *Config) Save() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.saveLocked()
}

func (c *Config) saveLocked() (err error) {
	defer func() { c.unsaved = err != nil }()
	if c.path == "" {
		p, err := configPath()
		if err != nil {
			return err
		}
		c.path = p
	}

	if !c.detached && c.writeBlocked == nil {
		if err := c.askOwnerLocked(); err != nil {
			return err
		}
	}
	if c.writeBlocked != nil {
		return c.writeBlocked
	}

	if !c.detached {
		if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
			return err
		}
		if err := c.backupLocked(); err != nil {
			return err
		}
	}

	data, err := c.currentLocked()
	if err != nil {
		return err
	}

	if !c.detached {
		if err := statefile.Write(c.path, data, statefile.Mode(c.path, 0o600)); err != nil {
			slox.Error(context.Background(), "config save failed", "path", c.path, "error", err)
			return err
		}
	}
	c.raw = data
	if c.emit != nil {
		c.emit("config:updated", nil)
	}
	return nil
}

func (c *Config) SetEmit(fn func(string, any)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.emit = fn
}

func (c *Config) Update(fn func(*Config)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn(c)
	return c.saveLocked()
}

func (c *Config) Read(fn func(*Config)) {
	c.mu.Lock()
	fn(c)
	c.mu.Unlock()
}

// Snapshot is a deep copy of a Config for readers. It has none of Config's
// methods, so it can never be saved over the real file.
type Snapshot Config

func (c *Config) Snapshot() (*Snapshot, error) {
	c.mu.Lock()
	data, err := json.Marshal(c)
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	snap := &Snapshot{}
	if err := json.Unmarshal(data, snap); err != nil {
		return nil, err
	}
	return snap, nil
}
