package celenv

import (
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/google/cel-go/cel"
)

// The point of the helpers: the experiment's densest template expressions
// (spikes/pluginui/plugins/*/ui/*.yaml) rewritten with them, each pair
// evaluating to the same value on the same objects. Run with -v for the
// evaluation cost of each.
func TestRewrittenSpikeExpressions(t *testing.T) {
	now := time.Date(2026, 1, 5, 6, 0, 0, 0, time.UTC)
	certificate := map[string]any{
		"metadata": map[string]any{"name": "web-tls", "namespace": "shop"},
		"spec":     cert["spec"],
		"status": map[string]any{
			"notBefore": "2026-01-01T00:00:00Z", "notAfter": "2026-01-31T00:00:00Z", "renewalTime": "2026-01-21T00:00:00Z",
			"conditions": []any{
				map[string]any{"type": "Ready", "status": "True", "message": "Certificate is up to date"},
				map[string]any{"type": "Issuing", "status": "True", "message": "Renewing certificate as renewal was scheduled at 2026-01-05"},
			},
		},
	}
	kustomization := func(conds ...map[string]any) map[string]any {
		o := conditioned(conds...)
		o["metadata"] = map[string]any{"name": "apps", "namespace": "flux-system"}
		o["spec"] = map[string]any{"taints": []any{}}
		return o
	}
	kustomizations := []map[string]any{
		kustomization(map[string]any{"type": "Ready", "status": "True", "reason": "ReconciliationSucceeded", "message": "Applied revision: main@sha1:abc", "lastTransitionTime": "2026-01-05T05:00:00Z"}),
		kustomization(map[string]any{"type": "Ready", "status": "False", "reason": "Progressing", "message": "Reconciliation in progress", "lastTransitionTime": "2026-01-05T05:59:00Z"}),
		kustomization(map[string]any{"type": "Ready", "status": "False", "reason": "BuildFailed", "message": "kustomize build failed", "lastTransitionTime": "2026-01-05T05:58:00Z"}),
		kustomization(),
	}
	node := func(n int) map[string]any {
		taints := make([]any, n)
		for i := range taints {
			taints[i] = map[string]any{"key": "k", "effect": "NoSchedule"}
		}
		return map[string]any{"spec": map[string]any{"taints": taints}}
	}

	pairs := []struct {
		where, old, new string
		objects         []map[string]any
	}{
		{
			"cert-manager certificate.yaml: Lifetime used, progress",
			"cel.bind(nb, int(timestamp(status.notBefore)), (double(int(host.now)) - double(nb)) / double(int(timestamp(status.notAfter)) - nb))",
			"fraction(status.notBefore, status.notAfter, host.now)",
			[]map[string]any{certificate},
		},
		{
			"cert-manager certificate.yaml: Lifetime used, label",
			"cel.bind(nb, int(timestamp(status.notBefore)), int((int(host.now) - nb) * 100 / (int(timestamp(status.notAfter)) - nb)))",
			"percent(fraction(status.notBefore, status.notAfter, host.now), 1)",
			[]map[string]any{certificate},
		},
		{
			"cert-manager certificate.yaml: Issuing block and Renew disabledWhen",
			"status.?conditions.orValue([]).exists(c, c.type == 'Issuing' && c.status == 'True')",
			"isTrue(self, 'Issuing')",
			[]map[string]any{certificate, kustomizations[0]},
		},
		{
			"cert-manager certificate.yaml: Issuing text",
			"status.?conditions.orValue([]).filter(c, c.type == 'Issuing').map(c, c.?message.orValue('a new certificate is being issued')).join('')",
			"condition(self, 'Issuing').?message.orValue('a new certificate is being issued')",
			[]map[string]any{certificate},
		},
		{
			"cert-manager certificate.yaml: State tone",
			"{'Ready': 'ok', 'Issuing': 'info', 'Failed': 'error'}[?plugins.certManagerUi.state].orValue('neutral')",
			"toneOf(plugins.certManagerUi.state)",
			[]map[string]any{
				{"plugins": map[string]any{"certManagerUi": map[string]any{"state": "Ready"}}},
				{"plugins": map[string]any{"certManagerUi": map[string]any{"state": "Issuing"}}},
				{"plugins": map[string]any{"certManagerUi": map[string]any{"state": "Failed"}}},
				{"plugins": map[string]any{"certManagerUi": map[string]any{"state": "Pondering"}}},
			},
		},
		{
			"cert-manager certificate.yaml: Conditions table, Status tone (True and False rows)",
			"row.status == 'True' ? (row.type == 'Issuing' ? 'info' : 'ok') : row.status == 'False' ? 'error' : 'neutral'",
			"conditionTone(row, {'Issuing': 'progressing'})",
			[]map[string]any{
				{"row": map[string]any{"type": "Ready", "status": "True"}},
				{"row": map[string]any{"type": "Ready", "status": "False"}},
				{"row": map[string]any{"type": "Issuing", "status": "True"}},
			},
		},
		{
			"flux-ui kustomization.yaml: Ready badge",
			"cel.bind(r, status.?conditions.orValue([]).filter(c, c.type == 'Ready'), size(r) == 0 ? 'Unknown' : r[0].status == 'True' ? 'Ready' : r[0].?reason.orValue('') == 'Progressing' ? 'Reconciling' : 'Failed')",
			"readiness(self).state",
			kustomizations,
		},
		{
			"flux-ui kustomization.yaml: Ready tone",
			"cel.bind(r, status.?conditions.orValue([]).filter(c, c.type == 'Ready'), size(r) == 0 ? 'neutral' : r[0].status == 'True' ? 'ok' : r[0].?reason.orValue('') == 'Progressing' ? 'info' : 'error')",
			"readiness(self).tone",
			kustomizations,
		},
		{
			"flux-ui kustomization.yaml: message text",
			"status.?conditions.orValue([]).filter(c, c.type == 'Ready').map(c, c.?message.orValue('')).join('')",
			"condition(self, 'Ready').?message.orValue('')",
			kustomizations,
		},
		{
			"flux-ui kustomization.yaml: message tone",
			"status.?conditions.orValue([]).exists(c, c.type == 'Ready' && c.status == 'False') ? 'error' : 'neutral'",
			"conditionStatus(self, 'Ready') == 'False' ? 'error' : 'neutral'",
			kustomizations,
		},
		{
			"flux-ui kustomization.yaml: Last reconciled",
			"status.?conditions.orValue([]).filter(c, c.type == 'Ready').map(c, c.lastTransitionTime).join('')",
			"condition(self, 'Ready').?lastTransitionTime.orValue('')",
			kustomizations,
		},
		{
			"node-annotator taint-badge.yaml: badge",
			"cel.bind(n, size(spec.?taints.orValue([])), string(n) + (n == 1 ? ' taint' : ' taints'))",
			"plural(size(spec.?taints.orValue([])), 'taint')",
			[]map[string]any{node(0), node(1), node(3)},
		},
	}
	for _, p := range pairs {
		for i, obj := range p.objects {
			vars := map[string]any{"self": obj, "host": map[string]any{"now": now}}
			for k, v := range obj {
				vars[k] = v
			}
			oldVal, oldCost := evalCost(t, p.old, vars)
			newVal, newCost := evalCost(t, p.new, vars)
			testza.AssertEqual(t, oldVal, newVal, p.where, i)
			t.Logf("%s, object %d: %v; cost %d -> %d", p.where, i, newVal, oldCost, newCost)
		}
		t.Logf("%s\n  old (%d chars): %s\n  new (%d chars): %s", p.where, len(p.old), p.old, len(p.new), p.new)
	}
}

func evalCost(t *testing.T, expr string, vars map[string]any) (any, uint64) {
	t.Helper()
	p, err := Default().Parse(expr)
	testza.AssertNoError(t, err, expr)
	opts := make([]cel.EnvOption, len(p.Free))
	for i, name := range p.Free {
		opts[i] = cel.Variable(name, cel.DynType)
	}
	env, err := p.Env.Extend(opts...)
	testza.AssertNoError(t, err)
	checked, iss := env.Check(p.Ast)
	if iss != nil && iss.Err() != nil {
		t.Fatal(expr, iss.Err())
	}
	prg, err := env.Program(checked, cel.EvalOptions(cel.OptTrackCost), cel.CostLimit(CellCostLimit))
	testza.AssertNoError(t, err)
	val, det, err := prg.Eval(vars)
	testza.AssertNoError(t, err, expr)
	native, err := toNative(val)
	testza.AssertNoError(t, err, expr)
	return native, *det.ActualCost()
}
