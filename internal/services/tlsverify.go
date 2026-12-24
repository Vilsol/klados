package services

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session"
)

// Whether klados checks the certificate of an API server is a setting of each
// context (config.ClusterPrefs.InsecureSkipTLSVerify), and off unless the user has
// it on there. insecure-skip-tls-verify of the kubeconfig holds beside it. The
// Manager is told of the setting (Manager.SetSkipTLSVerify) wherever it may have
// changed, by FollowTLSVerify.

// splitSkipTLSVerify gives the one switch for every cluster, which there was once,
// to the contexts it applies to now: the loaded ones, and those remembered of a
// kubeconfig that did not load just now. Whatever comes later is checked, and so
// is what a kubeconfig defines that did not load and that klados never read. The
// user is told until they say that they read it.
func (a *AppService) splitSkipTLSVerify() {
	var on bool
	a.config.Read(func(c *config.Config) { on = c.InsecureSkipTLSVerify })
	if !on {
		return
	}
	var did config.TLSNotice
	did.Kept, did.Unread = a.clusterMgr.VerifiedContexts()
	err := a.config.SplitSkipTLSVerify(did)
	slox.Warn(a.ctx, "TLS verification is a setting of each cluster now: skipped for those of today, on for every other one", "skipped", did.Kept, "unread", did.Unread, "saved", err == nil)
}

func (a *AppService) skipTLSVerify() map[string]bool {
	ids := a.config.SkipsTLSVerify()
	if a.session == nil {
		return ids
	}
	// The native client connects before its own settings lie over config.json.
	a.session.Read(func(s *session.Session) {
		for id := range ids {
			var own *bool
			if text, ok := s.Settings[id]["insecureSkipTLSVerify"]; ok && (json.Unmarshal(text, &own) != nil || own == nil || !*own) {
				delete(ids, id)
			}
		}
	})
	return ids
}

// FollowTLSVerify applies the settings to the connections there are: one that was
// made with the check and has none now, or the other way round, is made anew, and
// what ran over the old one has ended when this returns.
func (a *AppService) FollowTLSVerify() {
	if a == nil || a.clusterMgr == nil {
		return
	}
	a.tlsMu.Lock()
	defer a.tlsMu.Unlock()
	stale, changed := a.clusterMgr.SetSkipTLSVerify(a.skipTLSVerify())
	if len(stale) > 0 {
		slox.Info(a.ctx, "TLS verification changed, reconnecting", "contexts", stale)
		a.reconnectChangedContexts(stale)
	}
	if changed {
		a.Emit("kubeconfigs:updated", a.clusterMgr.ListContexts())
	}
}

// tlsNotice says what splitSkipTLSVerify did, "" for nothing to say.
func (a *AppService) tlsNotice() string {
	var n config.TLSNotice
	names, still := map[string]string{}, a.config.SkipsTLSVerify()
	a.config.Read(func(c *config.Config) {
		if c.TLSNotice != nil {
			n = config.TLSNotice{Kept: slices.Clone(c.TLSNotice.Kept), Unread: slices.Clone(c.TLSNotice.Unread)}
		}
		for _, k := range c.KnownContexts {
			names[k.ID] = k.Name
		}
	})
	var kept []string
	for _, id := range n.Kept {
		if !still[id] {
			continue
		}
		if kc, ok := a.clusterMgr.LookupContext(cluster.ContextID(id)); ok {
			kept = append(kept, kc.DisplayName)
		} else if name := names[id]; name != "" {
			kept = append(kept, name+" (its kubeconfig is not loaded)")
		}
	}
	if len(kept)+len(n.Unread) == 0 {
		return ""
	}
	text := "Skipping TLS verification was one setting for all clusters, and is one of each cluster now."
	if len(kept) > 0 {
		text += fmt.Sprintf(" Klados still does not check the certificate of %s. Turn the check on in the settings of each cluster that does not need this.", strings.Join(kept, ", "))
	}
	text += " Every other cluster is checked."
	if len(n.Unread) > 0 {
		text += fmt.Sprintf(" So are those of kubeconfigs that could not be read: %s.", strings.Join(n.Unread, ", "))
	}
	return text
}

// DismissTLSNotice is said once the user has read KubeconfigIssues.TLSNotice.
func (c *ClusterService) DismissTLSNotice() error {
	return c.appService.config.Update(func(c *config.Config) { c.TLSNotice = nil })
}
