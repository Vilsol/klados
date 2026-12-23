package services

import (
	"errors"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/resource"
)

// servedCRD is a definition that serves the versions.
func servedCRD(versions ...string) map[string]any {
	all := []any{map[string]any{"name": "v0", "served": false}}
	for _, v := range versions {
		all = append(all, map[string]any{"name": v, "served": true})
	}
	return map[string]any{"spec": map[string]any{"versions": all}}
}

// An API server beside the cluster's own may write for a dry run. A trial comes
// before the user's yes, also on a read-only cluster, so only what is known to
// keep dry runs is tried.
func TestTry_NothingIsSentToAnotherAPIServer(t *testing.T) {
	const api, crd = "/apis/apiregistration.k8s.io/v1/apiservices/v1.x.io", "/apis/apiextensions.k8s.io/v1/customresourcedefinitions/widgets.x.io"
	const theirs, unknown = "not tried: another API server than the cluster's own serves x.io/v1, and asking that one might already write",
		"not tried: klados may not read whether the cluster's own API server serves x.io/v1, and asking another one might already write"
	another := map[string]any{"spec": map[string]any{"service": map[string]any{"name": "s"}}}
	for name, tc := range map[string]struct {
		objects map[string]map[string]any
		hidden  []string
		want    string // "" if it is tried
	}{
		"another":                                 {map[string]map[string]any{api: another, crd: servedCRD("v1")}, nil, theirs},
		"the cluster's own":                       {map[string]map[string]any{api: {"spec": map[string]any{"group": "x.io"}}}, nil, ""},
		"custom, with no API services":            {map[string]map[string]any{crd: servedCRD("v1")}, nil, ""},
		"custom, may not read the API services":   {map[string]map[string]any{crd: servedCRD("v1")}, []string{api}, ""},
		"another version of what is custom":       {map[string]map[string]any{crd: servedCRD("v2")}, []string{api}, unknown},
		"may read neither, which it is not":       {map[string]map[string]any{api: another}, []string{api, crd}, unknown},
		"may read neither, and it would be right": {map[string]map[string]any{crd: servedCRD("v1")}, []string{api, crd}, unknown},
		"nothing to read":                         {nil, nil, unknown},
	} {
		for _, readOnly := range []bool{false, true} {
			d := newWriter(t, "pods:"+allVerbs, `- {label: A, copy: metadata.name}`)
			for path, obj := range tc.objects {
				obj["apiVersion"], obj["kind"] = "x", "X"
				d.api.put(path, obj)
			}
			d.api.hidden = tc.hidden
			d.svc.appService.forcedReadOnly = readOnly
			widget := func() map[string]any {
				return map[string]any{"apiVersion": "x.io/v1", "kind": "Widget", "metadata": map[string]any{"name": "w", "namespace": "default"}}
			}
			d.svc.resourceSvc.appService = d.svc.appService
			s := d.svc.resourceSvc.For(t.Context())
			_, applied := s.TryApply(d.id, "x.io.v1.widgets", widget())
			_, created := s.TryCreate(d.id, "x.io.v1.widgets", "default", widget())
			sent := d.api.allSent()
			if tc.want == "" {
				testza.AssertNoError(t, errors.Join(applied, created), name)
				testza.AssertEqual(t, 2, len(sent), name)
				testza.AssertTrue(t, sent[0].dryRun && sent[1].dryRun, name)
				continue
			}
			testza.AssertEqual(t, 0, len(sent), name)
			for _, err := range []error{applied, created} {
				_, is := errors.AsType[*UntriedError](err)
				testza.AssertTrue(t, is, "%s: %v", name, err)
				testza.AssertEqual(t, tc.want, err.Error(), name)
			}
		}
	}
}

// Whoever may read none of it gets a trial of klados' built-in groups, and who
// serves them is not asked.
func TestTry_BuiltInKindsAreTheClustersOwn(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, `- {label: A, copy: metadata.name}`)
	d.svc.resourceSvc.appService = d.svc.appService
	s := d.svc.resourceSvc.For(t.Context())
	for _, kind := range resource.BuiltinDescriptors() {
		gvr := kind.GVR()
		if strings.HasPrefix(gvr, "helm") { // klados' own view of Secrets
			continue
		}
		_, err := s.TryCreate(d.id, gvr, "", map[string]any{"apiVersion": "x", "kind": "X", "metadata": map[string]any{"name": "w"}})
		testza.AssertNoError(t, err, gvr)
	}
	for _, call := range d.api.calls {
		testza.AssertFalse(t, strings.HasPrefix(call, "GET "), call)
	}
}

// An API server that does not say who serves a kind, for now, is an error and no
// verdict.
func TestTry_AnErrorIsNoVerdict(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, `- {label: A, copy: metadata.name}`)
	d.api.broken = []string{"/apis/apiregistration.k8s.io/v1/apiservices/v1.x.io"}
	d.svc.resourceSvc.appService = d.svc.appService
	_, err := d.svc.resourceSvc.For(t.Context()).TryCreate(d.id, "x.io.v1.widgets", "", map[string]any{"metadata": map[string]any{"name": "w"}})
	_, untried := errors.AsType[*UntriedError](err)
	testza.AssertTrue(t, err != nil && !untried, "%v", err)
	testza.AssertEqual(t, 0, len(d.api.allSent()))
}
