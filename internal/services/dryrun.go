package services

import (
	"context"
	"errors"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"

	"github.com/Vilsol/klados/internal/cluster"
)

var (
	errNoDryRun = errors.New("the kind is served by an API server that may not know dry runs")

	apiServices = schema.GroupVersionResource{Group: "apiregistration.k8s.io", Version: "v1", Resource: "apiservices"}
	crds        = schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}
)

type servedBy struct {
	conn *cluster.Connection
	gv   schema.GroupVersion
}

// keepsDryRuns: the cluster's own API server serves the kind. Another one, for
// which there is an APIService with a service, may take no notice of dryRun and
// write; neither its answer nor its schema tells. known is false for a user who
// may not read that, unless the kind is built in or custom.
func (a *AppService) keepsDryRuns(ctx context.Context, id string, gvr schema.GroupVersionResource) (keeps, known bool) {
	if gvr.Group == "" || scheme.Scheme.IsGroupRegistered(gvr.Group) {
		return true, true
	}
	conn, err := a.ClusterManager().GetConnection(id)
	if err != nil {
		return false, false
	}
	key := servedBy{conn, gvr.GroupVersion()}
	if own, ok := a.servedBy.Load(key); ok {
		return own.(bool), true
	}
	api, err := conn.Dynamic.Resource(apiServices).Get(ctx, gvr.Version+"."+gvr.Group, metav1.GetOptions{})
	if err != nil {
		_, err = conn.Dynamic.Resource(crds).Get(ctx, gvr.Resource+"."+gvr.Group, metav1.GetOptions{})
		return err == nil, err == nil
	}
	service, _, _ := unstructured.NestedFieldNoCopy(api.Object, "spec", "service")
	if _, had := a.servedBy.LoadOrStore(key, service == nil); !had {
		context.AfterFunc(conn.Context(), func() { a.servedBy.Delete(key) })
	}
	return service == nil, true
}
