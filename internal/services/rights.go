package services

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/visible"
)

// ObjectName is an object of a kind. Without a name it is any of the namespace.
type ObjectName struct{ Namespace, Name string }

const (
	// maxJudged is for how many objects, or namespaces of objects, it is found out
	// whether something may be done to any of them.
	maxJudged = 10
	// Of more objects than manyObjects their namespaces are not looked for.
	manyObjects = 1000
)

// Judged is what Refusal goes by for objects: them or, if they are more than a
// few, the namespaces that they are in. None if those are many, too.
func Judged[T any](objects []T, name func(T) ObjectName) []ObjectName {
	if len(objects) > manyObjects {
		return nil
	}
	var out []ObjectName
	for _, o := range objects {
		n := name(o)
		if len(objects) > maxJudged {
			n.Name = ""
		}
		if slices.Contains(out, n) {
			continue
		}
		if len(out) == maxJudged {
			return nil
		}
		out = append(out, n)
	}
	return out
}

// Refusal is why the user may not do action to any of the objects of a kind, for
// the user: the cluster does not let them (cluster.Manager.May). It is empty when
// they may, and when that is not known. A read-only cluster is another reason,
// which comes first (ReadOnly).
//
// The actions are those of the descriptors and "edit", "label", "annotate",
// "create", "exec", "logs", "forward-port", "browse-volume" and "bulk-scale" (what
// Bulk sends to scale); "patch" and
// "delete" of a template, "patch:<subresource>", and the commands of klados' own
// templates. Any other is never refused.
func (a *AppService) Refusal(ctx context.Context, ref, action, gvr string, objects ...ObjectName) string {
	id, ok := a.ContextID(ref)
	if !ok {
		return ""
	}
	return a.refusal(id, action, gvr, objects, func(right cluster.Access) cluster.Verdict { return a.clusterMgr.May(ctx, id, right) })
}

// RefusalNow is Refusal without waiting for the cluster: what is found out later
// is told by the topic cluster:<id>:permissions.
func (a *AppService) RefusalNow(ref, action, gvr string, objects ...ObjectName) string {
	id, ok := a.ContextID(ref)
	if !ok {
		return ""
	}
	return a.refusal(id, action, gvr, objects, func(right cluster.Access) cluster.Verdict { return a.clusterMgr.MayNow(id, right) })
}

// RefusalOfSome is what a user is to know before action is done to all of the
// objects: how many of them the cluster will refuse, and which. If it is all of them it
// is Refusal, and as with that nobody asks about more than a few namespaces. Every one is
// asked about, so this is for what is about to be done, not for a button.
func (a *AppService) RefusalOfSome(ctx context.Context, ref, action, gvr string, objects ...ObjectName) string {
	id, ok := a.ContextID(ref)
	if !ok {
		return ""
	}
	return a.refusalOfSome(id, action, gvr, objects, func(right cluster.Access) cluster.Verdict { return a.clusterMgr.May(ctx, id, right) })
}

// RefusalOfSomeNow is to RefusalOfSome what RefusalNow is to Refusal.
func (a *AppService) RefusalOfSomeNow(ref, action, gvr string, objects ...ObjectName) string {
	id, ok := a.ContextID(ref)
	if !ok {
		return ""
	}
	return a.refusalOfSome(id, action, gvr, objects, func(right cluster.Access) cluster.Verdict { return a.clusterMgr.MayNow(id, right) })
}

// Refusals are those of several actions, with some RefusalOfSome.
func (a *AppService) Refusals(ctx context.Context, ref, gvr string, objects []ObjectName, actions []string, some bool) map[string]string {
	refusal := a.Refusal
	if some {
		refusal = a.RefusalOfSome
	}
	var wg caught.Group
	var mu sync.Mutex
	out := map[string]string{}
	for _, action := range actions {
		wg.Go(ctx, "asking what the user may do", func() {
			if why := refusal(ctx, ref, action, gvr, objects...); why != "" {
				mu.Lock()
				defer mu.Unlock()
				out[action] = why
			}
		})
	}
	wg.Wait()
	return out
}

const notLet = "The cluster does not let you "

