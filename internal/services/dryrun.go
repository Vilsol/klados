package services

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"

	"github.com/Vilsol/klados/internal/cluster"
)

var (
	apiServices = schema.GroupVersionResource{Group: "apiregistration.k8s.io", Version: "v1", Resource: "apiservices"}
	crds        = schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}
)

// UntriedError: the cluster was not asked what a write would do, as the question
// might have been a write itself. It says nothing against the write.
type UntriedError struct{ Why string }

func (e *UntriedError) Error() string { return "not tried: " + e.Why }

type servedBy struct {
	conn *cluster.Connection
	gv   schema.GroupVersion
}

// keepsDryRuns is nil if the cluster's own API server serves the kind, and an
// *UntriedError if another one does, or if the user may not read which. Another
// one, for which there is an APIService with a service, may take no notice of
// dryRun and write; neither its answer nor its schema tells.
func (a *AppService) keepsDryRuns(ctx context.Context, id string, gvr schema.GroupVersionResource) error {
	if gvr.Group == "" || gvr.Group == apiServices.Group || gvr.Group == crds.Group || scheme.Scheme.IsGroupRegistered(gvr.Group) {
		return nil
	}
	conn, err := a.ClusterManager().GetConnection(id)
	if err != nil {
		return err
	}
	another := &UntriedError{"another API server than the cluster's own serves " + gvr.GroupVersion().String() + ", and asking that one might already write"}
	key := servedBy{conn, gvr.GroupVersion()}
	own, ok := a.servedBy.Load(key)
	if !ok {
		api, err := conn.Dynamic.Resource(apiServices).Get(ctx, gvr.Version+"."+gvr.Group, metav1.GetOptions{})
		if unread(err) {
			return isCustom(ctx, conn, gvr)
		} else if err != nil {
			return err
		}
		service, _, _ := unstructured.NestedFieldNoCopy(api.Object, "spec", "service")
		own = service == nil
		if _, had := a.servedBy.LoadOrStore(key, own); !had {
			context.AfterFunc(conn.Context(), func() { a.servedBy.Delete(key) })
		}
	}
	if own.(bool) {
		return nil
	}
	return another
}

// isCustom is nil for a custom resource, which the cluster's own API server
// serves.
func isCustom(ctx context.Context, conn *cluster.Connection, gvr schema.GroupVersionResource) error {
	crd, err := conn.Dynamic.Resource(crds).Get(ctx, gvr.Resource+"."+gvr.Group, metav1.GetOptions{})
	if err != nil && !unread(err) {
		return err
	}
	if err == nil {
		versions, _, _ := unstructured.NestedSlice(crd.Object, "spec", "versions")
		for _, v := range versions {
			if v, _ := v.(map[string]any); v["name"] == gvr.Version && v["served"] == true {
				return nil
			}
		}
	}
	return &UntriedError{"klados may not read whether the cluster's own API server serves " + gvr.GroupVersion().String() + ", and asking another one might already write"}
}

func unread(err error) bool { return apierrors.IsNotFound(err) || apierrors.IsForbidden(err) }
