package services

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

func parsed(t *testing.T, text string) (obj map[string]any) {
	t.Helper()
	testza.AssertNoError(t, yaml.Unmarshal([]byte(text), &obj))
	return obj
}

// Fields are found as the API server names them, and taken out.
func TestFields(t *testing.T) {
	const obj = `
metadata:
  labels: {app.kubernetes.io/name: web, app: x}
  finalizers: [a/b, c]
spec:
  replicas: 2
  containers:
  - {name: web, image: "nginx:1"}
  - {name: 'a],"b', image: other}
  ports:
  - {port: 80, targetPort: 1}
  - {port: 80, protocol: UDP, targetPort: 2}
  - {port: 81, targetPort: 3}
  same:
  - {port: 80}
  - {port: 80}
`
	for field, want := range map[string]string{
		"spec.replicas":                                 "2",
		"metadata.labels.app.kubernetes.io/name":        `"web"`,
		"metadata.labels.app":                           `"x"`,
		`metadata.finalizers[="a/b"]`:                   `"a/b"`,
		"metadata.finalizers[1]":                        `"c"`,
		`spec.containers[name="web"].image`:             `"nginx:1"`,
		`spec.containers[name="a],\"b"].image`:          `"other"`,
		`spec.ports[port=80,protocol="UDP"]`:            `{"port":80,"protocol":"UDP","targetPort":2}`,
		`spec.ports[port=80,protocol="TCP"].targetPort`: "1",
		`spec.ports[port=81,protocol="TCP"].port`:       "81",
	} {
		o := parsed(t, obj)
		is, _ := shown(fieldValue(o, "."+field), nil)
		testza.AssertEqual(t, want, is, field)
		before := jsonText(o)
		testza.AssertNoError(t, leaveOut(o, []string{field}), field)
		testza.AssertNotEqual(t, before, jsonText(o), field)
		is, _ = shown(fieldValue(o, "."+field), nil)
		testza.AssertNotEqual(t, want, is, field)
	}
	for _, field := range []string{"spec.none", "spec.replicas.more", "spec.containers[name=", `spec.containers[name="x"]`, "spec.containers[7]", "spec.replicas[0]", "spec.same[port=80]"} {
		o := parsed(t, obj)
		testza.AssertNil(t, fieldValue(o, "."+field), field)
		testza.AssertNotNil(t, leaveOut(o, []string{field}), field)
		testza.AssertEqual(t, jsonText(parsed(t, obj)), jsonText(o), field)
	}
	o := parsed(t, obj)
	testza.AssertNoError(t, leaveOut(o, []string{"spec", "spec.replicas"}))
	testza.AssertNil(t, o["spec"])
}

// Every field is the one that it was before the first was taken out.
func TestLeaveOut_ItemsByIndex(t *testing.T) {
	const obj = `
spec:
  args: [a, b, c, d, e, f, g, h, i, j, k, l]
  containers:
  - {name: a, image: "a:1"}
  - {name: b, image: "b:1", tty: true}
  - {name: c, image: "c:1"}
`
	for _, c := range []struct {
		fields []string
		want   string
	}{
		{[]string{"spec.args[0]", "spec.args[2]", "spec.args[10]"}, `["b","d","e","f","g","h","i","j","l"]`},
		{[]string{"spec.args[10]", "spec.args[2]", "spec.args[0]"}, `["b","d","e","f","g","h","i","j","l"]`},
		{[]string{"spec.args[1]", `spec.args[="b"]`}, `["a","c","d","e","f","g","h","i","j","k","l"]`},
	} {
		o := parsed(t, obj)
		testza.AssertNoError(t, leaveOut(o, c.fields))
		testza.AssertEqual(t, c.want, jsonText(fieldValue(o, ".spec.args")), c.fields)
	}
	o := parsed(t, obj)
	testza.AssertNoError(t, leaveOut(o, []string{"spec.containers[0]", "spec.containers[1].image", `spec.containers[name="b"].name`, "spec.containers[1].tty", "spec.containers[2].image"}))
	testza.AssertEqual(t, `[{},{"name":"c"}]`, jsonText(fieldValue(o, ".spec.containers")))
}

// Of long values the question has the part that differs.
func TestShown(t *testing.T) {
	long := strings.Repeat("x", 5000)
	from, to := shown(long+"a"+long, long+"b"+long)
	testza.AssertTrue(t, len(from) < 250 && strings.Contains(from, "xax") && strings.HasPrefix(from, "…") && strings.HasSuffix(from, "…"), from)
	testza.AssertContains(t, to, "xbx")
	from, to = shown(nil, long)
	testza.AssertEqual(t, "", from)
	testza.AssertTrue(t, strings.HasPrefix(to, `"xxx`) && len(to) < 250, to)
}

// A conflict names a field as it is in the version that its manager uses. What it is
// in this one is unknown, so the user is told so, and is asked again for any change.
func TestQuestionOf_AFieldOfAnotherVersion(t *testing.T) {
	conflict := &apierrors.StatusError{ErrStatus: metav1.Status{Reason: metav1.StatusReasonConflict, Details: &metav1.StatusDetails{Causes: []metav1.StatusCause{
		{Type: metav1.CauseTypeFieldManagerConflict, Message: `conflict with "ops" using autoscaling/v1`, Field: ".spec.targetCPUUtilizationPercentage"},
	}}}}
	hpa := func(target, status int64) map[string]any {
		return map[string]any{"metadata": map[string]any{"name": "h"}, "spec": map[string]any{"target": target}, "status": status}
	}
	ask := func(live, obj map[string]any) *OthersError {
		return questionOf("autoscaling.v2.horizontalpodautoscalers", live, obj, conflict)
	}
	q := ask(hpa(50, 1), hpa(80, 0))
	testza.AssertEqual(t, []FieldConflict{{Field: "spec.targetCPUUtilizationPercentage", Manager: "ops", Hidden: true, Unnamed: true}}, q.Conflicts)
	testza.AssertEqual(t, q.Ticket, ask(hpa(50, 2), hpa(80, 0)).Ticket)
	testza.AssertNotEqual(t, q.Ticket, ask(hpa(20, 1), hpa(80, 0)).Ticket)
	testza.AssertNotEqual(t, q.Ticket, ask(hpa(50, 1), hpa(90, 0)).Ticket)
}
