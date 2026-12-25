package celenv

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/checker"
	"github.com/google/cel-go/common/types"
)

type helperCase struct {
	expr string
	want any
	// err, when set, is a part of the error the expression must fail with.
	err string
}

func runCases(t *testing.T, vars map[string]any, cases []helperCase) {
	t.Helper()
	for _, c := range cases {
		val, err := eval(t, Default(), c.expr, vars)
		if c.err != "" {
			if err == nil {
				t.Errorf("%s: no error, want %q", c.expr, c.err)
			} else {
				testza.AssertContains(t, err.Error(), c.err, c.expr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.expr, err)
			continue
		}
		got, err := toNative(val)
		testza.AssertNoError(t, err, c.expr)
		testza.AssertEqual(t, c.want, got, c.expr)
		assertStable(t, c.expr, vars, got)
	}
}

// assertStable evaluates expr 200 times more: Go iterates maps in a
// different order each time, so any result that depends on map order
// differs from the first (order.go).
func assertStable(t *testing.T, expr string, vars map[string]any, first any) {
	t.Helper()
	want, _ := json.Marshal(first)
	prg, err := program(Default(), expr, PanelLimits(PanelScalarCostLimit))
	if err != nil {
		t.Errorf("%s: %v", expr, err)
		return
	}
	if vars == nil {
		vars = map[string]any{}
	}
	for i := 0; i < 200; i++ {
		val, _, err := run(prg, vars)
		if err != nil {
			t.Errorf("%s: run %d failed: %v", expr, i, err)
			return
		}
		n, _ := toNative(val)
		if got, _ := json.Marshal(n); string(got) != string(want) {
			t.Errorf("%s: run %d gave %s, run 0 %s", expr, i, got, want)
			return
		}
	}
}

func TestTimeHelpers(t *testing.T) {
	vars := map[string]any{
		"status": map[string]any{"notBefore": "2026-01-01T00:00:00Z", "notAfter": "2026-01-11T00:00:00Z"},
		"host":   map[string]any{"now": time.Date(2026, 1, 3, 12, 0, 0, 0, time.UTC)},
	}
	runCases(t, vars, []helperCase{
		{"toTime(status.?notAfter.orValue(''))", "2026-01-11T00:00:00Z", ""},
		{"toTime(status.?missing.orValue('')).hasValue()", false, ""},
		{"toTime(null).hasValue()", false, ""},
		{"toTime('junk').hasValue()", false, ""},
		{"toTime([1]).hasValue()", false, ""},
		{"toTime(optional.none()).hasValue()", false, ""},
		{"toTime(5)", "1970-01-01T00:00:05Z", ""},
		{"toTime('2026-01-02T03:04:05.123456Z')", "2026-01-02T03:04:05.123456Z", ""},
		// Offsets are the same instant.
		{"toTime('2026-01-02T05:04:05+02:00') == toTime('2026-01-02T03:04:05Z')", true, ""},
		{"toTime(timestamp('2026-01-02T03:04:05Z')).hasValue()", true, ""},
		{"toTime(253402300800).hasValue()", false, ""},

		{"t(status.notAfter) == timestamp('2026-01-11T00:00:00Z')", true, ""},
		{"t('2026-01-02T03:04:05.5Z').getMilliseconds()", int64(500), ""},
		{"t('2026-01-02T05:04:05+02:00').getHours()", int64(3), ""},
		{"t('2026-01-02T05:04:05+02:00').getHours('Europe/Berlin')", int64(4), ""},
		{"t(dyn('junk'))", nil, `t: cannot read "junk" as a timestamp`},
		{"t('')", nil, "t: no time (null or empty)"},
		{"t(null)", nil, "t: no time"},
		{"t(253402300800)", nil, "t: cannot read"},
		{"t(status.missing)", nil, "no such key"},

		{"fraction(t(status.notBefore), t(status.notAfter), host.now)", 0.25, ""},
		{"fraction(status.notBefore, status.notAfter, host.now)", 0.25, ""},
		{"fraction(status.notBefore, status.notAfter, '2025-01-01T00:00:00Z')", 0.0, ""},
		{"fraction(status.notBefore, status.notAfter, '2027-01-01T00:00:00Z')", 1.0, ""},
		{"fraction(status.notAfter, status.notBefore, host.now)", 0.0, ""},
		{"fraction(status.notBefore, status.notBefore, host.now)", 0.0, ""},
		{"fraction(status.notBefore, 'junk', host.now)", nil, `fraction: cannot read "junk"`},
		{"fraction(status.notBefore, null, host.now)", nil, "fraction: cannot read null_type"},

		{"seconds('90m')", 5400.0, ""},
		{"seconds(duration('250ms'))", 0.25, ""},
		{"seconds(90) < seconds('2h')", true, ""},
		{"seconds(null)", nil, "seconds: null_type is no duration"},
		{"seconds('soon')", nil, "is no duration"},
		{"formatDuration(duration('9000s'))", "2h30m", ""},
		{"formatDuration(duration('9000s'), 1)", "2h", ""},
		{"formatDuration(duration('9000s'), 3)", "2h30m", ""},
		{"formatDuration(duration('90061s'))", "1d1h", ""},
		{"formatDuration(duration('90061s'), 4)", "1d1h1m1s", ""},
		{"formatDuration(duration('3601s'))", "1h", ""},
		{"formatDuration(duration('0s'))", "0s", ""},
		{"formatDuration(duration('-9000s'))", "-2h30m", ""},
		{"formatDuration(duration('250ms'))", "250ms", ""},
		{"formatDuration(duration('9000s'), 0)", "2h", ""},
		{"formatDuration(duration('9000s'), -3)", "2h", ""},
		{"formatDuration(duration('86400000s'))", "1000d", ""},
		{"formatDuration(t(status.notAfter) - t(status.notBefore))", "10d", ""},
	})
}

func TestQuantityHelpers(t *testing.T) {
	vars := map[string]any{"status": map[string]any{
		"used": map[string]any{"cpu": "500m", "memory": "1536Mi"},
		"hard": map[string]any{"cpu": "2", "memory": "4Gi"},
	}}
	runCases(t, vars, []helperCase{
		{"cores('250m')", 0.25, ""},
		{"cores(2)", 2.0, ""},
		{"cores(1.5)", 1.5, ""},
		{"cores(quantity('1500m'))", 1.5, ""},
		{"cores(' 3 ')", 3.0, ""},
		{"cores('junk')", nil, `cores: "junk" is no quantity`},
		{"cores('')", nil, "cores: \"\" is no quantity"},
		{"cores(null)", nil, "cores: null_type is no quantity"},
		{"cores([1])", nil, "cores: list is no quantity"},

		{"byteCount('1Gi')", int64(1073741824), ""},
		{"byteCount('1.5')", int64(2), ""},
		{"byteCount('-1Ki')", int64(-1024), ""},
		{"byteCount('1e3')", int64(1000), ""},
		{"byteCount('7Ei')", int64(7 << 60), ""},
		{"byteCount(quantity('1Mi'))", int64(1 << 20), ""},
		{"byteCount(4096)", int64(4096), ""},
		// Kubernetes' parser caps a quantity at 2^63-1.
		{"byteCount('8Ei')", int64(9223372036854775807), ""},
		{"byteCount('100Ei')", int64(9223372036854775807), ""},
		{"byteCount('12xyz')", nil, "is no quantity"},
		{"byteCount(1e30)", nil, "out of range"},

		{"ratio(status.used.cpu, status.hard.cpu)", 0.25, ""},
		{"ratio(status.used.memory, status.hard.memory)", 0.375, ""},
		{"ratio(3, 4.0)", 0.75, ""},
		{"ratio(1, 0)", 0.0, ""},
		{"ratio(1, '0')", 0.0, ""},
		{"ratio('x', 1)", nil, "ratio: \"x\" is no quantity"},

		{"percent(3, 4)", int64(75), ""},
		{"percent(2, 3)", int64(66), ""},
		{"percent(-1, 3)", int64(-33), ""},
		{"percent(5, 4)", int64(125), ""},
		{"percent(1, 0)", int64(0), ""},
		{"percent(0.29, 1)", int64(29), ""},
		{"percent('750m', '1')", int64(75), ""},
		{"percent(status.used.cpu, status.hard.cpu)", int64(25), ""},
		{"percent(9223372036854775807, 1)", nil, "percent: out of range"},

		{"formatQuantity('1536Mi')", "1.5 GiB", ""},
		{"formatQuantity(1536, 'bytes') + formatQuantity(1536, 'count') + formatQuantity(1536, 'cpu')", "1.5 KiB1.5k1536", ""},
		{"formatQuantity('1Gi')", "1 GiB", ""},
		{"formatQuantity('512Ki')", "512 KiB", ""},
		{"formatQuantity('1047552Ki')", "1023 MiB", ""},
		{"formatQuantity('1048575Ki')", "1 GiB", ""},
		{"formatQuantity('8Ei')", "8 EiB", ""},
		{"formatQuantity('-1536Mi')", "-1.5 GiB", ""},
		{"formatQuantity('1500M')", "1.5 GB", ""},
		{"formatQuantity('250m')", "250m", ""},
		{"formatQuantity('1500m')", "1.5", ""},
		{"formatQuantity('1023')", "1023", ""},
		{"formatQuantity(1073741824, 'binary')", "1 GiB", ""},
		{"formatQuantity('1Gi', 'decimal')", "1.1 GB", ""},
		{"formatQuantity('512', 'binary')", "512 B", ""},
		{"formatQuantity('2', 'cores')", "2", ""},
		{"formatQuantity('1Gi', 'parsecs')", nil, `formatQuantity: unknown unit "parsecs"`},
		{"formatQuantity('lots')", nil, "formatQuantity: \"lots\" is no quantity"},
	})
}

var cert = map[string]any{
	"spec": map[string]any{"secretName": "tls", "issuerRef": map[string]any{"name": "le", "kind": "ClusterIssuer", "group": "cert-manager.io"}},
	"status": map[string]any{"conditions": []any{
		map[string]any{"type": "Ready", "status": "True", "reason": "Ready", "message": "Certificate is up to date", "lastTransitionTime": "2026-01-02T03:04:05Z"},
		map[string]any{"type": "Issuing", "status": "False"},
	}},
}

func conditioned(conds ...map[string]any) map[string]any {
	l := make([]any, len(conds))
	for i, c := range conds {
		l[i] = c
	}
	return map[string]any{"status": map[string]any{"conditions": l}}
}

func cond(typ, status, reason string) map[string]any {
	return map[string]any{"type": typ, "status": status, "reason": reason, "message": typ + " says " + reason}
}

func TestConditionHelpers(t *testing.T) {
	runCases(t, map[string]any{"self": cert, "status": cert["status"]}, []helperCase{
		{"condition(self, 'Ready').?message.orValue('')", "Certificate is up to date", ""},
		{"condition(self, 'Nope').hasValue()", false, ""},
		{"condition(status, 'Ready').hasValue()", true, ""},
		{"condition(status.conditions, 'Ready').?reason.orValue('')", "Ready", ""},
		{"condition({}, 'Ready').hasValue()", false, ""},
		{"condition(null, 'Ready').hasValue()", false, ""},
		{"condition({'status': {'conditions': 'junk'}}, 'Ready').hasValue()", false, ""},
		{"conditionStatus(self, 'Ready')", "True", ""},
		{"conditionStatus(self, 'Issuing')", "False", ""},
		{"conditionStatus(self, 'Nope')", "", ""},
		{"conditionStatus(3, 'Ready')", "", ""},
		{"conditionStatus({'conditions': [{'type': 'Ready', 'status': 1}]}, 'Ready')", "", ""},
		{"isTrue(self, 'Ready')", true, ""},
		{"isTrue(self, 'Issuing')", false, ""},
		{"isTrue(self, 'Nope')", false, ""},

		{"conditionTone({'type': 'Ready', 'status': 'True'})", "ok", ""},
		{"conditionTone({'type': 'Ready', 'status': 'False'})", "error", ""},
		{"conditionTone({'type': 'Ready', 'status': 'Unknown'})", "warn", ""},
		{"conditionTone({'type': 'Degraded', 'status': 'True'})", "error", ""},
		{"conditionTone({'type': 'MemoryPressure', 'status': 'False'})", "ok", ""},
		{"conditionTone({'type': 'Progressing', 'status': 'True'})", "info", ""},
		{"conditionTone({'type': 'Progressing', 'status': 'False'})", "neutral", ""},
		{"conditionTone({'type': 'Progressing', 'status': 'False', 'reason': 'ProgressDeadlineExceeded'})", "error", ""},
		{"conditionTone({'type': 'Issuing', 'status': 'True'}, {'Issuing': 'progressing'})", "info", ""},
		{"conditionTone({'type': 'Ready', 'status': 'True'}, {'Ready': 'negative'})", "error", ""},
		{"conditionTone({'type': 'Ready', 'status': 'Maybe'})", "neutral", ""},
		{"conditionTone(null)", "neutral", ""},
		{"conditionTone({'type': 'Ready', 'status': 'True'}, {'Ready': 'sideways'})", nil, `conditionTone: polarity of "Ready" is sideways`},
	})

	readinessCases := []struct {
		name  string
		obj   map[string]any
		state string
		tone  string
		why   string
	}{
		{"ready", conditioned(cond("Ready", "True", "ReconciliationSucceeded")), "Ready", "ok", "ReconciliationSucceeded"},
		{"progressing", conditioned(cond("Ready", "False", "Progressing")), "Reconciling", "info", "Progressing"},
		{"unknown ready", conditioned(cond("Ready", "Unknown", "Progressing")), "Reconciling", "info", "Progressing"},
		{"failed", conditioned(cond("Ready", "False", "BuildFailed")), "Failed", "error", "BuildFailed"},
		{"stalled", conditioned(cond("Ready", "True", "x"), cond("Stalled", "True", "Stuck")), "Failed", "error", "Stuck"},
		{"reconciling", conditioned(cond("Ready", "True", "x"), cond("Reconciling", "True", "NewGeneration")), "Reconciling", "info", "NewGeneration"},
		{"crossplane not synced", conditioned(cond("Ready", "True", "Available"), cond("Synced", "False", "ReconcileError")), "Failed", "error", "ReconcileError"},
		{"suspended", map[string]any{"spec": map[string]any{"suspend": true}, "status": conditioned(cond("Ready", "True", "x"))["status"]}, "Suspended", "warn", "Suspended"},
		{"deployment", conditioned(cond("Available", "True", "MinimumReplicasAvailable"), cond("Progressing", "True", "NewReplicaSetAvailable")), "Ready", "ok", "positive conditions met"},
		{"pod failed", map[string]any{"status": map[string]any{"phase": "Failed"}}, "Failed", "error", "Failed"},
		{"no conditions", map[string]any{"status": map[string]any{}}, "Unknown", "neutral", ""},
		{"null", nil, "Unknown", "neutral", ""},
	}
	for _, c := range readinessCases {
		got := mustEval(t, Default(), "readiness(self)", map[string]any{"self": c.obj})
		want := map[string]any{"state": c.state, "tone": c.tone, "reason": c.why, "message": ""}
		if m, ok := got.(map[string]any); ok && strings.Contains(m["message"].(string), " says ") {
			want["message"] = m["message"]
			testza.AssertEqual(t, true, strings.HasSuffix(m["message"].(string), " says "+c.why), c.name)
		}
		testza.AssertEqual(t, want, got, c.name)
	}
	testza.AssertEqual(t, "Unknown", mustEval(t, Default(), "readiness(3).state", nil))
}

func TestToneAndFormatHelpers(t *testing.T) {
	runCases(t, nil, []helperCase{
		{"toneOf('CrashLoopBackOff')", "error", ""},
		{"toneOf('Running')", "ok", ""},
		{"toneOf('PENDING')", "info", ""},
		{"toneOf('OutOfSync')", "warn", ""},
		{"toneOf('NotReady')", "error", ""},
		{"toneOf('Init:CrashLoopBackOff')", "error", ""},
		{"toneOf('Weird')", "neutral", ""},
		{"toneOf('')", "neutral", ""},
		{"toneOf(true)", "ok", ""},
		{"toneOf(false)", "error", ""},
		{"toneOf(null)", "neutral", ""},
		{"toneOf(3)", "neutral", ""},
		{"toneOf(health({'phase': 'Failed'}))", "error", ""},
		{"toneOf(health({'phase': 'Pending'}))", "info", ""},
		{"toneOf(readiness({'spec': {'suspend': true}}))", "warn", ""},
		{"toneOf(optional.of('ready'))", "ok", ""},

		{"plural(3, 'node')", "3 nodes", ""},
		{"plural(1, 'node')", "1 node", ""},
		{"plural(0, 'node')", "0 nodes", ""},
		{"plural(-1, 'node')", "-1 nodes", ""},
		{"plural(2, 'policy', 'policies')", "2 policies", ""},
		{"plural(1.0, 'core')", "1 core", ""},
		{"plural(1.5, 'core')", "1.5 cores", ""},
		{"plural(size([1, 2]), 'item')", "2 items", ""},
		{"plural('3', 'node')", nil, `plural: "3" is no number`},

		{"truncate('hello world', 5)", "hell…", ""},
		{"truncate('hello', 5)", "hello", ""},
		{"truncate('héllo wörld', 3)", "hé…", ""},
		{"truncate('abc', 1)", "…", ""},
		{"truncate('abc', 0)", "", ""},
		{"truncate('abc', -2)", "", ""},
		{"truncate('', 3)", "", ""},

		{"humanize(12345)", "12.3k", ""},
		{"humanize(999)", "999", ""},
		{"humanize(1000)", "1k", ""},
		{"humanize(999950)", "1M", ""},
		{"humanize(-12345)", "-12.3k", ""},
		{"humanize(0)", "0", ""},
		{"humanize(1.25)", "1.3", ""},
		{"humanize(9223372036854775807)", "9.2E", ""},
		{"humanize(18446744073709551615u)", "18.4E", ""},
		{"humanize('12')", nil, `humanize: "12" is no number`},
	})
}

func TestKubernetesHelpers(t *testing.T) {
	obj := map[string]any{
		"metadata": map[string]any{"namespace": "web", "labels": map[string]any{"app.kubernetes.io/name": "shop", "tier": "fe"}},
		"spec": map[string]any{
			"issuerRef": cert["spec"].(map[string]any)["issuerRef"],
			"sourceRef": map[string]any{"kind": "GitRepository", "name": "repo", "namespace": "flux-system"},
			"template":  map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "app", "image": "ghcr.io/org/app:1.2"}}}},
		},
	}
	runCases(t, map[string]any{"self": obj, "metadata": obj["metadata"], "spec": obj["spec"]}, []helperCase{
		{"ref('core.v1.secrets', metadata.namespace, 'tls')", map[string]any{"gvr": "core.v1.secrets", "namespace": "web", "name": "tls"}, ""},
		{"refOf(spec.issuerRef, metadata.namespace)", map[string]any{"group": "cert-manager.io", "kind": "ClusterIssuer", "name": "le", "namespace": "web", "text": "ClusterIssuer/le"}, ""},
		{"refOf(spec.sourceRef, metadata.namespace).namespace", "flux-system", ""},
		{"refOf(spec.sourceRef, metadata.namespace, 'source.toolkit.fluxcd.io')", map[string]any{"group": "source.toolkit.fluxcd.io", "kind": "GitRepository", "name": "repo", "namespace": "flux-system", "text": "GitRepository/repo"}, ""},
		{"refOf(spec.issuerRef, metadata.namespace, 'other.io').group", "cert-manager.io", ""},
		{"refOf({'apiVersion': 'apps/v1', 'kind': 'ReplicaSet', 'name': 'r', 'uid': 'u'})", map[string]any{"apiVersion": "apps/v1", "kind": "ReplicaSet", "name": "r", "text": "ReplicaSet/r"}, ""},
		{"refOf({'apiGroup': 'rbac.authorization.k8s.io', 'kind': 'Role', 'name': 'r'}).group", "rbac.authorization.k8s.io", ""},
		{"refOf(controllerRef({'ownerReferences': [{'apiVersion': 'v1', 'kind': 'Node', 'name': 'n', 'controller': true}]})).text", "Node/n", ""},
		{"refOf({'kind': 'X'})", nil, "refOf: a reference needs a kind and a name"},
		{"refOf(null)", nil, "refOf: null_type is no reference"},

		{"selectorString({'app': 'web', 'tier': 'fe'})", "app=web,tier=fe", ""},
		{"selectorString({'matchLabels': {'app': 'web'}, 'matchExpressions': [{'key': 'tier', 'operator': 'In', 'values': ['fe', 'be']}]})", "app=web,tier in (be,fe)", ""},
		{"selectorString({'matchExpressions': [{'key': 'gpu', 'operator': 'Exists'}]})", "gpu", ""},
		{"selectorString({})", "", ""},
		{"selectorString({'app': 1})", nil, `selectorString: label "app" has a int64 value`},
		{"selectorString({'matchExpressions': [{'key': 'a', 'operator': 'Near'}]})", nil, "selectorString:"},
		{"selectorString('tier in (fe),app=web')", "app=web,tier in (fe)", ""},
		{"selectorString('a in (')", nil, "selectorString:"},

		{"matchesSelector(metadata.labels, {'matchLabels': {'tier': 'fe'}})", true, ""},
		{"matchesSelector(metadata.labels, {'tier': 'be'})", false, ""},
		{"matchesSelector(metadata.labels, 'app.kubernetes.io/name=shop,tier!=db')", true, ""},
		{"matchesSelector(metadata.labels, {'matchExpressions': [{'key': 'tier', 'operator': 'NotIn', 'values': ['fe']}]})", false, ""},
		{"matchesSelector(null, {'matchLabels': {}})", true, ""},
		{"matchesSelector(metadata.labels, null)", false, ""},
		{"matchesSelector(metadata.labels, 'a in (')", nil, "matchesSelector:"},
		{"matchesSelector('x', 'a=b')", nil, "matchesSelector: labels are"},

		{"parseImage('nginx')", map[string]any{"registry": "docker.io", "repository": "nginx", "tag": "latest", "digest": ""}, ""},
		{"parseImage(spec.template.spec.containers[0].image).tag", "1.2", ""},
		{"parseImage('ghcr.io/org/app:1.2@sha256:abc')", map[string]any{"registry": "ghcr.io", "repository": "org/app", "tag": "1.2", "digest": "sha256:abc"}, ""},
		{"parseImage('localhost:5000/app')", map[string]any{"registry": "localhost:5000", "repository": "app", "tag": "latest", "digest": ""}, ""},
		{"parseImage('org/app:v1').registry", "docker.io", ""},
		{"parseImage('app@sha256:x').tag", "", ""},
		{"parseImage('')", nil, "parseImage: empty image reference"},
		{"parseImage('ghcr.io/:1')", nil, "has no repository"},

		{"fromJson('{\"a\": [1, 2.5, \"x\"], \"b\": null}')", map[string]any{"a": []any{int64(1), 2.5, "x"}, "b": nil}, ""},
		{"fromJson('123456789012345678901234567890')", 1.2345678901234568e29, ""},
		{"fromJson('{')", nil, "fromJson:"},
		{"fromJson('1 2')", nil, "fromJson: more than one JSON value"},
		{"fromYaml('a: 1\\nb: [x, z]')", map[string]any{"a": int64(1), "b": []any{"x", "z"}}, ""},
		// YAML 1.1 scalars, as kubectl reads manifests.
		{"fromYaml('k: y').k", true, ""},
		{"fromYaml('')", nil, ""},
		{"fromYaml('a: [')", nil, "fromYaml:"},
		{"toJson({'b': 1, 'a': [true, null, 1.5]})", `{"a":[true,null,1.5],"b":1}`, ""},
		{"toJson(t('2026-01-02T03:04:05Z'))", `"2026-01-02T03:04:05Z"`, ""},
		{"toJson('<x> & y')", `"<x> & y"`, ""},
		{"toJson(metadata.labels)", `{"app.kubernetes.io/name":"shop","tier":"fe"}`, ""},
		{"toJson(0.0 / 0.0)", nil, "toJson:"},
		{"toYaml({'b': 1, 'a': 'x'})", "a: x\nb: 1\n", ""},
		{"fromYaml(toYaml(spec.template)) == spec.template", true, ""},

		{"dig(self, 'spec.template.spec.containers[0].image')", "ghcr.io/org/app:1.2", ""},
		{"dig(self, \"metadata.labels['app.kubernetes.io/name']\")", "shop", ""},
		{"dig(self, '.spec.sourceRef.kind')", "GitRepository", ""},
		{"dig(self, 'spec.nope.deeper').hasValue()", false, ""},
		{"dig(self, 'spec.template.spec.containers[5]').hasValue()", false, ""},
		{"dig(self, 'spec.template[0]').hasValue()", false, ""},
		{"dig(self, 'metadata.namespace.x').hasValue()", false, ""},
		{"dig(self, '').hasValue()", true, ""},
		{"dig(null, 'a').hasValue()", false, ""},
		{"dig(self, 'spec[')", nil, "dig: unclosed ["},
		{"dig(self, 'spec..x')", nil, "dig: empty name"},
		{"dig(self, 'spec[-1]')", nil, "dig: index"},
	})

	// Past a cell's limits anyway; a panel's list expression could pay for it.
	big := strings.Repeat(" ", MaxDecodeInput) + "1"
	for _, c := range []struct {
		lim Limits
		err string
	}{{PanelLimits(ListCostLimit), "fromJson: input of 262145 bytes is over the 262144 byte limit"}, {CellLimits(CellCostLimit), "cost limit"}} {
		prg, err := program(Default(), "fromJson(s)", c.lim)
		testza.AssertNoError(t, err)
		_, _, err = run(prg, map[string]any{"s": big})
		testza.AssertContains(t, err.Error(), c.err)
	}
}

