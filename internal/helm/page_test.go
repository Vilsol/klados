package helm

import (
	"context"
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
	b := NewBackend(lister)

	revs, damaged, err := b.Revisions(context.Background(), "c", "shop", "web", 0)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []int{3, 2}, []int{revs[0].Version, revs[1].Version})
	testza.AssertLen(t, damaged, 1)
	testza.AssertEqual(t, []any{4, "sh.helm.release.v1.web.v4"}, []any{damaged[0].Revision, damaged[0].Secret})

	revs, damaged, err = b.Revisions(context.Background(), "c", "shop", "web", 2)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []int{1, 2, 0}, []int{len(revs), revs[0].Version, len(damaged)})
}

// Every value may be secret, whatever its name is.
func TestValuesText(t *testing.T) {
	rel := &release.Release{Config: map[string]any{"replicas": 2, "db": map[string]any{"dsn": "pg://u:hunter2@db", "tls": true, "ca": ""}, "env": []any{map[string]any{"name": "PIN", "value": 1234}}}}
	want := "db:\n  ca: \"\"\n  dsn: ••••••••\n  tls: true\nenv:\n- name: ••••••••\n  value: ••••••••\nreplicas: ••••••••\n"
	testza.AssertEqual(t, want, ValuesText(rel, false, Masked))
	testza.AssertContains(t, ValuesText(rel, false, nil), "dsn: pg://u:hunter2@db")
	testza.AssertEqual(t, "", ValuesText(&release.Release{}, false, Masked))

	mask := MaskedApart()
	text := ValuesText(rel, false, mask)
	testza.AssertEqual(t, text, ValuesText(rel, false, mask))
	rel.Config["replicas"] = 3
	testza.AssertNotEqual(t, text, ValuesText(rel, false, mask))
}

func TestChanges(t *testing.T) {
	object := func(kind, name, more string) string {
		return "---\napiVersion: v1\nkind: " + kind + "\nmetadata:\n  name: " + name + "\n" + more
	}
	keep := "  annotations: {helm.sh/resource-policy: keep}\n"
	// A document that is in a text of another one is no object.
	inText := "---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: web\ndata:\n  all.yaml: |\n    a: 1\n    ---\n    apiVersion: v1\n    kind: Secret\n    metadata: {name: no}\n"
	from := &release.Release{Namespace: "shop", Manifest: object("Service", "web", "spec: {a: 1}\n") + object("ConfigMap", "gone", "") + object("ConfigMap", "kept", keep) + object("ConfigMap", "same", "  namespace: shop\n") + inText}
	to := &release.Release{Namespace: "shop", Manifest: object("ConfigMap", "same", "  namespace: shop\n") + object("Service", "web", "spec: {a: 2}\n") + object("Service", "new", "  namespace: other\n")}
	say := func(changes []Change) (out []string) {
		for _, c := range changes {
			out = append(out, c.What+" "+c.Kind+" "+c.Namespace+"/"+c.Name)
		}
		return out
	}
	g := newFakeResourceGetter()
	for _, key := range []string{"core.v1.services|shop|web", "core.v1.configmaps|shop|same", "core.v1.configmaps|shop|web"} {
		g.exists[key] = true
	}
	g.unasked = map[string]bool{"kept": true}
	testza.AssertEqual(t, []string{
		"Same ConfigMap shop/same", "Change Service shop/web", "Create Service other/new",
		"Missing ConfigMap shop/gone", "Keep ConfigMap shop/kept", "Delete ConfigMap shop/web",
	}, say(RollbackChanges(t.Context(), "c", from, to, g)))
	testza.AssertEqual(t, []string{"Delete Service shop/web", "Missing ConfigMap shop/gone", "Keep ConfigMap shop/kept", "Delete ConfigMap shop/same", "Delete ConfigMap shop/web"}, say(UninstallChanges(t.Context(), "c", from, g)))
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
	testza.AssertEqual(t, "c", HooksOf(rel, release.HookPreDelete, release.HookTest)[0].Name, "it runs before the others, whatever they weigh")
}
