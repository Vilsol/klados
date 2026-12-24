package services

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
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
