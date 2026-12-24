package helm

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	release "helm.sh/helm/v4/pkg/release/v1"
)

const fixtureManifest = `# heading
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: nginx
  annotations:
    helm.sh/resource-policy: keep
spec:
  replicas: 2
---

---
# comment-only doc
---
apiVersion: v1
kind: Service
metadata:
  name: nginx
  namespace: other-ns
spec:
  ports: []
`

func TestDocuments(t *testing.T) {
	refs := refsOf(documents(fixtureManifest+`---
apiVersion: v1
kind: ConfigMapList
items: [{metadata: {name: listed}}, {metadata: {name: listed}}]
`, "default"))
	testza.AssertEqual(t, OwnedRef{APIVersion: "v1", Kind: "ConfigMap", GVR: "core.v1.configmaps", Namespace: "default", Name: "listed"}, refs[2])
	testza.AssertEqual(t, 3, len(refs))

	dep := refs[0]
	if dep.Kind != "Deployment" {
		dep = refs[1]
	}
	testza.AssertEqual(t, "Deployment", dep.Kind)
	testza.AssertEqual(t, "apps.v1.deployments", dep.GVR)
	testza.AssertEqual(t, "keep", dep.ResourcePolicy)
	testza.AssertEqual(t, "default", dep.Namespace) // default fallback

	svc := refs[0]
	if svc.Kind != "Service" {
		svc = refs[1]
	}
	testza.AssertEqual(t, "Service", svc.Kind)
	testza.AssertEqual(t, "core.v1.services", svc.GVR)
	testza.AssertEqual(t, "other-ns", svc.Namespace) // explicit ns surfaces
}

func TestOwned_LabelFallback(t *testing.T) {
	getter := newFakeResourceGetter()
	// Deployment from manifest exists.
	getter.exists["apps.v1.deployments|default|nginx"] = true
	// Service from manifest does NOT exist (will surface Exists=false).
	// Label-fallback turns up a ConfigMap that's NOT in the manifest. Helm
	// marks what it manages with a label and names the release in an
	// annotation, not a label.
	getter.byLabel["core.v1.configmaps|default"] = []map[string]any{
		helmManaged("nginx-extra", "myrel"),
		helmManaged("other-extra", "otherrel"),
		{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "unmanaged", "namespace": "default"}},
	}
	refs := Owned(t.Context(), "ctx1", &release.Release{Name: "myrel", Namespace: "default", Manifest: fixtureManifest}, getter)
	testza.AssertEqual(t, 3, len(refs))

	var foundExtra, foundDep, foundSvc bool
	for _, r := range refs {
		switch r.Name {
		case "nginx-extra":
			foundExtra = true
			testza.AssertNotNil(t, r.Live)
		case "nginx":
			if r.Kind == "Deployment" {
				foundDep = true
				testza.AssertNotNil(t, r.Live)
				testza.AssertEqual(t, "keep", r.ResourcePolicy)
			}
			if r.Kind == "Service" {
				foundSvc = true
				testza.AssertEqual(t, "other-ns", r.Namespace)
				testza.AssertTrue(t, r.Live == nil && r.Err == nil)
			}
		}
	}
	testza.AssertTrue(t, foundExtra)
	testza.AssertTrue(t, foundDep)
	testza.AssertTrue(t, foundSvc)
}

// helmManaged is a ConfigMap with the ownership metadata Helm stamps on the
// resources of release.
func helmManaged(name, release string) map[string]any {
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]any{
			"name":        name,
			"namespace":   "default",
			"labels":      map[string]any{"app.kubernetes.io/managed-by": "Helm"},
			"annotations": map[string]any{"meta.helm.sh/release-name": release, "meta.helm.sh/release-namespace": "default"},
		},
	}
}

// The cluster says how a kind is called, and whether it has namespaces; what it
// does not say about an object is not that it is missing.
func TestOwned_AsTheClusterServesThem(t *testing.T) {
	rel := &release.Release{Name: "myrel", Namespace: "default", Manifest: `
apiVersion: v1
kind: Endpoints
metadata: {name: ep}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: role}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: hidden}
`}
	getter := newFakeResourceGetter()
	getter.kinds = []Kind{{"core.v1.endpoints", "Endpoints", true}, {"rbac.authorization.k8s.io.v1.clusterroles", "ClusterRole", false}}
	getter.exists["core.v1.endpoints|default|ep"] = true
	getter.exists["rbac.authorization.k8s.io.v1.clusterroles||role"] = true
	getter.unasked = map[string]bool{"hidden": true}
	refs := Owned(t.Context(), "ctx1", rel, getter)
	testza.AssertEqual(t, []OwnedRef{
		{APIVersion: "v1", Kind: "ConfigMap", GVR: "core.v1.configmaps", Namespace: "default", Name: "hidden", Err: errUnasked},
		{APIVersion: "v1", Kind: "Endpoints", GVR: "core.v1.endpoints", Namespace: "default", Name: "ep", Live: map[string]any{}},
		{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole", GVR: "rbac.authorization.k8s.io.v1.clusterroles", Name: "role", Live: map[string]any{}},
	}, refs)
}