func TestListMacros(t *testing.T) {
	vars := map[string]any{
		"results": []any{map[string]any{"result": "pass"}, map[string]any{"result": "fail"}, map[string]any{"result": "pass"}},
		"taints":  []any{map[string]any{"key": "a", "effect": "NoSchedule"}, map[string]any{"key": "b"}, map[string]any{"key": "a", "effect": "NoExecute"}},
		"items":   []any{map[string]any{"cpu": "250m"}, map[string]any{"cpu": "500m"}},
	}
	runCases(t, vars, []helperCase{
		{"results.countBy(r, r.result)", map[string]any{"pass": int64(2), "fail": int64(1)}, ""},
		{"taints.groupBy(t, t.key)", map[string]any{
			"a": []any{map[string]any{"key": "a", "effect": "NoSchedule"}, map[string]any{"key": "a", "effect": "NoExecute"}},
			"b": []any{map[string]any{"key": "b"}},
		}, ""},
		{"taints.groupBy(t, t.key).a.size()", int64(2), ""},
		{"items.sumBy(i, cores(i.cpu))", 0.75, ""},
		{"[].countBy(x, x)", map[string]any{}, ""},
		{"[].sumBy(x, x)", 0.0, ""},
		{"[1, 2u, 0.5].sumBy(x, x)", 3.5, ""},
		{"[1, true, null, 'a', 1].countBy(x, x)", map[string]any{"1": int64(2), "true": int64(1), "": int64(1), "a": int64(1)}, ""},
		{"[1, 'a'].sumBy(x, x)", nil, `sumBy: "a" is no number`},
		{"[[1]].countBy(x, x)", nil, "countBy: a key must be a string, number, bool or null"},
		{"taints.groupBy(t, t.nope)", nil, "no such key"},
	})
	_, err := Default().Parse("results.countBy(r.x, r)")
	testza.AssertNotNil(t, err)
}

