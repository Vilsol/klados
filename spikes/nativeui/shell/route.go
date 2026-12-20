// Package shell is the toolkit-agnostic half of a native klados client:
// the state the Svelte stores keep today (contexts, the active one, the
// selected namespaces, open tabs, the bottom panel, toasts, settings, the
// theme), the router with the app's route shapes, and the command registry
// behind the palette and the shortcuts. It knows neither go-gui nor klados:
// klados is reached through Backend, the toolkit through Post (run on the
// UI thread) and Changed (redraw). Every method runs on the UI thread.
package shell

import (
	"errors"
	"net/url"
	"strings"
)

// RouteKind is a page of the app (frontend/src/routes/routes.ts).
type RouteKind int

const (
	RouteHome RouteKind = iota
	RouteCluster
	RouteList
	RouteDetail
	RouteEvents
	RoutePortForwards
	RouteSettings
	RoutePlugins
)

// noNamespace stands for a cluster-scoped object in a detail path, as in
// frontend/src/lib/paths.ts: namespaces are DNS labels, "_" is never one.
const noNamespace = "_"

// Route is one location: a page and its parameters. Context is a context
// id, never a kubeconfig name.
type Route struct {
	Kind      RouteKind
	Context   string
	GVR       string
	Namespace string
	Name      string
	// Section is the settings page's sub-path ("clusters/<id>", "plugins/x").
	Section string
}

// ErrBadRoute is returned for a path that is no route of the app.
var ErrBadRoute = errors.New("no such route")

// ParseRoute reads a path of the app's shapes: /, /clusters, /plugins,
// /settings[/<section>], /c/<id>, /c/<id>/events, /c/<id>/port-forwards,
// /c/<id>/<gvr>, /c/<id>/<gvr>/<ns or _>/<name>.
func ParseRoute(path string) (Route, error) {
	path = strings.TrimSuffix(path, "/")
	if path == "" || path == "/clusters" {
		return Route{Kind: RouteHome}, nil
	}
	if path == "/plugins" {
		return Route{Kind: RoutePlugins}, nil
	}
	if path == "/settings" {
		return Route{Kind: RouteSettings}, nil
	}
	if rest, ok := strings.CutPrefix(path, "/settings/"); ok {
		return Route{Kind: RouteSettings, Section: rest}, nil
	}
	rest, ok := strings.CutPrefix(path, "/c/")
	if !ok {
		return Route{}, ErrBadRoute
	}
	parts := strings.Split(rest, "/")
	for i, p := range parts {
		s, err := url.PathUnescape(p)
		if err != nil || s == "" {
			return Route{}, ErrBadRoute
		}
		parts[i] = s
	}
	r := Route{Context: parts[0]}
	switch len(parts) {
	case 1:
		r.Kind = RouteCluster
	case 2:
		switch parts[1] {
		case "events":
			r.Kind = RouteEvents
		case "port-forwards":
			r.Kind = RoutePortForwards
		default:
			r.Kind, r.GVR = RouteList, parts[1]
		}
	case 4:
		r.Kind, r.GVR, r.Name = RouteDetail, parts[1], parts[3]
		if parts[2] != noNamespace {
			r.Namespace = parts[2]
		}
	default:
		return Route{}, ErrBadRoute
	}
	return r, nil
}

// Path is the route's path; ParseRoute(r.Path()) == r.
func (r Route) Path() string {
	esc := url.PathEscape
	switch r.Kind {
	case RouteCluster:
		return "/c/" + esc(r.Context)
	case RouteEvents:
		return "/c/" + esc(r.Context) + "/events"
	case RoutePortForwards:
		return "/c/" + esc(r.Context) + "/port-forwards"
	case RouteList:
		return "/c/" + esc(r.Context) + "/" + esc(r.GVR)
	case RouteDetail:
		ns := noNamespace
		if r.Namespace != "" {
			ns = esc(r.Namespace)
		}
		return "/c/" + esc(r.Context) + "/" + esc(r.GVR) + "/" + ns + "/" + esc(r.Name)
	case RouteSettings:
		if r.Section != "" {
			return "/settings/" + r.Section
		}
		return "/settings"
	case RoutePlugins:
		return "/plugins"
	}
	return "/"
}

// Cluster is the route's cluster page, or Home for a route without one.
func (r Route) Cluster() Route {
	if r.Context == "" {
		return Route{Kind: RouteHome}
	}
	return Route{Kind: RouteCluster, Context: r.Context}
}

// History is a tab's back and forward stacks, as a browser keeps them.
type History struct {
	back, fwd []Route
}

// Push records cur before navigating away from it.
func (h *History) Push(cur Route) {
	h.back = append(h.back, cur)
	h.fwd = h.fwd[:0]
}

// Back returns the previous route and records cur for Forward.
func (h *History) Back(cur Route) (Route, bool) {
	if len(h.back) == 0 {
		return cur, false
	}
	r := h.back[len(h.back)-1]
	h.back = h.back[:len(h.back)-1]
	h.fwd = append(h.fwd, cur)
	return r, true
}

// Forward undoes Back.
func (h *History) Forward(cur Route) (Route, bool) {
	if len(h.fwd) == 0 {
		return cur, false
	}
	r := h.fwd[len(h.fwd)-1]
	h.fwd = h.fwd[:len(h.fwd)-1]
	h.back = append(h.back, cur)
	return r, true
}

// CanBack and CanForward report whether a step is possible.
func (h *History) CanBack() bool    { return len(h.back) > 0 }
func (h *History) CanForward() bool { return len(h.fwd) > 0 }