// lacks is what the user has no right to of what action needs for an object, nil for
// nothing.
func (a *AppService) lacks(id, action, gvr string, o ObjectName, may func(cluster.Access) cluster.Verdict) *need {
	for _, n := range a.needs(id, action, gvr, o) {
		if !slices.ContainsFunc(n.any, func(right cluster.Access) bool { return may(right) != cluster.No }) {
			return &n
		}
	}
	return nil
}

func itself(o ObjectName) ObjectName { return o }

func (a *AppService) refusal(id, action, gvr string, objects []ObjectName, may func(cluster.Access) cluster.Verdict) string {
	why := ""
	objects = Judged(objects, itself)
	for _, o := range objects {
		lacks := a.lacks(id, action, gvr, o, may)
		if lacks == nil {
			return ""
		}
		if why != "" {
			continue
		}
		why = notLet + lacks.what
		switch ns := lacks.any[0].Namespace; {
		case ns == "":
		case slices.ContainsFunc(objects, func(o ObjectName) bool { return o.Namespace != ns }):
			why += " in these namespaces"
		default:
			why += " in namespace " + ns
		}
	}
	return why
}

func (a *AppService) refusalOfSome(id, action, gvr string, objects []ObjectName, may func(cluster.Access) cluster.Verdict) string {
	asked := Judged(objects, itself)
	lacks := make([]*need, len(asked))
	var wg caught.Group
	for i, o := range asked {
		wg.Go(a.ctx, "asking what the user may do", func() { lacks[i] = a.lacks(id, action, gvr, o, may) }) // at once, as the question is on screen
	}
	wg.Wait()
	what, judged := "", map[ObjectName]bool{}
	for i, o := range asked {
		if lacks[i] != nil {
			what, judged[o] = lacks[i].what, true
		}
	}
	if len(judged) == 0 {
		return ""
	}
	var names, namespaces []string
	allowed := map[string]bool{} // the namespaces with objects that are not refused
	for _, o := range objects {
		if !judged[o] && !judged[ObjectName{Namespace: o.Namespace}] {
			allowed[o.Namespace] = true
			continue
		}
		names = append(names, visible.Name(strings.TrimPrefix(o.Namespace+"/"+o.Name, "/")))
		if !slices.Contains(namespaces, o.Namespace) {
			namespaces = append(namespaces, o.Namespace)
		}
	}
	if len(names) == len(objects) {
		return a.refusal(id, action, gvr, objects, may)
	}
	where := " " + visible.List(names) // a role may name objects
	if !slices.ContainsFunc(namespaces, func(ns string) bool { return ns == "" || allowed[ns] }) {
		where = " in namespace " + namespaces[0]
		if len(namespaces) > 1 {
			where = " in the namespaces " + visible.List(namespaces)
		}
	}
	return fmt.Sprintf("%s%s%s: %d of these %d objects will be refused", notLet, what, where, len(names), len(objects))
}

// need is a right that something takes: any of these will do.
type need struct {
	what string
	any  []cluster.Access
}

const (
	kindPods    = "core.v1.pods"
	kindJobs    = "batch.v1.jobs"
	kindSecrets = "core.v1.secrets"
	// kindsOfApps begins the kinds whose replicas are known to be in spec.replicas.
	kindsOfApps = "apps.v1."
)

// scalePatience is how long the answer is waited for by which of two ways the user
// may scale.
const scalePatience = 3 * time.Second

// scalesBy is how to scale an object: by the subresource "scale", or "" for a patch of
// the object. For the kinds of apps either will do, and roles name the one or the other:
// it is first unless only second is allowed.
func (a *AppService) scalesBy(ctx context.Context, id, gvr string, of ObjectName, first, second string) string {
	switch {
	case !strings.HasPrefix(gvr, kindsOfApps):
		return "scale"
	case a.clusterMgr == nil:
		return first
	}
	ctx, cancel := context.WithTimeout(ctx, scalePatience)
	defer cancel()
	refused := func(sub string) bool {
		return a.clusterMgr.May(ctx, id, cluster.Access{Verb: "patch", GVR: gvr, Subresource: sub, Namespace: of.Namespace, Name: of.Name}) == cluster.No
	}
	if refused(first) && !refused(second) {
		return second
	}
	return first
}