// Every helper declares its cost, statically and at run time; a helper
// whose input is large costs more and hits the cell limit.
func TestHelperCosts(t *testing.T) {
	funcs := Default().Full().Functions()
	for _, h := range helpers() {
		fn, ok := funcs[h.name]
		if !ok {
			t.Errorf("%s is not declared", h.name)
			continue
		}
		testza.AssertEqual(t, len(h.overloads), len(fn.OverloadDecls()), h.name)
		for _, o := range h.overloads {
			testza.AssertGreater(t, o.cost.base, uint64(0), o.id)
		}
	}

	env, err := Default().Full().Extend(cel.Variable("self", cel.DynType), cel.Variable("s", cel.StringType))
	testza.AssertNoError(t, err)
	checked, iss := env.Compile("parseImage(s)")
	testza.AssertNil(t, iss)
	est, err := env.EstimateCost(checked, sizes{"s": 1000})
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, est.Max >= 101 && est.Max < 110, est)

	cost := func(expr string, vars map[string]any) uint64 {
		ast, iss := env.Compile(expr)
		testza.AssertNil(t, iss, expr)
		prg, err := Plan(env, ast, PanelLimits(ListCostLimit))
		testza.AssertNoError(t, err)
		_, used, err := run(prg, vars)
		testza.AssertNoError(t, err, expr)
		return used.Cost
	}
	short, long := cost("parseImage(s).tag", map[string]any{"s": "abcd"}), cost("parseImage(s).tag", map[string]any{"s": strings.Repeat("a", 10_000)})
	testza.AssertGreater(t, long, short+900)

	conds := make([]any, 100_000)
	for i := range conds {
		conds[i] = map[string]any{"type": "X", "status": "True"}
	}
	ast, _ := env.Compile("readiness(self).state")
	prg, err := Plan(env, ast, CellLimits(CellCostLimit))
	testza.AssertNoError(t, err)
	_, _, err = run(prg, map[string]any{"self": map[string]any{"status": map[string]any{"conditions": conds}}})
	testza.AssertContains(t, err.Error(), "cost limit")
}

