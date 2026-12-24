package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"runtime"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/statefile"
)

const twoForwards = `{"schemaVersion":1,"theme":"dark","fontSize":13,"unknown":1,"portForwards":{"k0123456789":[` +
	`{"id":"a","localPort":8080,"enabled":true},{"id":"b","localPort":8081,"enabled":false}]}}`

// owns is another klados that has the file.
func owns(t *testing.T) *Config {
	t.Helper()
	c, err := Load()
	testza.AssertNoError(t, err)
	return c
}

func enabled(c *Config) map[string]bool {
	out := map[string]bool{}
	c.Read(func(c *Config) {
		for _, of := range c.PortForwards {
			for _, f := range of {
				out[f.ID] = f.Enabled
			}
		}
	})
	return out
}

func TestSecond_FollowsAndWritesNothing(t *testing.T) {
	unchanged := writeConfig(t, twoForwards)
	c, err := LoadSecond()
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, c.Second())
	testza.AssertFalse(t, c.Detached(), "not for good")
	testza.AssertEqual(t, map[string]bool{"a": false, "b": false}, enabled(c), "the first one has the ports")
	events := 0
	c.SetEmit(func(string, any) { events++ })
	changed, err := c.Reread(false)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, changed)
	testza.AssertEqual(t, 0, events)

	on := true
	testza.AssertNoError(t, c.Update(func(c *Config) {
		c.Theme, c.CompactRows = "light", true
		c.Clusters = map[string]*ClusterPrefs{"k0123456789": {ReadOnly: &on}}
		c.PortForwards["k0123456789"][1].Enabled = true
	}))
	unchanged()

	first := owns(t)
	accent := "#112233"
	testza.AssertNoError(t, first.Update(func(c *Config) {
		c.FontSize = 15
		c.Clusters = map[string]*ClusterPrefs{"k0123456789": {AccentColor: &accent}}
		c.PortForwards["k0123456789"] = append(c.PortForwards["k0123456789"][1:], SavedPortForward{ID: "c", Enabled: true})
	}))
	events = 0
	changed, err = c.Reread(false)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, changed)
	testza.AssertEqual(t, 1, events)
	testza.AssertEqual(t, 15, c.FontSize, "what the first one saved")
	testza.AssertEqual(t, accent, *c.Clusters["k0123456789"].AccentColor)
	testza.AssertEqual(t, "light", c.Theme, "what was changed here and not there")
	testza.AssertTrue(t, c.CompactRows)
	testza.AssertTrue(t, *c.Clusters["k0123456789"].ReadOnly, "a protection does not end by a save of the other")
	testza.AssertEqual(t, map[string]bool{"b": true, "c": false}, enabled(c))

	testza.AssertNoError(t, first.Update(func(c *Config) { c.Theme = "system" }))
	_, err = c.Reread(false)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "system", c.Theme, "the later change of one value")
}

func TestSecond_TakesOverWithItsChangesOnly(t *testing.T) {
	writeConfig(t, twoForwards)
	c, err := LoadSecond()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, c.Update(func(c *Config) { c.CompactRows = true }))
	first := owns(t)
	testza.AssertNoError(t, first.Update(func(c *Config) { c.Theme, c.FontSize = "light", 15 }))

	changed, err := c.Reread(true)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, changed)
	testza.AssertFalse(t, c.Second())
	saved := owns(t)
	testza.AssertEqual(t, "light", saved.Theme)
	testza.AssertEqual(t, 15, saved.FontSize)
	testza.AssertTrue(t, saved.CompactRows)
	testza.AssertEqual(t, map[string]bool{"a": true, "b": false}, enabled(saved), "the saved forwards are as the first one had them")
	testza.AssertContains(t, string(saved.raw), `"unknown"`)

	testza.AssertNoError(t, c.Update(func(c *Config) { c.FontSize = 11 }))
	testza.AssertEqual(t, 11, owns(t).FontSize, "it saves from now on")
	changed, err = c.Reread(true)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, changed, "once")
}