// needs are the requests that klados makes for an action, as the API server
// judges them. All of them are needed.
func (a *AppService) needs(id, action, gvr string, o ObjectName) []need {
	parsed, err := resource.ParseGVR(gvr)
	if err != nil || a.clusterMgr == nil || gvr == helm.VirtualGVR && !strings.HasPrefix(action, "helm") {
		return nil // no API server has the virtual kind
	}
	one := func(what, gvr, sub, name string, verbs ...string) need {
		n := need{what: what}
		for _, verb := range verbs {
			n.any = append(n.any, cluster.Access{Verb: verb, GVR: gvr, Subresource: sub, Namespace: o.Namespace, Name: name})
		}
		return n
	}
	pod := "" // which one is not known for what has pods
	if gvr == kindPods {
		pod = o.Name
	}
	kind := parsed.Resource
	switch action {
	case "delete", "force-delete", "delete-cascade", "delete-orphan":
		return []need{one("delete "+kind, gvr, "", o.Name, "delete")}
	case "edit", "edit-yaml":
		return []need{one("change "+kind, gvr, "", o.Name, "update")}
	case "label", "annotate", "restart", "pause", "resume", "rollback", "expand", "suspend", "unsuspend", "cordon", "uncordon", "patch":
		return []need{one("change "+kind, gvr, "", o.Name, "patch")}
	case "drain":
		// It cordons first, unless the node is. Which pods may be evicted is asked for each.
		n := one("change "+kind, gvr, "", o.Name, "patch")
		n.any = append(n.any, cluster.Access{Verb: "create", GVR: kindPods, Subresource: "eviction", Everywhere: true})
		return []need{n}
	case "scale", "bulk-scale": // ResourceService.ScaleResource and Bulk
		sub := "scale"
		if action == "scale" && !a.clusterMgr.HasScaleSubresource(id, gvr) {
			sub = ""
		}
		n := one("scale "+kind, gvr, sub, o.Name, "patch")
		if strings.HasPrefix(gvr, kindsOfApps) { // scalesBy
			n.any = append(one("", gvr, "", o.Name, "patch").any, one("", gvr, "scale", o.Name, "patch").any...)
		}
		return []need{n}
	case "create":
		return []need{one("create "+kind, gvr, "", "", "create")}
	case "trigger":
		return []need{one("create jobs", kindJobs, "", "", "create")}
	// "create" is what SPDY takes, which klados asks for first. Where a proxy does not
	// pass that, a WebSocket takes "get" as well (docs/port-forwarding.md).
	case "exec":
		return []need{one("open a shell in pods", kindPods, "exec", pod, "create")}
	case "logs":
		return []need{one("read the logs of pods", kindPods, "log", pod, "get")}
	case "forward-port":
		return []need{one("forward ports of pods", kindPods, "portforward", pod, "create")}
	case "browse-volume":
		return []need{one("create pods, which this needs,", kindPods, "", "", "create")}
	case "helmRollback":
		// Of a release it is only known where Helm keeps it.
		return []need{one("create secrets, which this needs,", kindSecrets, "", "", "create"), one("change secrets, which this needs,", kindSecrets, "", "", "update")}
	case "helmUninstall":
		return []need{one("delete secrets, which this needs,", kindSecrets, "", "", "delete", "update")}
	case "helmTest":
		n := one("create pods, which this needs,", kindPods, "", "", "create")
		n.any = append(n.any, one("", kindJobs, "", "", "create").any...) // a chart may have either
		return []need{n}
	}
	if sub, ok := strings.CutPrefix(action, "patch:"); ok {
		n := one("change the "+sub+" of "+kind, gvr, sub, o.Name, "patch")
		if sub == "status" && !a.clusterMgr.HasStatusSubresource(id, gvr) { // statusInObject
			n.any = append(n.any, one("", gvr, "", o.Name, "patch").any...)
		}
		return []need{n}
	}
	return nil
}

// Rights is RefusalNow for the templates of a panel on a cluster, which notes
// what was asked for.
type Rights struct {
	app *AppService
	id  string
}

func (a *AppService) Rights(id string) Rights { return Rights{a, id} }

func (r Rights) Refused(action, gvr, namespace, name string) string {
	return r.app.RefusalNow(r.id, action, gvr, ObjectName{namespace, name})
}
