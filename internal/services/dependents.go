package services

import (
	"context"
	"fmt"
	"slices"
	"sync"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/metadata"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/resource"
)

// Dependents is how many objects of a kind go when others are deleted.
type Dependents struct {
	GVR   string
	Count int
	// More: these are not all, only those that were counted.
	More bool
}

const (
	podsKind = "core.v1.pods"
	crdKind  = "apiextensions.k8s.io.v1.customresourcedefinitions"
	// dependentsRead is how many objects of a kind are read to find those that
	// belong to a target, dependentsScopes in how many namespaces, or for how
	// many targets, one by one.
	dependentsRead   = 5000
	dependentsScopes = 10
)

// makes has the kinds whose objects an object makes and owns, each the owner
// of the next.
var makes = map[string][]string{
	"apps.v1.deployments":  {"apps.v1.replicasets", podsKind},
	"apps.v1.replicasets":  {podsKind},
	"apps.v1.statefulsets": {podsKind},
	"apps.v1.daemonsets":   {podsKind},
	"batch.v1.cronjobs":    {"batch.v1.jobs", podsKind},
	"batch.v1.jobs":        {podsKind},
}

// holds are the kinds counted in a namespace.
var holds = []string{
	podsKind, "apps.v1.deployments", "apps.v1.statefulsets", "apps.v1.daemonsets", "batch.v1.jobs", "batch.v1.cronjobs",
	"core.v1.services", "core.v1.configmaps", "core.v1.secrets", "core.v1.persistentvolumeclaims",
}

// Dependents counts what the cluster deletes along with the targets: what they
// made, what is in a namespace, on a node, or of a custom kind. It is nil for
// kinds and numbers of targets that it does not count for. What the user may
// not list is left out.
func (b *Bulk) Dependents(ctx context.Context, contextName, gvr string, targets []BulkTarget) ([]Dependents, error) {
	conn, err := b.app.ClusterManager().GetConnection(contextName)
	if err != nil {
		return nil, err
	}
	client, err := metadata.NewForConfig(conn.Config)
	if err != nil {
		return nil, err
	}
	r := dependentsReader{client}
	if chain := makes[gvr]; chain != nil {
		return r.owned(ctx, chain, targets)
	}
	if len(targets) > dependentsScopes {
		return nil, nil
	}
	var asks []listing
	for _, t := range targets {
		switch gvr {
		case "core.v1.namespaces":
			for _, kind := range holds {
				asks = append(asks, listing{kind, t.Name, metav1.ListOptions{Limit: 1}})
			}
		case "core.v1.nodes":
			asks = append(asks, listing{podsKind, "", metav1.ListOptions{Limit: 500, FieldSelector: "spec.nodeName=" + t.Name}})
		case crdKind:
			crds, _ := resource.ParseGVR(crdKind)
			crd, err := conn.Dynamic.Resource(crds).Get(ctx, t.Name, metav1.GetOptions{})
			if err != nil {
				return nil, err
			}
			asks = append(asks, listing{storedGVR(crd), "", metav1.ListOptions{Limit: 1}})
		}
	}
	return r.counted(ctx, asks)
}

// storedGVR is the kind that a CRD defines, in the version it is stored in.
func storedGVR(crd *unstructured.Unstructured) string {
	group, _, _ := unstructured.NestedString(crd.Object, "spec", "group")
	plural, _, _ := unstructured.NestedString(crd.Object, "spec", "names", "plural")
	versions, _, _ := unstructured.NestedSlice(crd.Object, "spec", "versions")
	for _, v := range versions {
		if v, ok := v.(map[string]any); ok && v["storage"] == true {
			return fmt.Sprintf("%s.%v.%s", group, v["name"], plural)
		}
	}
	return ""
}

type dependentsReader struct{ client metadata.Interface }

// listing is a list of the objects of a kind.
type listing struct {
	gvr, namespace string
	opts           metav1.ListOptions
}

