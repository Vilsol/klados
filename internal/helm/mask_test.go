package helm

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"helm.sh/helm/v4/pkg/release/common"
	corev1 "k8s.io/api/core/v1"
)

const secretManifest = `---
# Source: app/templates/secret.yaml
apiVersion: v1
kind: Secret
metadata:
  name: app
data:
  dsn: SECRETVALUE
---
# Source: app/templates/cm.yaml
apiVersion: v1
kind: ConfigMap
metadata: {name: app}   # as it was written
data:
  a: "1"
`

func TestManifest_SecretsAreMasked(t *testing.T) {
	list := "apiVersion: v1\nkind: List\nitems:\n- {kind: Secret, stringData: {x: SECRETVALUE}}\n"
	secrets := func(manifests ...string) *Backend {
		lister := newFakeSecretLister()
		var all []corev1.Secret
		for i, m := range manifests {
			all = append(all, makeReleaseSecret(t, "a", "default", i+1, common.StatusDeployed, nil, m))
		}
		lister.put("ctx1", "default", all)
		return NewBackend(NewClientCache(), lister)
	}

	got, err := secrets(secretManifest+"---\n"+list).GetManifest(t.Context(), "ctx1", "default", "a", 0)
	testza.AssertNoError(t, err)
	testza.AssertNotContains(t, got, "SECRETVALUE")
	testza.AssertEqual(t, 2, strings.Count(got, MaskValue))
	testza.AssertContains(t, got, "# Source: app/templates/secret.yaml\n")
	testza.AssertContains(t, got, secretManifest[strings.Index(secretManifest, "---\n# Source: app/templates/cm.yaml"):])

	// That a value changed is said, and not what it is.
	d, err := secrets(secretManifest, strings.Replace(secretManifest, "SECRETVALUE", "SECRETOTHER", 1)).DiffRevisions(t.Context(), "ctx1", "default", "a", 1, 2)
	testza.AssertNoError(t, err)
	testza.AssertContains(t, d.Manifest, "\n-   dsn: "+MaskValue)
	testza.AssertContains(t, d.Manifest, "\n+   dsn: "+MaskValue)
	testza.AssertNotContains(t, d.Manifest, "SECRET")
}

func TestMaskSecrets_WhateverTheSeparator(t *testing.T) {
	cm := "kind: ConfigMap\ndata: {a: b}\n"
	for _, secret := range []string{
		"---\nkind: Secret\ndata: {x: SECRETVALUE}\n",
		"--- \r\nkind: Secret\r\ndata: {x: SECRETVALUE}\r\n",
		"--- # of the app\nkind: Secret\ndata: {x: SECRETVALUE}\n",
		"---\t{kind: Secret, data: {x: SECRETVALUE}}\n",
		"---\nkind: Secret\ndata:\n  x: SECRETVALUE\n bad: [\n",
		"---\n{\"kind\": \"Secret\", \"data\": {\"x\": \"SECRETVALUE\"}, bad\n",
	} {
		got := maskSecrets(cm+secret+"---\n"+cm, maskedValue)
		testza.AssertNotContains(t, got, "SECRETVALUE", secret)
		testza.AssertEqual(t, 2, strings.Count(got, cm), secret)
	}
	kept := cm + "---\n# Secret of nobody\n" + cm + "---"
	testza.AssertEqual(t, kept, maskSecrets(kept, maskedValue))
}

// Of a release whose last record cannot be read, the one before it is not shown
// as the current one.
func TestLatestRevisionThatDoesNotDecode(t *testing.T) {
	lister := newFakeSecretLister()
	broken := makeReleaseSecret(t, "a", "default", 2, common.StatusDeployed, nil, "")
	broken.Data = map[string][]byte{"release": []byte("no base64!")}
	lister.put("ctx1", "default", []corev1.Secret{makeReleaseSecret(t, "a", "default", 1, common.StatusSuperseded, nil, "old"), broken})
	b := NewBackend(NewClientCache(), lister)
	_, err := b.GetManifest(t.Context(), "ctx1", "default", "a", 0)
	testza.AssertNotNil(t, err)
	got, err := b.GetManifest(t.Context(), "ctx1", "default", "a", 1)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "old", got)
}
