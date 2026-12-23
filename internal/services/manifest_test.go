package services

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

// An API server beside the cluster's own may write for a dry run. A trial comes
// before the user's yes, also on a read-only cluster.
func TestTry_NothingIsSentToAnotherAPIServer(t *testing.T) {
	const api, crd = "/apis/apiregistration.k8s.io/v1/apiservices/v1.x.io", "/apis/apiextensions.k8s.io/v1/customresourcedefinitions/widgets.x.io"
	another := map[string]map[string]any{api: {"spec": map[string]any{"service": map[string]any{"name": "s"}}}}
	custom := map[string]map[string]any{crd: {}}
	for name, tc := range map[string]struct {
		objects        map[string]map[string]any
		readOnly, sent bool
	}{
		"another":                        {another, false, false},
		"another, read-only":             {another, true, false},
		"a custom resource, read-only":   {custom, true, true},
		"the user may not know":          {nil, false, true},
		"may not know, but is read-only": {nil, true, false},
	} {
		d := newWriter(t, "pods:"+allVerbs, `- {label: A, copy: metadata.name}`)
		for path, obj := range tc.objects {
			obj["apiVersion"], obj["kind"] = "x", "X"
			d.api.put(path, obj)
		}
		d.svc.appService.forcedReadOnly = tc.readOnly
		widget := func() map[string]any {
			return map[string]any{"apiVersion": "x.io/v1", "kind": "Widget", "metadata": map[string]any{"name": "w", "namespace": "default"}}
		}
		d.svc.resourceSvc.appService = d.svc.appService
		s := d.svc.resourceSvc.For(t.Context())
		_, applied := s.TryApply(d.id, "x.io.v1.widgets", widget())
		_, created := s.TryCreate(d.id, "x.io.v1.widgets", "default", widget())
		testza.AssertEqual(t, tc.sent, len(d.api.allSent()) == 2, "%s: %d sent; %v, %v", name, len(d.api.allSent()), applied, created)
		if !tc.sent {
			testza.AssertEqual(t, 0, len(d.api.allSent()), name)
			testza.AssertNotNil(t, applied, name)
			testza.AssertNotNil(t, created, name)
		}
	}
}
