package ui

import (
	"context"
	"fmt"
	"strings"
)

// How the objects of references are (docs/PLUGIN_UI.md, 4.3.10): the dot that the
// list of the kind has. klados reads it for the user, with the user's rights, and
// it goes into the model alone: no expression reads it.

// MaxHealth bounds the objects whose health one panel shows.
const MaxHealth = 100

// HealthReader is a Resolver that knows how objects are.
type HealthReader interface {
	// Health is how an object is, nil if its kind does not say. beside is how many
	// objects of its kind and namespace the panel asks for, itself included.
	Health(ctx context.Context, ref ObjectRef, beside int) (*Health, error)
}

// withoutHealth are kinds that have no status, or none that says how they are: not
// one of them is read.
var withoutHealth = map[string]bool{
	"core.v1.configmaps": true, "core.v1.endpoints": true, "core.v1.events": true, "core.v1.limitranges": true, "core.v1.podtemplates": true, "core.v1.secrets": true, "core.v1.serviceaccounts": true,
	"discovery.k8s.io.v1.endpointslices": true, "networking.k8s.io.v1.ingressclasses": true, "networking.k8s.io.v1.networkpolicies": true,
	"scheduling.k8s.io.v1.priorityclasses": true, "node.k8s.io.v1.runtimeclasses": true, "coordination.k8s.io.v1.leases": true,
	"storage.k8s.io.v1.storageclasses": true, "storage.k8s.io.v1.csidrivers": true, "storage.k8s.io.v1.csinodes": true,
	"admissionregistration.k8s.io.v1.mutatingwebhookconfigurations": true, "admissionregistration.k8s.io.v1.validatingwebhookconfigurations": true,
}

func (ev *ev) wantHealth(n *pnode, ref *Ref) {
	if n.litBool("health", false) && ref.GVR != "" && (ref.Served == nil || *ref.Served) && !withoutHealth[ref.GVR] && !strings.HasPrefix(ref.GVR, "rbac.authorization.k8s.io.") {
		ev.dots = append(ev.dots, ref)
	}
}

// health asks for what the drawn references want to show, and shows what is known.
func (ev *ev) health() {
	asked, beside := map[string]SourceRequest{}, map[string]int{}
	group := func(r ObjectRef) string { return r.GVR + "|" + r.Namespace }
	more := false
	for _, ref := range ev.dots {
		req := SourceRequest{Kind: "health", Lookup: ObjectRef{Context: ev.in.Host.ClusterID, GVR: ref.GVR, Namespace: ref.Namespace, Name: ref.Name}}
		key := req.Identity()
		if _, ok := asked[key]; !ok {
			if len(asked) == MaxHealth {
				more = true
				continue
			}
			req.Name, req.Key = key, key
			asked[key] = req
			beside[group(req.Lookup)]++
		}
		if got := ev.in.Reads[key]; got.State == DataReady {
			if h, _ := got.Value.(*Health); h != nil {
				ref.Health = &Health{Level: h.Level, Reason: ev.out(h.Reason)}
			}
		}
	}
	if more {
		ev.notice(fmt.Sprintf("Only the first %d objects here say how they are.", MaxHealth))
	}
	for key, req := range asked {
		if ev.reads == nil {
			ev.reads = map[string]SourceRequest{}
		}
		req.Beside = beside[group(req.Lookup)]
		ev.reads[key] = req
	}
}

func resolveHealth(ctx context.Context, req SourceRequest, r Resolver) DataResult {
	of, ok := r.(HealthReader)
	if !ok {
		return DataResult{State: DataUnavailable, Error: "nothing here knows how objects are"}
	}
	h, err := of.Health(ctx, req.Lookup, req.Beside)
	if err != nil {
		return failedRead(err, "get", req.Lookup.GVR)
	}
	return DataResult{State: DataReady, Value: h}
}