// A file that cannot be read any more is no news for a second klados, and is set
// aside, as at a start, by the one that takes over.
func TestSecond_CorruptOrMissingFile(t *testing.T) {
	unchanged := writeConfig(t, `{"schemaVersion":1,"theme":"dark"}`)
	c, err := LoadSecond()
	testza.AssertNoError(t, err)
	unchanged()
	p, err := configPath()
	testza.AssertNoError(t, err)
	unchanged = writeConfig(t, `{"theme":`)
	_, err = c.Reread(false)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "dark", c.Theme)
	unchanged()
	testza.AssertNoError(t, os.Remove(p))
	_, err = c.Reread(false)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "dark", c.Theme)

	testza.AssertNoError(t, os.WriteFile(p, []byte(`{"theme":`), 0o600))
	_, err = c.Reread(true)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "dark", owns(t).Theme)
	aside, err := os.ReadDir(p[:len(p)-len("config.json")])
	testza.AssertNoError(t, err)
	testza.AssertLen(t, aside, 2)

	// One of a newer klados is followed as far as it is understood, and never written.
	unchanged = writeConfig(t, `{"schemaVersion":1,"theme":"dark"}`)
	c, err = LoadSecond()
	testza.AssertNoError(t, err)
	unchanged = writeConfig(t, `{"schemaVersion":99,"theme":"light"}`)
	_, err = c.Reread(true)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "light", c.Theme)
	testza.AssertNotNil(t, c.Update(func(c *Config) { c.Theme = "dark" }))
	unchanged()

	// Once that one is gone, there is nothing to protect.
	c, err = LoadSecond()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.Remove(p))
	_, err = c.Reread(true)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, c.Update(func(c *Config) { c.Theme = "dark" }))
	testza.AssertEqual(t, "dark", owns(t).Theme)
}

// A port-forward that was removed in the second klados does not come back, and
// listen, because the first one had it on.
func TestSecond_ARemovedForwardStaysRemoved(t *testing.T) {
	writeConfig(t, twoForwards)
	c, err := LoadSecond()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, c.Update(func(c *Config) {
		c.PortForwards["k0123456789"] = c.PortForwards["k0123456789"][1:]
	}))
	_, err = c.Reread(true)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, map[string]bool{"b": false}, enabled(owns(t)))
}

// What one klados deleted of a cluster's own filters and columns stays deleted when the
// other one saves some for another kind, also if it was the last one.
func TestSecond_WhatWasDeletedOfAClusterStaysDeleted(t *testing.T) {
	const base = `{"schemaVersion":1,"clusters":{"k1":{"readOnly":true,"savedFilters":{"core.v1.pods":[{"name":"old","search":"a"}]},"columnPrefs":{"core.v1.pods":{"columns":{},"order":["Name"]}}}}}`
	remove := func(c *Config) {
		c.Clusters["k1"].SavedFilters, c.Clusters["k1"].ColumnPrefs = nil, nil
	}
	add := func(c *Config) {
		c.Clusters["k1"].SavedFilters["core.v1.pods"] = append(c.Clusters["k1"].SavedFilters["core.v1.pods"], SavedFilter{Name: "new", Search: "b"})
		c.Clusters["k1"].ColumnPrefs["core.v1.nodes"] = &GVRColumnPrefs{Order: []string{"Age"}}
	}
	for name, does := range map[string]struct{ first, second func(*Config) }{
		"by the first": {remove, add}, "by the second": {add, remove},
	} {
		t.Run(name, func(t *testing.T) {
			writeConfig(t, base)
			second, err := LoadSecond()
			testza.AssertNoError(t, err)
			testza.AssertNoError(t, second.Update(does.second))
			testza.AssertNoError(t, owns(t).Update(does.first))
			_, err = second.Reread(true)
			testza.AssertNoError(t, err)
			saved := owns(t).Clusters["k1"]
			testza.AssertEqual(t, map[string][]SavedFilter{"core.v1.pods": {{Name: "new", Search: "b"}}}, saved.SavedFilters)
			testza.AssertEqual(t, []string{"core.v1.nodes"}, slices.Collect(maps.Keys(saved.ColumnPrefs)))
			testza.AssertTrue(t, *saved.ReadOnly)
		})
	}
}

// What protects a cluster holds if either klados set it, whatever the other one set.
func TestSecond_WhatProtectsHolds(t *testing.T) {
	const own = `{"schemaVersion":1,"clusters":{"k1":{"accentColor":"#112233"}}}`
	on, off := true, false
	protects := func(b *bool) *ClusterPrefs {
		return &ClusterPrefs{ReadOnly: b, VolumeBrowser: &VolumeBrowserConfig{ReadOnly: b, PromptBeforeSpawn: b}}
	}
	for _, takesOver := range []bool{false, true} {
		for _, set := range []struct{ first, second *bool }{{&off, &on}, {&on, &off}, {nil, &on}, {&on, nil}} {
			writeConfig(t, own)
			c, err := LoadSecond()
			testza.AssertNoError(t, err)
			testza.AssertNoError(t, c.Update(func(c *Config) { c.Clusters["k1"] = protects(set.second) }))
			testza.AssertNoError(t, owns(t).Update(func(c *Config) { c.Clusters["k1"] = protects(set.first) }))
			_, err = c.Reread(takesOver)
			testza.AssertNoError(t, err)
			got := c.ResolveForCluster("k1")
			testza.AssertTrue(t, got.ReadOnly)
			testza.AssertTrue(t, *got.VolumeBrowser.ReadOnly)
			testza.AssertTrue(t, *got.VolumeBrowser.PromptBeforeSpawn)
		}
	}
}