// list gives fn the objects, page by page, until there are no more or it has
// read enough. left is how many it did not read, -1 for some.
func (r dependentsReader) list(ctx context.Context, l listing, fn func(metav1.PartialObjectMetadata)) (left int, err error) {
	gvr, err := resource.ParseGVR(l.gvr)
	if err != nil {
		return 0, err
	}
	for read := 0; ; {
		page, err := r.client.Resource(gvr).Namespace(l.namespace).List(ctx, l.opts)
		if err != nil {
			return 0, err
		}
		for _, o := range page.Items {
			fn(o)
		}
		read += len(page.Items)
		if l.opts.Continue = page.Continue; page.Continue == "" {
			return 0, nil
		}
		if l.opts.Limit == 1 && page.RemainingItemCount != nil {
			return int(*page.RemainingItemCount), nil
		}
		if read >= dependentsRead {
			return -1, nil
		}
	}
}

// counted counts the objects of every listing, by kind.
func (r dependentsReader) counted(ctx context.Context, asks []listing) ([]Dependents, error) {
	var mu sync.Mutex
	var counts []Dependents
	for _, l := range asks {
		if !slices.ContainsFunc(counts, func(d Dependents) bool { return d.GVR == l.gvr }) {
			counts = append(counts, Dependents{GVR: l.gvr})
		}
	}
	var refused, failed error
	next := make(chan listing)
	var wg sync.WaitGroup
	for range min(bulkWorkers, len(asks)) {
		wg.Go(func() {
			for l := range next {
				n := 0
				left, err := caught.Do(ctx, "counting the dependents of objects", func() (int, error) {
					return r.list(ctx, l, func(metav1.PartialObjectMetadata) { n++ })
				})
				mu.Lock()
				if d := &counts[slices.IndexFunc(counts, func(d Dependents) bool { return d.GVR == l.gvr })]; notListed(err) {
					refused = forbidden(refused, err)
				} else if err != nil {
					failed = err
				} else {
					d.Count, d.More = d.Count+n+max(left, 0), d.More || left < 0
				}
				mu.Unlock()
			}
		})
	}
	for _, l := range asks {
		next <- l
	}
	close(next)
	wg.Wait()
	if failed != nil {
		return nil, failed
	}
	return found(counts, refused)
}

// owned counts, kind by kind, what the targets own.
func (r dependentsReader) owned(ctx context.Context, chain []string, targets []BulkTarget) ([]Dependents, error) {
	owners := map[string]bool{}
	var namespaces []string
	for _, t := range targets {
		owners[t.UID] = true
		namespaces = append(namespaces, t.Namespace)
	}
	slices.Sort(namespaces)
	if namespaces = slices.Compact(namespaces); len(namespaces) > dependentsScopes {
		namespaces = []string{metav1.NamespaceAll}
	}
	var counts []Dependents
	var refused error
	more := false
	for _, gvr := range chain {
		next := map[string]bool{}
		for _, ns := range namespaces {
			left, err := r.list(ctx, listing{gvr, ns, metav1.ListOptions{Limit: 500}}, func(o metav1.PartialObjectMetadata) {
				if slices.ContainsFunc(o.OwnerReferences, func(ref metav1.OwnerReference) bool { return owners[string(ref.UID)] }) {
					next[string(o.UID)] = true
				}
			})
			if notListed(err) {
				refused = forbidden(refused, err)
			} else if err != nil {
				return nil, err
			}
			more = more || left != 0
		}
		counts = append(counts, Dependents{GVR: gvr, Count: len(next), More: more})
		owners = next
	}
	return found(counts, refused)
}

// notListed: the user may not list that kind, or the cluster does not have it.
func notListed(err error) bool {
	return apierrors.IsForbidden(err) || apierrors.IsNotFound(err) || apierrors.IsMethodNotSupported(err)
}

// forbidden keeps the refusal of a kind that the cluster has.
func forbidden(before, err error) error {
	if apierrors.IsForbidden(err) {
		return err
	}
	return before
}

// found is what there is of counts, or why there was nothing to count.
func found(counts []Dependents, refused error) ([]Dependents, error) {
	counts = slices.DeleteFunc(counts, func(d Dependents) bool { return d.Count == 0 && !d.More })
	if len(counts) > 0 {
		return counts, nil
	}
	return nil, refused
}
