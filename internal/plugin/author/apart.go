package author

import (
	"os"
	"path/filepath"

	"github.com/adrg/xdg"
)

// Apart points the process at empty folders of its own until back is called: a
// plugin that runs here has the name of one that may be installed, and must find
// and change nothing of it, nor of klados' settings.
func Apart() (back func(), err error) {
	dir, err := os.MkdirTemp("", "klados-plugin-")
	if err != nil {
		return nil, err
	}
	was := map[string]string{}
	back = func() {
		for key, value := range was {
			if value == "" {
				_ = os.Unsetenv(key)
			} else {
				_ = os.Setenv(key, value)
			}
		}
		xdg.Reload()
		_ = os.RemoveAll(dir)
	}
	for key, sub := range map[string]string{"XDG_CONFIG_HOME": "config", "XDG_STATE_HOME": "state", "XDG_DATA_HOME": "data", "XDG_CACHE_HOME": "cache"} {
		was[key] = os.Getenv(key)
		if err := os.Setenv(key, filepath.Join(dir, sub)); err != nil {
			back()
			return nil, err
		}
	}
	xdg.Reload()
	return back, nil
}
