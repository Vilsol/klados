package helm

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"
	"helm.sh/helm/v4/pkg/release/common"
	corev1 "k8s.io/api/core/v1"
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

func TestParseManifest_ExtractsResources(t *testing.T) {
	refs := parseManifest(fixtureManifest, "default")
	testza.AssertEqual(t, 2, len(refs))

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

func TestGetOwnedResources_LabelFallback(t *testing.T) {
	lister := newFakeSecretLister()
	lister.put("ctx1", "default", []corev1.Secret{
		makeReleaseSecret(t, "myrel", "default", 1, common.StatusDeployed, nil, fixtureManifest),
	})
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
	b := NewBackend(NewClientCache(), lister)
	refs, err := b.GetOwnedResources(context.Background(), "ctx1", "default", "myrel", false, getter)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 3, len(refs))

	var foundExtra, foundDep, foundSvc bool
	for _, r := range refs {
		switch r.Name {
		case "nginx-extra":
			foundExtra = true
			testza.AssertTrue(t, r.Exists)
		case "nginx":
			if r.Kind == "Deployment" {
				foundDep = true
				testza.AssertTrue(t, r.Exists)
				testza.AssertEqual(t, "keep", r.ResourcePolicy)
			}
			if r.Kind == "Service" {
				foundSvc = true
				testza.AssertEqual(t, "other-ns", r.Namespace)
				testza.AssertFalse(t, r.Exists)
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

func TestGetOwnedResources_ScanAll(t *testing.T) {
	lister := newFakeSecretLister()
	lister.put("ctx1", "default", []corev1.Secret{
		makeReleaseSecret(t, "myrel", "default", 1, common.StatusDeployed, nil, ""),
	})
	getter := newFakeResourceGetter()
	getter.kinds = []Kind{{"custom.example.com.v1.widgets", "Widget", true}, {"core.v1.nodes", "Node", false}}
	widget := helmManaged("w1", "myrel")
	widget["apiVersion"], widget["kind"] = "custom.example.com/v1", "Widget"
	getter.byLabel["custom.example.com.v1.widgets|default"] = []map[string]any{widget}
	b := NewBackend(NewClientCache(), lister)
	refs, err := b.GetOwnedResources(context.Background(), "ctx1", "default", "myrel", true, getter)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, len(refs))
	testza.AssertEqual(t, "Widget", refs[0].Kind)
}

// The cluster says how a kind is called, and whether it has namespaces; what it
// does not say about an object is not that it is missing.
func TestGetOwnedResources_AsTheClusterServesThem(t *testing.T) {
	lister := newFakeSecretLister()
	lister.put("ctx1", "default", []corev1.Secret{makeReleaseSecret(t, "myrel", "default", 1, common.StatusDeployed, nil, `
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
`)})
	getter := newFakeResourceGetter()
	getter.kinds = []Kind{{"core.v1.endpoints", "Endpoints", true}, {"rbac.authorization.k8s.io.v1.clusterroles", "ClusterRole", false}}
	getter.exists["core.v1.endpoints|default|ep"] = true
	getter.exists["rbac.authorization.k8s.io.v1.clusterroles||role"] = true
	getter.unasked = map[string]bool{"hidden": true}
	refs, err := NewBackend(NewClientCache(), lister).GetOwnedResources(t.Context(), "ctx1", "default", "myrel", false, getter)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []OwnedRef{
		{APIVersion: "v1", Kind: "ConfigMap", GVR: "core.v1.configmaps", Namespace: "default", Name: "hidden", Unknown: true},
		{APIVersion: "v1", Kind: "Endpoints", GVR: "core.v1.endpoints", Namespace: "default", Name: "ep", Exists: true},
		{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole", GVR: "rbac.authorization.k8s.io.v1.clusterroles", Name: "role", Exists: true},
	}, refs)
}
