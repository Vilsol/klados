package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/statefile"
)

// LockFile is what a klados that writes config.json holds (services.LoadState).
func LockFile() string { return filepath.Join(xdg.ConfigHome, "klados", "config.json.lock") }

var merging = statefile.Rules{
	Keys:     []string{"id", "name"},
	Protects: []string{"readOnly", "promptBeforeSpawn"},
	Maps:     []string{"savedFilters", "columnPrefs", "userColumns"},
}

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
// otherwise, or if it protects more (keepProtection). With own the other one has
// ended: the file is this klados' from now on, and gets what was changed here.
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
		theirs, err := c.mergeLocked(c.theirs, fresh, false)
		if err != nil {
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

// SetOwner has each save ask first whether the file is still this klados'. mark is
// what owner.Check gave before the file was read.
func (c *Config) SetOwner(owner *statefile.Owner, mark string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.owner, c.mark = owner, mark
}

func (c *Config) Owner() *statefile.Owner {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.owner
}

// askOwnerLocked is for before a write. If the file was not this klados' all the
// time, it takes in what another one saved in it since. If that one still has it,
// this is a second klados from now on, and nothing is written.
func (c *Config) askOwnerLocked() error {
	mark, err := c.owner.Check()
	if err == nil && mark == c.mark {
		return nil
	}
	second := errors.Is(err, statefile.ErrOwned)
	fresh, err := load(second)
	if err != nil {
		return err
	}
	if fresh.raw != nil && !bytes.Equal(fresh.raw, c.raw) {
		base := c.raw
		if base == nil {
			if base, err = json.Marshal(DefaultConfig()); err != nil {
				return err
			}
		}
		if _, err := c.mergeLocked(base, fresh, true); err != nil {
			return err
		}
		c.needsBackup, c.writeBlocked = fresh.needsBackup, fresh.writeBlocked
	}
	c.mark = mark
	if !second {
		return nil
	}
	on := fresh.forwardsOff()
	for _, forwards := range c.PortForwards {
		for i := range forwards {
			forwards[i].Enabled = forwards[i].Enabled && !on[forwards[i].ID]
		}
	}
	c.theirs, err = fresh.currentLocked()
	c.seen, c.detached = fresh.raw, true
	return err
}

// mergeLocked takes in fresh, which another klados made of base, and gives it as
// JSON. Of two changes of one value the newer one holds, which with here is that of
// this klados.
func (c *Config) mergeLocked(base []byte, fresh *Config, here bool) ([]byte, error) {
	theirs, err := fresh.currentLocked()
	if err != nil {
		return nil, err
	}
	mine, err := c.currentLocked()
	if err != nil {
		return nil, err
	}
	newer, older := theirs, mine
	if here {
		newer, older = mine, theirs
	}
	merged, err := merging.Merge(base, newer, older)
	if err != nil {
		return nil, err
	}
	if merged, err = keepProtection(merged, base, theirs, mine); err != nil {
		return nil, err
	}
	if err := c.replaceLocked(merged); err != nil {
		return nil, err
	}
	c.raw = fresh.raw // that much of the file is known here
	return theirs, nil
}

// keepProtection has merged, which statefile.Merge made of base and what the two
// klados made of it, protect at least as either of them does: of two changes of one
// value the one that protects holds, and nothing that one of them took out comes
// back without its protection because the other changed something beside it.
func keepProtection(merged, base, first, second []byte) ([]byte, error) {
	var trees [4]map[string]any
	for i, data := range [][]byte{merged, base, first, second} {
		if err := decode(data, &trees[i]); err != nil {
			return nil, err
		}
	}
	out := trees[0]
	// The first one gave the one switch to the clusters it applied to. The second one
	// had done so as well, and may have seen others.
	split := find(trees[1], at("", skipTLSVerify)) == true && find(trees[2], at("", skipTLSVerify)) != true
	ids := map[string]bool{"": true}
	for _, tree := range trees[1:] {
		clusters, _ := tree["clusters"].(map[string]any)
		for id := range clusters {
			ids[id] = true
		}
	}
	for id := range ids {
		for _, path := range slices.Concat(protects, exposes) {
			if id == "" && slices.Contains(exposes, path) {
				continue
			}
			safe := func(v any) bool { return (v == true) == slices.Contains(protects, path) }
			b, f, s := find(trees[1], at(id, path)), find(trees[2], at(id, path)), find(trees[3], at(id, path))
			want := f
			if f == b && !(split && safe(f)) || f != b && s != b && safe(s) {
				want = s
			}
			if safe(want) && !safe(find(out, at(id, path))) {
				place(out, at(id, path), want)
			}
		}
	}
	return json.Marshal(out)
}
