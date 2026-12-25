package yamledit_test

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// The comparison of a Secret says what becomes of each key, and nothing of its values.
func TestObjects_HidesTheValuesOfASecret(t *testing.T) {
	parse := func(text string) map[string]any {
		obj, err := yamledit.Parse(text)
		testza.AssertNoError(t, err)
		return obj
	}
	old := parse(`{apiVersion: v1, kind: Secret, type: Opaque, metadata: {name: s, annotations: {team: a, kubectl.kubernetes.io/last-applied-configuration: v4lue}},
		data: {gone: v4lue, other: v4lue, same: v4lue}}`)
	now := parse(`{apiVersion: v1, kind: Secret, type: Opaque, metadata: {name: s, annotations: {team: b, kubectl.kubernetes.io/last-applied-configuration: v4lue-2}},
		data: {new: v4lue, other: v4lue-2, same: v4lue}, stringdata: {typo: v4lue}, more: [v4lue], immutable: true}`)
	before := []map[string]any{runtime.DeepCopyJSON(old), runtime.DeepCopyJSON(now)}
	lines, values, err := yamledit.Objects(old, now)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `@@ -1,12 +1,16 @@
 apiVersion: v1
 data:
-  gone: (hidden)
-  other: (hidden)
+  new: (hidden)
+  other: (hidden, changed)
   same: (hidden)
+immutable: true
 kind: Secret
 metadata:
   annotations:
-    kubectl.kubernetes.io/last-applied-configuration: (hidden)
-    team: a
+    kubectl.kubernetes.io/last-applied-configuration: (hidden, changed)
+    team: b
   name: s
+more: (hidden)
+stringdata:
+  typo: (hidden)
 type: Opaque
`, yamledit.Unified(lines))
	testza.AssertContains(t, yamledit.Unified(values), "-  other: v4lue\n+  new: v4lue\n+  other: v4lue-2\n")
	testza.AssertEqual(t, before, []map[string]any{old, now}, "what it was given is another one")

	lines, values, err = yamledit.Whole(now)
	testza.AssertNoError(t, err)
	testza.AssertNotContains(t, yamledit.Unified(lines), "v4lue")
	testza.AssertNotContains(t, yamledit.Unified(lines), "changed")
	testza.AssertContains(t, yamledit.Unified(values), "other: v4lue-2")

	lines, values, _ = yamledit.Objects(old, old)
	testza.AssertTrue(t, lines == nil && values == nil)
	for _, text := range []string{"{apiVersion: v1, kind: ConfigMap, data: {a: b}}", "{apiVersion: example.com/v1, kind: Secret, data: {a: b}}", "{apiVersion: v1, kind: Secret, metadata: {name: s}}"} {
		lines, values, _ = yamledit.Objects(nil, parse(text))
		testza.AssertTrue(t, values == nil)
		testza.AssertNotContains(t, yamledit.Unified(lines), "hidden")
	}
}

// What is left of an answer names the fields, at their lines, and quotes none of their values.
func TestQuiet(t *testing.T) {
	const text = "apiVersion: v1\nkind: Secret\ndata:\n  pin: 1234\nstringdata: {}\n"
	for says, want := range map[string]string{
		`Secret in version "v1" cannot be handled as a Secret: json: cannot unmarshal number 1234 into Go struct field Secret.data.pin of type []uint8`: "line 4: data.pin: what the cluster said of this is hidden, as it may quote a value",
		`strict decoding error: unknown field "stringdata"`: "line 5: stringdata is not a field of this kind",
		"no 1234": "what the cluster said is hidden, as it may quote a value",
	} {
		testza.AssertEqual(t, want, yamledit.Reason(yamledit.Quiet(yamledit.Locate(text, apierrors.NewBadRequest(says)))))
	}
}