// Value by value, the change of one klados holds. Of two changes that one holds that
// protects, and what one of them took out does not come back without it.
func TestSecond_NeverProtectsLess(t *testing.T) {
	const skip, readOnly = `"insecureSkipTLSVerify":`, `"readOnly":`
	cases := []struct {
		name, base, first, second string // of the cluster k1
		want                      string
	}{
		{"the first turned the check on", skip + "true", skip + "false", skip + "true", skip + "false"},
		{"the second did", skip + "true", skip + "true", skip + "false", skip + "false"},
		{"the first turned it off, and the second did nothing", "", skip + "true", "", skip + "true"},
		{"the second turned it off, and the first did nothing", "", "", skip + "true", skip + "true"},
		{"both changed it, the second to on", "", skip + "true", skip + "false", skip + "false"},
		{"both changed it, the first to on", "", skip + "false", skip + "true", skip + "false"},
		{"both turned it off", "", skip + "true", skip + "true", skip + "true"},
		{"the first forgot the cluster, the second changed something else of it", skip + "true", "", skip + `true,"accentColor":"#112233"`, `"accentColor":"#112233"`},
		{"the second forgot it, the first changed something else", skip + "true", skip + `true,"accentColor":"#112233"`, "", `"accentColor":"#112233"`},
		{"read-only, both changed it, the second to on", "", readOnly + "false", readOnly + "true", readOnly + "true"},
		{"read-only, both changed it, the first to on", "", readOnly + "true", readOnly + "false", readOnly + "true"},
		{"read-only, the first turned it off", readOnly + "true", readOnly + "false", readOnly + "true", readOnly + "false"},
	}
	of := func(entry string) string {
		if entry == "" {
			return `{"schemaVersion":1}`
		}
		return `{"schemaVersion":1,"clusters":{"k1":{` + entry + `}}}`
	}
	for _, c := range cases {
		for _, own := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, taking over: %v", c.name, own), func(t *testing.T) {
				writeConfig(t, of(c.base))
				second, err := LoadSecond()
				testza.AssertNoError(t, err)
				second.mu.Lock()
				testza.AssertNoError(t, second.replaceLocked([]byte(of(c.second))))
				second.mu.Unlock()
				testza.AssertNoError(t, os.WriteFile(second.path, []byte(of(c.first)), 0o600))
				_, err = second.Reread(own)
				testza.AssertNoError(t, err)
				got, err := json.Marshal(second.Clusters["k1"])
				testza.AssertNoError(t, err)
				sameJSON(t, json.RawMessage("{"+c.want+"}"), got)
				if own {
					saved, err := json.Marshal(owns(t).Clusters["k1"])
					testza.AssertNoError(t, err)
					sameJSON(t, got, saved)
				}
			})
		}
	}
}

// Two klados that start at once both give the one switch to the clusters there are.
func TestSecond_SplitsTheSameSwitch(t *testing.T) {
	unchanged := writeConfig(t, `{"schemaVersion":1,"insecureSkipTLSVerify":true}`)
	second, err := LoadSecond()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, second.SplitSkipTLSVerify(TLSNotice{Kept: []string{"k1", "k3"}}))
	unchanged()

	first := owns(t)
	testza.AssertNoError(t, first.SplitSkipTLSVerify(TLSNotice{Kept: []string{"k1", "k2"}}))
	want := map[string]bool{"k1": true, "k2": true}
	for _, own := range []bool{false, true} {
		_, err = second.Reread(own)
		testza.AssertNoError(t, err)
		testza.AssertFalse(t, second.InsecureSkipTLSVerify)
		testza.AssertEqual(t, want, second.SkipsTLSVerify(), "as the first one, which has the file, did")
	}
	testza.AssertEqual(t, want, owns(t).SkipsTLSVerify())

	// The other klados ended before it came to it.
	writeConfig(t, `{"schemaVersion":1,"insecureSkipTLSVerify":true}`)
	second, err = LoadSecond()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, second.SplitSkipTLSVerify(TLSNotice{Kept: []string{"k1"}}))
	_, err = second.Reread(true)
	testza.AssertNoError(t, err)
	saved := owns(t)
	testza.AssertFalse(t, saved.InsecureSkipTLSVerify)
	testza.AssertEqual(t, map[string]bool{"k1": true}, saved.SkipsTLSVerify())
	testza.AssertEqual(t, []string{"k1"}, saved.TLSNotice.Kept)
}

