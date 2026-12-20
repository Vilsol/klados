package shell

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestParseRouteShapes(t *testing.T) {
	cases := map[string]Route{
		"/":                                     {Kind: RouteHome},
		"/clusters":                             {Kind: RouteHome},
		"/plugins":                              {Kind: RoutePlugins},
		"/settings":                             {Kind: RouteSettings},
		"/settings/clusters/k0123456789":        {Kind: RouteSettings, Section: "clusters/k0123456789"},
		"/c/k0123456789":                        {Kind: RouteCluster, Context: "k0123456789"},
		"/c/k0123456789/events":                 {Kind: RouteEvents, Context: "k0123456789"},
		"/c/k0123456789/port-forwards":          {Kind: RoutePortForwards, Context: "k0123456789"},
		"/c/k0123456789/core.v1.pods":           {Kind: RouteList, Context: "k0123456789", GVR: "core.v1.pods"},
		"/c/k0123456789/core.v1.pods/ns-1/pod":  {Kind: RouteDetail, Context: "k0123456789", GVR: "core.v1.pods", Namespace: "ns-1", Name: "pod"},
		"/c/k0123456789/core.v1.nodes/_/node-a": {Kind: RouteDetail, Context: "k0123456789", GVR: "core.v1.nodes", Name: "node-a"},
	}
	for path, want := range cases {
		got, err := ParseRoute(path)
		testza.AssertNoError(t, err, path)
		testza.AssertEqual(t, want, got, path)
	}
	for _, bad := range []string{"/c", "/c/", "/x/y", "/c/a/b/c", "/c/a/b/c/d/e", "/c/a//b/c"} {
		_, err := ParseRoute(bad)
		testza.AssertErrorIs(t, err, ErrBadRoute, bad)
	}
}

func TestRoutePathRoundTrip(t *testing.T) {
	routes := []Route{
		{Kind: RouteHome},
		{Kind: RoutePlugins},
		{Kind: RouteSettings},
		{Kind: RouteSettings, Section: "appearance"},
		{Kind: RouteCluster, Context: "k1"},
		{Kind: RouteEvents, Context: "k1"},
		{Kind: RoutePortForwards, Context: "k1"},
		{Kind: RouteList, Context: "k1", GVR: "networking.k8s.io.v1.ingresses"},
		{Kind: RouteDetail, Context: "k1", GVR: "core.v1.pods", Namespace: "a b", Name: "x/y"},
		{Kind: RouteDetail, Context: "k1", GVR: "core.v1.nodes", Name: "n"},
	}
	for _, r := range routes {
		got, err := ParseRoute(r.Path())
		testza.AssertNoError(t, err, r.Path())
		testza.AssertEqual(t, r, got, r.Path())
	}
	testza.AssertEqual(t, "/c/k1/core.v1.pods/a%20b/x%2Fy", Route{Kind: RouteDetail, Context: "k1", GVR: "core.v1.pods", Namespace: "a b", Name: "x/y"}.Path())
}

func TestHistory(t *testing.T) {
	a, b, c := Route{Kind: RouteHome}, Route{Kind: RouteCluster, Context: "k"}, Route{Kind: RouteList, Context: "k", GVR: "core.v1.pods"}
	var h History
	testza.AssertFalse(t, h.CanBack())
	h.Push(a) // a -> b
	h.Push(b) // b -> c
	r, ok := h.Back(c)
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, b, r)
	r, _ = h.Back(r)
	testza.AssertEqual(t, a, r)
	_, ok = h.Back(r)
	testza.AssertFalse(t, ok)
	r, _ = h.Forward(a)
	testza.AssertEqual(t, b, r)
	// A new navigation drops the forward stack.
	h.Push(r)
	testza.AssertFalse(t, h.CanForward())
}
