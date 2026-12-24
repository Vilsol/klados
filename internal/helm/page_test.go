package helm

import (
	"context"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	release "helm.sh/helm/v4/pkg/release/v1"
	corev1 "k8s.io/api/core/v1"
)

func TestRevisions(t *testing.T) {
	lister := newFakeSecretLister()
	broken := makeReleaseSecret(t, "web", "shop", 4, "deployed", nil, "")
	broken.Data["release"] = []byte("H4sI")
	lister.put("c", "shop", []corev1.Secret{
		makeReleaseSecret(t, "web", "shop", 2, "superseded", nil, ""), broken,
		makeReleaseSecret(t, "web", "shop", 3, "deployed", nil, ""), makeReleaseSecret(t, "web-2", "shop", 1, "deployed", nil, ""),
	})
	b := NewBackend(nil, lister)

	revs, damaged, err := b.Revisions(context.Background(), "c", "shop", "web", 0)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []int{3, 2}, []int{revs[0].Version, revs[1].Version})
	testza.AssertLen(t, damaged, 1)
	testza.AssertEqual(t, []any{4, "sh.helm.release.v1.web.v4"}, []any{damaged[0].Revision, damaged[0].Secret})

	revs, damaged, err = b.Revisions(context.Background(), "c", "shop", "web", 2)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []int{1, 2, 0}, []int{len(revs), revs[0].Version, len(damaged)})
}

func TestValuesTexts(t *testing.T) {
	was := map[string]any{"replicas": 2, "db": map[string]any{"dsn": "pg://u:hunter2@db"}, "env": []any{map[string]any{"name": "PIN", "value": 1234}}}
	now := map[string]any{"replicas": 2, "db": map[string]any{"dsn": "pg://u:hunter3@db", "tls": true, "ca": ""}, "env": []any{map[string]any{"name": "PIN", "value": 1234}, map[string]any{"name": "B"}}}
	texts := ValuesTexts([]map[string]any{now, was, nil}, true)
	testza.AssertContains(t, texts[0], "dsn: pg://u:hunter3@db")
	testza.AssertEqual(t, "", texts[2])

	want := func(dsn string) string {
		return "db:\n  ca: \"\"\n  dsn: ••••••••" + dsn + "\n  tls: true\nenv:\n- name: ••••••••\n  value: ••••••••\n- name: ••••••••\nreplicas: ••••••••\n"
	}
	testza.AssertEqual(t, want(""), ValuesTexts([]map[string]any{now}, false)[0])
	texts = ValuesTexts([]map[string]any{now, was, was}, false)
	testza.AssertEqual(t, want(" (2)"), texts[0])
	testza.AssertContains(t, texts[1], "dsn: •••••••• (1)\n")
	testza.AssertEqual(t, texts[1], texts[2])
	testza.AssertEqual(t, "pg://u:hunter3@db", now["db"].(map[string]any)["dsn"], "the values stay")
}

const (
	pageSecret = `---
# Source: web/templates/secret.yaml
apiVersion: v1
kind: Secret
metadata:
  name: web
data:
  password: aHVudGVyMg==
stringData:
  user: admin
`
	pageConfig = `---
# Source: web/templates/config.yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: web
data:
  all.yaml: |
    a: 1
    ---
    kind: Secret
    b: 2
`
)

func TestManifestTexts(t *testing.T) {
	texts, secrets := ManifestTexts([]string{pageSecret + pageConfig, ""}, false)
	testza.AssertEqual(t, []int{1, 0}, secrets)
	testza.AssertContains(t, texts[0], "# Source: web/templates/secret.yaml\napiVersion: v1\ndata:\n  password: ••••••••\n")
	testza.AssertContains(t, texts[0], "  user: ••••••••\n")
	testza.AssertTrue(t, strings.HasSuffix(texts[0]+"\n", pageConfig), texts[0])

	texts, _ = ManifestTexts([]string{pageSecret + pageConfig}, true)
	testza.AssertEqual(t, strings.TrimSpace(pageSecret+pageConfig), texts[0])

	texts, _ = ManifestTexts([]string{pageSecret, strings.Replace(pageSecret, "aHVudGVyMg==", "b3RoZXI=", 1)}, false)
	testza.AssertContains(t, texts[0], "password: •••••••• (2)\n")
	testza.AssertContains(t, texts[1], "password: •••••••• (1)\n")
	testza.AssertContains(t, texts[0]+"\n", "user: ••••••••\n")

	for name, doc := range map[string]string{
		"JSON":       `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"a"},"data":{"k":"aHVudGVyMg=="}}`,
		"list":       "apiVersion: v1\nkind: List\nitems:\n- kind: Secret\n  data: {k: aHVudGVyMg==}\n",
		"nameless":   "kind: Secret\ndata: {k: aHVudGVyMg==}\n",
		"no YAML":    "kind: Secret\ndata: {k: aHVudGVyMg==\n",
		"in a third": "a: 1\n--- # two\nb: 2\n---\t\nkind: Secret\ndata: {k: aHVudGVyMg==}\n",
	} {
		texts, secrets := ManifestTexts([]string{doc}, false)
		testza.AssertEqual(t, 1, secrets[0], name)
		testza.AssertNotContains(t, texts[0], "aHVudGVyMg", name)
	}
}

func TestChanges(t *testing.T) {
	object := func(kind, name, more string) string {
		return "---\napiVersion: v1\nkind: " + kind + "\nmetadata:\n  name: " + name + "\n" + more
	}
	keep := "  annotations: {helm.sh/resource-policy: keep}\n"
	from := &release.Release{Namespace: "shop", Manifest: object("Service", "web", "spec: {a: 1}\n") + object("ConfigMap", "gone", "") + object("ConfigMap", "kept", keep) + object("ConfigMap", "same", "  namespace: shop\n") + pageConfig}
	to := &release.Release{Namespace: "shop", Manifest: object("ConfigMap", "same", "  namespace: shop\n") + object("Service", "web", "spec: {a: 2}\n") + object("Service", "new", "  namespace: other\n")}
	say := func(changes []Change) (out []string) {
		for _, c := range changes {
			out = append(out, c.What+" "+c.Kind+" "+c.Namespace+"/"+c.Name)
		}
		return out
	}
	testza.AssertEqual(t, []string{
		"Same ConfigMap shop/same", "Change Service shop/web", "Create Service other/new",
		"Delete ConfigMap shop/gone", "Keep ConfigMap shop/kept", "Delete ConfigMap shop/web",
	}, say(RollbackChanges(from, to)))
	testza.AssertEqual(t, []string{"Delete Service shop/web", "Delete ConfigMap shop/gone", "Keep ConfigMap shop/kept", "Delete ConfigMap shop/same", "Delete ConfigMap shop/web"}, say(UninstallChanges(from)))
}

func TestHooksOf(t *testing.T) {
	hook := func(name string, weight int, events ...release.HookEvent) *release.Hook {
		return &release.Hook{Name: name, Weight: weight, Events: events}
	}
	rel := &release.Release{Hooks: []*release.Hook{nil, hook("b", 1, release.HookTest), hook("c", 0, release.HookPreDelete), hook("a", 1, release.HookPreRollback, release.HookTest), hook("z", -1, release.HookTest)}}
	var names []string
	for _, h := range HooksOf(rel, release.HookTest) {
		names = append(names, h.Name)
	}
	testza.AssertEqual(t, []string{"z", "a", "b"}, names)
}