// The lock file of the klados that has config.json is removed while it runs.
func TestOwner_LostLockFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nobody removes an open file there")
	}
	// first is a klados as services.LoadState starts it, other another one that has no
	// lock, as another process would be.
	begin := func(t *testing.T) (first, other *Config) {
		t.Helper()
		writeConfig(t, twoForwards)
		owner := statefile.NewOwner(LockFile())
		t.Cleanup(owner.Release)
		mark, err := owner.Check()
		testza.AssertNoError(t, err)
		first = owns(t)
		first.SetOwner(owner, mark)
		testza.AssertNoError(t, first.Update(func(c *Config) { c.CompactRows = true }))
		testza.AssertNoError(t, os.Remove(LockFile()))
		return first, owns(t)
	}
	off := func(c *Config) { c.Theme, c.PortForwards["k0123456789"][0].Enabled = "light", false }

	t.Run("and nobody else has it", func(t *testing.T) {
		first, _ := begin(t)
		testza.AssertNoError(t, first.Update(off))
		testza.AssertFalse(t, first.Second())
		testza.AssertEqual(t, "light", owns(t).Theme)
		testza.AssertEqual(t, map[string]bool{"a": false, "b": false}, enabled(owns(t)))
		_, err := statefile.Own(LockFile())
		testza.AssertErrorIs(t, err, statefile.ErrOwned, "it has the lock again")
	})
	t.Run("and another one saved", func(t *testing.T) {
		first, other := begin(t)
		readOnly := true
		testza.AssertNoError(t, other.Update(func(c *Config) {
			c.Theme, c.FontSize = "system", 15
			c.PortForwards["k0123456789"][1].Enabled = true
			c.Clusters = map[string]*ClusterPrefs{"k0123456789": {ReadOnly: &readOnly}}
		}))
		testza.AssertNoError(t, first.Update(off))
		testza.AssertFalse(t, first.Second())
		for _, c := range []*Config{first, owns(t)} {
			testza.AssertEqual(t, "light", c.Theme, "the later change of one value")
			testza.AssertEqual(t, 15, c.FontSize)
			testza.AssertTrue(t, c.CompactRows)
			testza.AssertTrue(t, *c.Clusters["k0123456789"].ReadOnly)
			testza.AssertEqual(t, map[string]bool{"a": false, "b": true}, enabled(c))
		}
		testza.AssertContains(t, string(first.raw), `"unknown"`)
	})
	t.Run("and another one has it", func(t *testing.T) {
		first, other := begin(t)
		owner, err := statefile.Own(LockFile())
		testza.AssertNoError(t, err)
		testza.AssertNoError(t, other.Update(func(c *Config) { c.FontSize = 15 }))
		testza.AssertNoError(t, first.Update(func(c *Config) { c.Theme = "light" }))
		testza.AssertTrue(t, first.Second())
		testza.AssertEqual(t, 15, first.FontSize)
		testza.AssertEqual(t, "dark", owns(t).Theme, "it writes nothing now")
		testza.AssertNoError(t, other.Update(func(c *Config) { c.PortForwards["k0123456789"][0].Enabled = false }))
		_, err = first.Reread(false)
		testza.AssertNoError(t, err)

		owner.Release()
		_, err = first.Reread(true)
		testza.AssertNoError(t, err)
		saved := owns(t)
		testza.AssertEqual(t, "light", saved.Theme, "kept until it can be saved")
		testza.AssertEqual(t, 15, saved.FontSize)
		testza.AssertEqual(t, map[string]bool{"a": false, "b": false}, enabled(saved))
	})
	t.Run("and a newer one saved", func(t *testing.T) {
		first, _ := begin(t)
		const newer = `{"schemaVersion":99,"theme":"system"}`
		testza.AssertNoError(t, os.WriteFile(first.path, []byte(newer), 0o600))
		testza.AssertNotNil(t, first.Update(off))
		data, err := os.ReadFile(first.path)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, newer, string(data))
	})
}
