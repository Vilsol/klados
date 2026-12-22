package services

import (
	"slices"
	"sync"
	"time"
)

// maxRecent is how many actions of a plugin are remembered, until klados ends.
// The log has them all.
const maxRecent = 100

// RecentAction is what became of an action that changes a cluster, with no
// value and no text of the plugin.
type RecentAction struct {
	Time    time.Time `json:"time"`
	Action  string    `json:"action"`
	Kind    string    `json:"kind"`
	Context string    `json:"context"`
	Cluster string    `json:"cluster"`
	GVR     string    `json:"gvr,omitzero"`
	// Namespace, Name and UID are missing for a target that klados did not find
	// on the cluster, nor sent there.
	Namespace string `json:"namespace,omitzero"`
	Name      string `json:"name,omitzero"`
	UID       string `json:"uid,omitzero"`
	// Changes are the paths a patch changes, or what a command sent.
	Changes   []string     `json:"changes,omitzero"`
	Confirmed bool         `json:"confirmed,omitzero"`
	Undo      bool         `json:"undo,omitzero"`
	Status    ActionStatus `json:"status"`
	Refusal   RefusalCode  `json:"refusal,omitzero"`
}

type recentActions struct {
	mu       sync.Mutex
	byPlugin map[string][]RecentAction
}

func (r *recentActions) add(plugin string, a RecentAction) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byPlugin == nil {
		r.byPlugin = map[string][]RecentAction{}
	}
	list := append(r.byPlugin[plugin], a)
	r.byPlugin[plugin] = slices.Delete(list, 0, max(0, len(list)-maxRecent))
}

// RecentActions are the newest actions of a plugin that changed a cluster, or
// were to, the newest first.
func (s *PluginService) RecentActions(plugin string) []RecentAction {
	s.recent.mu.Lock()
	defer s.recent.mu.Unlock()
	out := slices.Clone(s.recent.byPlugin[plugin])
	slices.Reverse(out)
	return out
}