// sizes is a size estimator with fixed sizes for top-level variables.
type sizes map[string]uint64

func (s sizes) EstimateSize(n checker.AstNode) *checker.SizeEstimate {
	if p := n.Path(); len(p) == 1 {
		if v, ok := s[p[0]]; ok {
			return &checker.SizeEstimate{Min: v, Max: v}
		}
	}
	return nil
}

func (sizes) EstimateCallCost(string, string, *checker.AstNode, []checker.AstNode) *checker.CallEstimate {
	return nil
}

// No helper panics, whatever it is given: every overload over a matrix of
// odd values either answers or fails with an error of its own.
func TestHelpersNeverPanic(t *testing.T) {
	odd := []any{
		nil, "", "junk", "1Gi", "2026-01-02T03:04:05Z", int64(0), int64(-1), int64(1) << 62, uint64(1) << 63, 0.0, -1.5, 1e308,
		true, []any{}, []any{nil, "x", int64(1)}, map[string]any{}, map[string]any{"status": "x", "spec": []any{}, "conditions": int64(1)},
		map[string]any{"kind": int64(1), "name": []any{}}, time.Unix(0, 0), types.OptionalNone, 90 * time.Second,
	}
	for _, h := range helpers() {
		if strings.HasPrefix(h.name, "@") {
			continue
		}
		for _, o := range h.overloads {
			args := []string{"a", "b", "c"}[:len(o.args)]
			expr := h.name + "(" + strings.Join(args, ", ") + ")"
			prg := compileDyn(t, expr, args)
			n := 0
			var each func(vars map[string]any, i int)
			each = func(vars map[string]any, i int) {
				if i == len(args) {
					n++
					_, _, err := run(prg, vars)
					if err != nil && strings.Contains(err.Error(), "internal error") {
						t.Errorf("%s with %v: %v", expr, vars, err)
					}
					return
				}
				for _, v := range odd {
					next := map[string]any{}
					for k, x := range vars {
						next[k] = x
					}
					next[args[i]] = v
					each(next, i+1)
				}
			}
			each(map[string]any{}, 0)
			testza.AssertGreater(t, n, 0, expr)
		}
	}
}

func compileDyn(t *testing.T, expr string, names []string) *Program {
	t.Helper()
	opts := make([]cel.EnvOption, len(names))
	for i, n := range names {
		opts[i] = cel.Variable(n, cel.DynType)
	}
	env, err := Default().Full().Extend(opts...)
	testza.AssertNoError(t, err)
	ast, iss := env.Compile(expr)
	if iss != nil && iss.Err() != nil {
		t.Fatal(iss.Err())
	}
	prg, err := Plan(env, ast, PanelLimits(PanelScalarCostLimit))
	testza.AssertNoError(t, err)
	return prg
}
