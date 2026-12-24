package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
)

// Optional is one field of a patch: absent leaves the stored value alone,
// null clears it (the cluster inherits), anything else replaces it.
type Optional[T any] struct {
	Set   bool
	Value *T
}

func (o *Optional[T]) UnmarshalJSON(b []byte) error {
	o.Set = true
	o.Value = nil
	if string(b) == "null" {
		return nil
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	o.Value = &v
	return nil
}

// ClusterSettingsPatch is the fields of a ClusterPrefs entry the cluster
// settings page edits. An empty string, list or loading value clears like
// null does.
type ClusterSettingsPatch struct {
	DisplayName   Optional[string]              `json:"displayName"`
	AccentColor   Optional[string]              `json:"accentColor"`
	ReadOnly      Optional[bool]                `json:"readOnly"`
	CompactRows   Optional[bool]                `json:"compactRows"`
	FavoriteNS    Optional[[]string]            `json:"favoriteNamespaces"`
	PrometheusURL Optional[string]              `json:"prometheusUrl"`
	VolumeBrowser Optional[VolumeBrowserConfig] `json:"volumeBrowser"`
	// realtime.loading.metadataFirst and realtime.loading.fullSweep.
	MetadataFirst Optional[bool]   `json:"metadataFirst"`
	FullSweep     Optional[string] `json:"fullSweep"`

	InsecureSkipTLSVerify Optional[bool] `json:"insecureSkipTLSVerify"`
}

// UpdateClusterSettings applies p to contextName's entry under the lock, so
// fields other writers own (saved filters, column preferences) are never
// overwritten. The entry is replaced by a patched copy, and the config is
// saved only when the entry changed, or when the last save failed. An unknown
// fullSweep is refused.
func (c *Config) UpdateClusterSettings(contextName string, p ClusterSettingsPatch) error {
	if v := p.FullSweep.Value; v != nil && *v != "" && !IsFullSweep(*v) {
		return fmt.Errorf("unknown fullSweep %q", *v)
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	old := c.Clusters[contextName]
	next := old.Clone()
	if next == nil {
		old, next = &ClusterPrefs{}, &ClusterPrefs{}
	}
	p.apply(next)
	before, err := json.Marshal(old)
	if err != nil {
		return err
	}
	after, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if bytes.Equal(before, after) && !c.unsaved {
		return nil
	}
	if c.Clusters == nil {
		c.Clusters = make(map[string]*ClusterPrefs)
	}
	c.Clusters[contextName] = next
	return c.saveLocked()
}

func (p ClusterSettingsPatch) apply(cp *ClusterPrefs) {
	if p.DisplayName.Set {
		cp.DisplayName = nonEmpty(p.DisplayName.Value)
	}
	if p.AccentColor.Set {
		cp.AccentColor = nonEmpty(p.AccentColor.Value)
	}
	if p.ReadOnly.Set {
		cp.ReadOnly = cloneBoolPtr(p.ReadOnly.Value)
	}
	if p.CompactRows.Set {
		cp.CompactRows = cloneBoolPtr(p.CompactRows.Value)
	}
	if p.InsecureSkipTLSVerify.Set {
		cp.InsecureSkipTLSVerify = cloneBoolPtr(p.InsecureSkipTLSVerify.Value)
	}
	if p.FavoriteNS.Set {
		cp.FavoriteNS = nil
		if v := p.FavoriteNS.Value; v != nil && len(*v) > 0 {
			cp.FavoriteNS = slices.Clone(*v)
		}
	}
	if p.PrometheusURL.Set {
		var m MetricsConfig
		if cp.Metrics != nil {
			m = *cp.Metrics
		}
		m.PrometheusURL = ""
		if v := p.PrometheusURL.Value; v != nil {
			m.PrometheusURL = *v
		}
		cp.Metrics = nil
		if m != (MetricsConfig{}) {
			cp.Metrics = &m
		}
	}
	if p.VolumeBrowser.Set {
		cp.VolumeBrowser = nil
		if v := p.VolumeBrowser.Value; v != nil {
			vb := cloneVolumeBrowser(*v)
			cp.VolumeBrowser = &vb
		}
	}
	if p.MetadataFirst.Set || p.FullSweep.Set {
		var rt ClusterRealtimeConfig
		if cp.Realtime != nil {
			rt = *cp.Realtime
		}
		var l LoadingConfig
		if rt.Loading != nil {
			l = rt.Loading.clone()
		}
		if p.MetadataFirst.Set {
			l.MetadataFirst = cloneBoolPtr(p.MetadataFirst.Value)
		}
		if p.FullSweep.Set {
			l.FullSweep = ""
			if v := p.FullSweep.Value; v != nil {
				l.FullSweep = *v
			}
		}
		rt.Loading = nil
		if l.MetadataFirst != nil || l.FullSweep != "" {
			rt.Loading = &l
		}
		cp.Realtime = nil
		if rt != (ClusterRealtimeConfig{}) {
			cp.Realtime = &rt
		}
	}
}

func nonEmpty(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return new(*s)
}
