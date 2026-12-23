package yamledit_test

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/ui/yamledit"
)

const live = `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: shop
  uid: u-1
  resourceVersion: "7"
  generation: 3
  creationTimestamp: "2026-01-01T00:00:00Z"
  annotations:
    deployment.kubernetes.io/revision: "3"
    kubectl.kubernetes.io/last-applied-configuration: |
      {"apiVersion":"apps/v1","kind":"Deployment","metadata":{"annotations":{},"name":"web","namespace":"shop","creationTimestamp":null},"spec":{"replicas":2,"template":{"metadata":{"creationTimestamp":null},"spec":{"containers":[{"name":"web","image":"web:1","ports":[{"containerPort":80}]},{"name":"log","image":"log:1"}]}}},"status":{}}
spec:
  replicas: 5
  revisionHistoryLimit: 10
  template:
    metadata: {}
    spec:
      restartPolicy: Always
      containers:
        - name: mesh
          image: mesh:1
          imagePullPolicy: Always
        - name: web
          image: web:1
          imagePullPolicy: IfNotPresent
          ports:
            - containerPort: 80
              protocol: TCP
        - name: log
          image: log:1
status:
  replicas: 5
`

func TestDrift(t *testing.T) {
	obj, err := yamledit.Parse(live)
	testza.AssertNoError(t, err)
	applied, now, unset := yamledit.Drift(obj, false)
	want, err := yamledit.Parse(`
apiVersion: apps/v1
kind: Deployment
metadata: {name: web, namespace: shop}
spec:
  replicas: 5
  template:
    metadata: {}
    spec:
      containers:
        - {name: mesh, image: mesh:1, imagePullPolicy: Always}
        - {name: web, image: web:1, ports: [{containerPort: 80}]}
        - {name: log, image: log:1}
`)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, want, now, "items by their name, what nobody set left out, and a container that somebody added not")
	testza.AssertEqual(t, 5, unset)
	testza.AssertNil(t, applied["status"])
	testza.AssertEqual(t, map[string]any{"name": "web", "namespace": "shop"}, applied["metadata"])

	_, all, _ := yamledit.Drift(obj, true)
	testza.AssertEqual(t, int64(10), all["spec"].(map[string]any)["revisionHistoryLimit"])
	testza.AssertEqual(t, map[string]any{"deployment.kubernetes.io/revision": "3"}, all["metadata"].(map[string]any)["annotations"])
	testza.AssertNil(t, all["status"])
	testza.AssertEqual(t, "7", obj["metadata"].(map[string]any)["resourceVersion"], "the object stays as it is")

	for _, none := range []string{"kind: Pod", "metadata: {annotations: {kubectl.kubernetes.io/last-applied-configuration: '{'}}"} {
		obj, err := yamledit.Parse(none)
		testza.AssertNoError(t, err)
		applied, _, _ := yamledit.Drift(obj, false)
		testza.AssertNil(t, applied)
	}
}

func TestCompare_Whole(t *testing.T) {
	old, now := "a\nb\nc\nd\ne\nf\ng\nh\ni", "a\nb\nc\nd\ne\nf\ng\nh\nj"
	folded := yamledit.Compare(old, now, false)
	testza.AssertEqual(t, yamledit.Line{Same: 5}, folded[0], "how many lines are left out")
	testza.AssertLen(t, folded, 6)
	whole := yamledit.Compare(old, now, true)
	testza.AssertLen(t, whole, 10)
	testza.AssertEqual(t, yamledit.Line{Old: 1, New: 1, Text: "a"}, whole[0])
	testza.AssertEqual(t, "@@ -6,4 +6,4 @@\n f\n g\n h\n-i\n+j\n", yamledit.Unified(folded))
}
