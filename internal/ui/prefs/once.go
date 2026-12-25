package prefs

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
)

// Once are settings of the page Volumes for one volume browser pod: they begin with
// what holds for the context, and what is changed is for that pod alone.
type Once struct {
	*Model
	store Store
	of    cluster.ContextID
	own   map[string]any
}

// ForOnePod are those of a pod in a context.
func ForOnePod(store Store, of cluster.ContextID, changed func()) *Once {
	o := &Once{store: store, of: of, own: map[string]any{}}
	o.Model = New(o, changed)
	o.all = slices.DeleteFunc(slices.Clone(All), func(s Setting) bool {
		return s.Page != Volumes || s.Path == "volumeBrowser/promptBeforeSpawn" || s.Path == "volumeBrowser/orphanCleanupOnStartup"
	})
	return o
}

func (o *Once) Setting(_ cluster.ContextID, path string) config.Value {
	v := o.store.Setting(o.of, path)
	if all := o.store.Setting("", path); v.Now == nil {
		v.Now, v.Locked = all.Now, v.Locked || all.Locked
	}
	v.File, v.Own = nil, false
	if own, ok := o.own[path]; ok {
		v.Now, _ = json.Marshal(own)
	}
	return v
}

func (o *Once) SaveSetting(id cluster.ContextID, path string, value any) error {
	if value == nil { // what klados has without a setting
		value = o.all[slices.IndexFunc(o.all, func(s Setting) bool { return s.Path == path })].Default
	}
	if o.Setting(id, path).Locked && value != true {
		return errors.New("config.json protects with this")
	}
	o.own[path] = value
	return nil
}

func (o *Once) ResetSetting(_ cluster.ContextID, path string) { delete(o.own, path) }

// Settled says whether all that was typed is a value.
func (o *Once) Settled() bool { return len(o.why) == 0 }

// Browser is what was changed.
func (o *Once) Browser() (cfg config.VolumeBrowserConfig, err error) {
	changed := map[string]any{}
	for path, v := range o.own {
		if v == "" { // nothing: no limits, any node
			v = map[string]any{}
			if path == "volumeBrowser/tolerations" {
				v = []any{}
			}
		}
		changed[path[len("volumeBrowser/"):]] = v
	}
	data, err := json.Marshal(changed)
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal(data, &cfg)
	return cfg, err
}
