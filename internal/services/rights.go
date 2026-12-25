package services

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/resource"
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

// Refusals are those of several actions.
func (a *AppService) Refusals(ctx context.Context, ref, gvr string, objects []ObjectName, actions []string) map[string]string {
	var wg sync.WaitGroup
	var mu sync.Mutex
	out := map[string]string{}
	for _, action := range actions {
		wg.Go(func() {
			if why := a.Refusal(ctx, ref, action, gvr, objects...); why != "" {
				mu.Lock()
				defer mu.Unlock()
				out[action] = why
			}
		})
	}
	wg.Wait()
	return out
}

func (a *AppService) refusal(id, action, gvr string, objects []ObjectName, may func(cluster.Access) cluster.Verdict) string {
	why := ""
	objects = Judged(objects, func(o ObjectName) ObjectName { return o })
	for _, o := range objects {
		needed := a.needs(id, action, gvr, o)
		n := slices.IndexFunc(needed, func(n need) bool {
			return !slices.ContainsFunc(n.any, func(right cluster.Access) bool { return may(right) != cluster.No })
		})
		if n < 0 {
			return ""
		}
		if why != "" {
			continue
		}
		why = "The cluster does not let you " + needed[n].what
		switch ns := needed[n].any[0].Namespace; {
		case ns == "":
		case slices.ContainsFunc(objects, func(o ObjectName) bool { return o.Namespace != ns }):
			why += " in these namespaces"
		default:
			why += " in namespace " + ns
		}
	}
	return why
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
)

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
	case "label", "annotate", "restart", "pause", "resume", "rollback", "expand", "suspend", "unsuspend", "cordon", "uncordon", "patch",
		"drain": // It cordons first. Which pods may be evicted is asked for each.
		return []need{one("change "+kind, gvr, "", o.Name, "patch")}
	case "scale": // ResourceService.ScaleResource
		sub := ""
		if a.clusterMgr.HasScaleSubresource(id, gvr) {
			sub = "scale"
		}
		return []need{one("scale "+kind, gvr, sub, o.Name, "patch")}
	case "bulk-scale": // Bulk, which patches the kinds of apps themselves, by the UID
		sub := "scale"
		if strings.HasPrefix(gvr, "apps.") {
			sub = ""
		}
		return []need{one("scale "+kind, gvr, sub, o.Name, "patch")}
	case "create":
		return []need{one("create "+kind, gvr, "", "", "create")}
	case "trigger":
		return []need{one("create jobs", kindJobs, "", "", "create")}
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
		return []need{one("create pods, which this needs,", kindPods, "", "", "create")}
	}
	if sub, ok := strings.CutPrefix(action, "patch:"); ok {
		return []need{one("change the "+sub+" of "+kind, gvr, sub, o.Name, "patch")}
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
