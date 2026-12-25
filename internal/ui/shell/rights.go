package shell

import (
	"strings"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
)

// Refused is why the cluster does not let the user do action to any of the
// objects of a kind (services.AppService.Refusal has the actions). It is "" too
// while that is not known: ask it for what the user opened, not for every row.
// What says ReadOnly comes first.
func (s *Shell) Refused(id cluster.ContextID, action, gvr string, objects ...realtime.ObjectKey) string {
	why := s.b.Refused(id, bulkRight(action), gvr, services.Judged(objects, objectName)...)
	if why == "" {
		return ""
	}
	return strings.ToLower(why[:1]) + why[1:]
}

// bulkRight is what services.AppService.Refusal calls an action of this client: all
// its changes go through Bulk.
func bulkRight(action string) string {
	if action == string(services.BulkScale) {
		return "bulk-scale"
	}
	return action
}

func objectName(k realtime.ObjectKey) services.ObjectName {
	return services.ObjectName{Namespace: k.Namespace, Name: k.Name}
}

// RefusedSome says which of many objects the cluster will refuse, and how many they
// are, "" for none and while that is not known. If it is all of them Wrong says it.
func (c *Change) RefusedSome() string {
	if len(c.Objects) == 1 {
		return ""
	}
	if c.names == nil {
		for _, k := range c.Objects {
			c.names = append(c.names, objectName(k))
		}
	}
	return c.s.b.RefusedSome(c.id, bulkRight(string(c.Op)), c.gvr, c.names...)
}

// refusedHere is Refused for the cluster on screen.
func (s *Shell) refusedHere(action string, of ObjectID) string {
	return s.Refused(s.Place().Context, action, of.GVR, realtime.ObjectKey{Namespace: of.Namespace, Name: of.Name})
}

// RefusedIn is Refused for something new in the selected namespaces.
func (s *Shell) RefusedIn(action, gvr string) string {
	var in []realtime.ObjectKey
	for _, ns := range s.Snapshot().Selected {
		in = append(in, realtime.ObjectKey{Namespace: ns})
	}
	if in == nil {
		in = []realtime.ObjectKey{{}}
	}
	return s.Refused(s.Place().Context, action, gvr, in...)
}

// RefusedPicks is Refused for the objects that are picked in the list on screen.
func (s *Shell) RefusedPicks(action string) string {
	l := s.List()
	if l.Table.AllPicked() {
		return s.RefusedIn(action, l.GVR)
	}
	return s.Refused(s.Place().Context, action, l.GVR, l.Table.FewPicks()...)
}
