package services

import (
	"context"
	"fmt"
	"regexp"
	"slices"

	"github.com/Vilsol/klados/internal/config"
)

var hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

type ConfigService struct {
	ctx    context.Context
	config *config.Config
	appSvc *AppService
}

func NewConfigService(ctx context.Context, cfg *config.Config) *ConfigService {
	return &ConfigService{ctx: ctx, config: cfg}
}

// SetAppService wires the event emitter used for config:updated broadcasts.
func (c *ConfigService) SetAppService(appSvc *AppService) {
	c.appSvc = appSvc
}

func (c *ConfigService) GetTheme() string {
	var v string
	c.config.Read(func(cfg *config.Config) { v = cfg.Theme })
	return v
}

func (c *ConfigService) SetTheme(theme string) error {
	switch theme {
	case "dark", "light", "system":
	default:
		return fmt.Errorf("invalid theme: %q", theme)
	}

	return c.config.Update(func(cfg *config.Config) {
		cfg.Theme = theme
	})
}

func (c *ConfigService) GetTerminalWebGL() bool {
	var v bool
	c.config.Read(func(cfg *config.Config) { v = cfg.TerminalWebGL })
	return v
}

func (c *ConfigService) SetTerminalWebGL(enabled bool) error {
	return c.config.Update(func(cfg *config.Config) {
		cfg.TerminalWebGL = enabled
	})
}

func (c *ConfigService) GetInsecureSkipTLSVerify() bool {
	var v bool
	c.config.Read(func(cfg *config.Config) { v = cfg.InsecureSkipTLSVerify })
	return v
}

func (c *ConfigService) SetInsecureSkipTLSVerify(skip bool) error {
	return c.config.Update(func(cfg *config.Config) {
		cfg.InsecureSkipTLSVerify = skip
	})
}

func (c *ConfigService) GetColumnPrefs(gvr string) *config.GVRColumnPrefs {
	var result *config.GVRColumnPrefs
	c.config.Read(func(cfg *config.Config) { result = cfg.ColumnPrefs[gvr].Clone() })
	return result
}

func (c *ConfigService) SetColumnPrefs(gvr string, prefs *config.GVRColumnPrefs) error {
	return c.config.Update(func(cfg *config.Config) {
		if cfg.ColumnPrefs == nil {
			cfg.ColumnPrefs = make(map[string]*config.GVRColumnPrefs)
		}
		cfg.ColumnPrefs[gvr] = prefs
	})
}

func (c *ConfigService) DeleteColumnPrefs(gvr string) error {
	return c.config.Update(func(cfg *config.Config) {
		delete(cfg.ColumnPrefs, gvr)
	})
}

func (c *ConfigService) GetCompactRows() bool {
	var v bool
	c.config.Read(func(cfg *config.Config) { v = cfg.CompactRows })
	return v
}

func (c *ConfigService) SetCompactRows(compact bool) error {
	return c.config.Update(func(cfg *config.Config) {
		cfg.CompactRows = compact
	})
}

func (c *ConfigService) SetRealtimeLoading(l config.LoadingConfig) error {
	return c.config.SetRealtimeLoading(l)
}

func (c *ConfigService) GetConfig() (*config.Snapshot, error) {
	snap, err := c.config.Snapshot()
	if err != nil {
		return nil, err
	}
	// The id memory holds kubeconfig paths and API server URLs, and legacy
	// state is not the frontend's: neither leaves the backend.
	snap.KnownContexts = nil
	snap.LegacyContexts = nil
	// The frontend reads a context's state under a held name only while
	// that name's state is in effect for it (AppService.placeHeld): a held
	// name in effect for no context is listed as no held name.
	if c.appSvc != nil && c.appSvc.clusterMgr != nil {
		snap.HeldContextNames = slices.DeleteFunc(snap.HeldContextNames, func(n string) bool {
			_, ok := c.appSvc.heldContext(n)
			return !ok
		})
	}
	return snap, nil
}

func (c *ConfigService) Startup(_ context.Context) error {
	if c.appSvc != nil {
		c.config.SetEmit(c.appSvc.Emit)
	}
	return nil
}

func (c *ConfigService) Shutdown() error {
	return nil
}

// GetResolvedPrefs is the context's settings as they apply; ReadOnly is
// the guard the backend enforces (AppService.ReadOnly).
func (c *ConfigService) GetResolvedPrefs(ctxName string) config.ResolvedPrefs {
	resolved := c.config.ResolveForCluster(c.appSvc.stateKey(ctxName))
	resolved.ReadOnly = c.appSvc.readOnlyBy(func(key string) bool { return c.config.ResolveForCluster(key).ReadOnly }, ctxName)
	return resolved
}

func (c *ConfigService) SetAccentColor(color string) error {
	if color != "" && !hexColorRe.MatchString(color) {
		return fmt.Errorf("invalid hex color: %q", color)
	}
	return c.config.Update(func(cfg *config.Config) {
		cfg.AccentColor = color
	})
}

