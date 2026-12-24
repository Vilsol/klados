package helm

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	release "helm.sh/helm/v4/pkg/release/v1"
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
	got := maskSecrets(secretManifest+"---\n"+list, maskedValue)
	testza.AssertNotContains(t, got, "SECRETVALUE")
	testza.AssertEqual(t, 2, strings.Count(got, MaskValue))
	testza.AssertContains(t, got, "# Source: app/templates/secret.yaml\n")
	testza.AssertContains(t, got, secretManifest[strings.Index(secretManifest, "---\n# Source: app/templates/cm.yaml"):])

	// That a value changed is said, and not what it is.
	apart := MaskedApart()
	was, is := maskSecrets(secretManifest, apart), maskSecrets(strings.Replace(secretManifest, "SECRETVALUE", "SECRETOTHER", 1), apart)
	testza.AssertNotEqual(t, was, is)
	testza.AssertNotContains(t, was+is, "SECRET")
	testza.AssertEqual(t, was, maskSecrets(secretManifest, apart))
}

func TestMaskSecrets_WhateverTheSeparator(t *testing.T) {
	cm := "kind: ConfigMap\ndata: {a: b}\n"
	for _, secret := range []string{
		"---\nkind: Secret\ndata: {x: SECRETVALUE}\n",
		"--- \r\nkind: Secret\r\ndata: {x: SECRETVALUE}\r\n",
		"--- # of the app\nkind: Secret\ndata: {x: SECRETVALUE}\n",
		"---\t{kind: Secret, data: {x: SECRETVALUE}}\n",
		"---\nkind: Secret\ndata:\n  x: SECRETVALUE\n bad: [\n",
		"---\nkind: ConfigMap\n...\nkind: Secret\ndata: {x: SECRETVALUE}\n",
		"---\n# x: SECRETVALUE\nkind: Secret\ndata: {}\n",
		"---\nkind: \"\\x53ecret\"\ndata: {x: SECRETVALUE}\n",
		"---\nkind: SecretList\nitems: [{data: {x: SECRETVALUE}}]\n",
		"---\nkind: List\nitems: [{kind: List, items: [{kind: Secret, data: {x: SECRETVALUE}}]}]\n",
		"---\nkind: Secret\napiVersion: vault.example.com/v1\nspec: {login: [SECRETVALUE]}\n",
		"---\nkind: Secret\ndata: SECRETVALUE\n",
		"---\nkind: Secret\nmetadata: {annotations: {kubectl.kubernetes.io/last-applied-configuration: SECRETVALUE}}\n",
		"---\n{\"kind\": \"Secret\", \"data\": {\"x\": \"SECRETVALUE\"}, bad\n",
	} {
		got := maskSecrets(cm+secret+"---\n"+cm, maskedValue)
		testza.AssertNotContains(t, got, "SECRETVALUE", secret)
		testza.AssertEqual(t, 2, strings.Count(got, cm), secret)
	}
	kept := cm + "---\n# Secret of nobody\n" + cm + "---"
	testza.AssertEqual(t, kept, maskSecrets(kept, maskedValue))
}

// What the API server says of a Secret that it refuses, Helm logs and keeps.
func TestRedactor(t *testing.T) {
	redact := Redactor(&release.Release{Name: "shop", Manifest: `apiVersion: v1
kind: Secret
metadata: {name: shop}
data: {password: aHVudGVyMg==}
stringData: {pin: 1234567, dsn: "pg://a\nb", user: shop, one: "1"}
`, Hooks: []*release.Hook{{Manifest: "kind: Secret\nstringData: {of: a-hook}\n"}}})
	for text, want := range map[string]string{
		`Secret "shop" in version "v1": unknown hunter2 near aHVudGVyMg==`:         `Secret "shop" in version "v1": unknown •••••••• near ••••••••`,
		`.stringData.pin: expected string, got &value.valueUnstructured{Value:12}`: `.stringData.pin: expected string, got &value.valueUnstructured{Value:••••••••}`,
		`bigger context ...|{"dsn":"pg://a\nb"}|... of a-hook`:                     `bigger context ...|{"dsn":"••••••••"}|... of ••••••••`,
		"MTIzNDU2Nw== and 1234567":                                                 "•••••••• and ••••••••",
	} {
		testza.AssertEqual(t, want, redact(text))
	}
	testza.AssertEqual(t, "plain", Redactor()("plain"))
}
