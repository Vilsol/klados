package config

import "slices"

const skipTLSVerify = "insecureSkipTLSVerify"

// TLSNotice is what SplitSkipTLSVerify did, until the user has read it.
type TLSNotice struct {
	// Kept are the ids of the contexts that go on without the check.
	Kept []string `json:"kept,omitempty"`
	// Unread are the kubeconfigs of which it is not known what they define: their
	// contexts are checked.
	Unread []string `json:"unread,omitempty"`
}

// SplitSkipTLSVerify ends the switch that skipped TLS verification for every
// cluster: the contexts of did.Kept have it of their own from now on, but for
// one with a value of its own, and no other has it. One write does it all. If
// that fails it holds in this process, and the next start does it again.
//
// An older klados that reads the file afterwards checks every cluster: it knows
// only the switch, and that is gone.
func (c *Config) SplitSkipTLSVerify(did TLSNotice) error {
	return c.Update(func(c *Config) {
		c.InsecureSkipTLSVerify = false
		var kept []string
		for _, id := range did.Kept {
			p := c.Clusters[id].Clone()
			if p == nil {
				p = &ClusterPrefs{}
			}
			if p.InsecureSkipTLSVerify == nil {
				p.InsecureSkipTLSVerify = new(true)
			}
			if !*p.InsecureSkipTLSVerify {
				continue
			}
			if c.Clusters == nil {
				c.Clusters = map[string]*ClusterPrefs{}
			}
			c.Clusters[id] = p
			kept = append(kept, id)
		}
		if len(kept)+len(did.Unread) > 0 {
			c.TLSNotice = &TLSNotice{Kept: kept, Unread: slices.Clone(did.Unread)}
		}
	})
}

// SkipsTLSVerify are the ids that have it on.
func (c *Config) SkipsTLSVerify() map[string]bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]bool{}
	for id, p := range c.Clusters {
		if p != nil && p.InsecureSkipTLSVerify != nil && *p.InsecureSkipTLSVerify {
			out[id] = true
		}
	}
	return out
}