func (c *ConfigService) SetContainerStateColors(colors *config.ContainerStateColors) error {
	if colors == nil {
		colors = &config.ContainerStateColors{}
	}
	for _, v := range []string{colors.Creating, colors.Starting, colors.Healthy} {
		if v != "" && !hexColorRe.MatchString(v) {
			return fmt.Errorf("invalid hex color: %q", v)
		}
	}
	cleared := *colors == config.ContainerStateColors{}
	return c.config.Update(func(cfg *config.Config) {
		if cleared {
			cfg.ContainerStateColors = nil
			return
		}
		cp := *colors
		cfg.ContainerStateColors = &cp
	})
}

func (c *ConfigService) SetFontSize(size int) error {
	return c.config.Update(func(cfg *config.Config) {
		cfg.FontSize = size
	})
}

func (c *ConfigService) SetStartupBehavior(behavior string, cluster string) error {
	switch behavior {
	case "last", "chooser", "specific":
	default:
		return fmt.Errorf("invalid startup behavior: %q", behavior)
	}
	// The settings page picks a listed context (its id); any other value
	// (a context of a missing file, a hand-edited one) is stored as given,
	// never refused. Nothing acts on the startup cluster today.
	var err error
	c.appSvc.inState(func() {
		if cluster != "" {
			if key, kerr := c.appSvc.writeKey(cluster); kerr == nil {
				cluster = key
			}
		}
		err = c.config.Update(func(cfg *config.Config) {
			cfg.StartupBehavior = behavior
			cfg.StartupCluster = cluster
		})
	})
	return err
}

func (c *ConfigService) SetKeybinding(actionID string, keys string) error {
	return c.config.Update(func(cfg *config.Config) {
		if cfg.Keybindings == nil {
			cfg.Keybindings = make(map[string]string)
		}
		if keys == "" {
			delete(cfg.Keybindings, actionID)
		} else {
			cfg.Keybindings[actionID] = keys
		}
	})
}

func (c *ConfigService) ResetKeybindings() error {
	return c.config.Update(func(cfg *config.Config) {
		cfg.Keybindings = nil
	})
}

func (c *ConfigService) GetClusterPrefs(ctxName string) *config.ClusterPrefs {
	ctxName = c.appSvc.stateKey(ctxName)
	var result *config.ClusterPrefs
	c.config.Read(func(cfg *config.Config) {
		if cfg.Clusters != nil {
			result = cfg.Clusters[ctxName].Clone()
		}
	})
	return result
}

func (c *ConfigService) SetClusterPrefs(ctxName string, prefs *config.ClusterPrefs) error {
	return c.appSvc.writeState(ctxName, func(ctxName string) error {
		return c.config.Update(func(cfg *config.Config) {
			if cfg.Clusters == nil {
				cfg.Clusters = make(map[string]*config.ClusterPrefs)
			}
			cfg.Clusters[ctxName] = prefs
		})
	})
}

func (c *ConfigService) UpdateClusterSettings(ctxName string, patch config.ClusterSettingsPatch) error {
	return c.appSvc.writeState(ctxName, func(key string) error {
		return c.config.UpdateClusterSettings(key, patch)
	})
}

func (c *ConfigService) DeleteClusterPrefs(ctxName string) error {
	var err error
	c.appSvc.inState(func() {
		key := c.appSvc.stateKey(ctxName)
		err = c.config.Update(func(cfg *config.Config) {
			delete(cfg.Clusters, key)
		})
	})
	return err
}

func (c *ConfigService) GetSavedFilters(gvr string) []config.SavedFilter {
	var result []config.SavedFilter
	c.config.Read(func(cfg *config.Config) {
		if cfg.SavedFilters != nil {
			result = config.CloneSavedFilters(cfg.SavedFilters[gvr])
		}
	})
	return result
}

func (c *ConfigService) SetSavedFilters(gvr string, filters []config.SavedFilter) error {
	return c.config.Update(func(cfg *config.Config) {
		if cfg.SavedFilters == nil {
			cfg.SavedFilters = make(map[string][]config.SavedFilter)
		}
		if len(filters) == 0 {
			delete(cfg.SavedFilters, gvr)
		} else {
			cfg.SavedFilters[gvr] = filters
		}
	})
}

func (c *ConfigService) SetVolumeBrowser(vb *config.VolumeBrowserConfig) error {
	return c.config.Update(func(cfg *config.Config) {
		if vb == nil {
			cfg.VolumeBrowser = config.VolumeBrowserConfig{}
			return
		}
		cfg.VolumeBrowser = *vb
	})
}

func (c *ConfigService) SetClusterSavedFilters(ctxName string, gvr string, filters []config.SavedFilter) error {
	return c.appSvc.writeState(ctxName, func(ctxName string) error {
		return c.config.Update(func(cfg *config.Config) {
			if cfg.Clusters == nil {
				cfg.Clusters = make(map[string]*config.ClusterPrefs)
			}
			cp := cfg.Clusters[ctxName]
			if cp == nil {
				cp = &config.ClusterPrefs{}
				cfg.Clusters[ctxName] = cp
			}
			if cp.SavedFilters == nil {
				cp.SavedFilters = make(map[string][]config.SavedFilter)
			}
			if len(filters) == 0 {
				delete(cp.SavedFilters, gvr)
			} else {
				cp.SavedFilters[gvr] = filters
			}
		})
	})
}
