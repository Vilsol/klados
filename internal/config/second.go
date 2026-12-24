package config

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/statefile"
)

// LockFile is what a klados that writes config.json holds (services.LoadState).
func LockFile() string { return filepath.Join(xdg.ConfigHome, "klados", "config.json.lock") }

var merging = statefile.Rules{Keys: []string{"id", "name"}, Protects: []string{"readOnly", "promptBeforeSpawn"}}

// LoadSecond is LoadDetached for a klados that runs beside the one that has the
// file, until that one ends: Reread takes in what it saves. The saved port-forwards
// are off, as the other klados has their ports.
func LoadSecond() (*Config, error) {
	c, err := LoadDetached()
	if err != nil {
		return nil, err
	}
	c.forwardsOff()
	c.seen = c.raw
	c.theirs, err = c.currentLocked()
	return c, err
}

// forwardsOff switches the saved port-forwards off, and gives the ids of those that
// were on.
func (c *Config) forwardsOff() map[string]bool {
	on := map[string]bool{}
	for _, forwards := range c.PortForwards {
		for i := range forwards {
			if forwards[i].Enabled {
				on[forwards[i].ID], forwards[i].Enabled = true, false
			}
		}
	}
	return on
}

// Second says whether another klados has the file.
func (c *Config) Second() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.theirs != nil
}

// Reread takes in what the other klados saved since the last time, and says whether
// that was anything. A value that it changed holds; what was changed here holds
// otherwise. With own the other one has ended: the file is this klados' from now on,
// and gets what was changed here.
func (c *Config) Reread(own bool) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.theirs == nil {
		return false, nil
	}
	data, err := os.ReadFile(c.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if !own && bytes.Equal(data, c.seen) {
		return false, nil
	}
	load := LoadSecond
	if own {
		load = Load
	}
	fresh, err := load()
	if err != nil {
		return false, err
	}
	// They are off in what is compared: that they are on is no change of the other one.
	on := fresh.forwardsOff()
	if fresh.raw != nil { // else there is no file, or one that cannot be read
		theirs, err := fresh.currentLocked()
		if err != nil {
			return false, err
		}
		mine, err := c.currentLocked()
		if err != nil {
			return false, err
		}
		merged, err := merging.Merge(c.theirs, theirs, mine)
		if err != nil {
			return false, err
		}
		if err := c.replaceLocked(merged); err != nil {
			return false, err
		}
		for _, forwards := range c.PortForwards {
			for i := range forwards {
				forwards[i].Enabled = forwards[i].Enabled || on[forwards[i].ID]
			}
		}
		c.theirs = theirs
	}
	c.seen, c.needsBackup, c.writeBlocked = data, fresh.needsBackup, fresh.writeBlocked
	if own {
		c.theirs, c.detached = nil, false
		if c.saveLocked() == nil {
			return true, nil
		}
	}
	if c.emit != nil {
		c.emit("config:updated", nil)
	}
	return true, nil
}
