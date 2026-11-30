package realtimetest

import (
	"sync"

	"github.com/Vilsol/klados/internal/realtime"
)

// Plans is a scripted realtime.LoadPlans: DefaultPlan unless Set says
// otherwise for a (context, gvr). It returns plans as set, without checking
// them, so a suite can hand a Store an invalid one.
type Plans struct {
	mu      sync.Mutex
	plans   map[[2]string]realtime.LoadPlan
	calls   int
	changes fanout[string]
}

func NewPlans() *Plans { return &Plans{plans: map[[2]string]realtime.LoadPlan{}} }

var _ realtime.LoadPlans = (*Plans)(nil)

// Set makes Plan return plan for (context, gvr) and announces the change for
// context.
func (p *Plans) Set(context, gvr string, plan realtime.LoadPlan) {
	p.mu.Lock()
	p.plans[[2]string{context, gvr}] = plan
	p.mu.Unlock()
	p.changes.Publish(context)
}

func (p *Plans) Plan(context, gvr string) realtime.LoadPlan {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if plan, ok := p.plans[[2]string{context, gvr}]; ok {
		return plan
	}
	return realtime.DefaultPlan()
}

// Calls counts Plan calls.
func (p *Plans) Calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *Plans) OnChange(fn func(context string)) func() { return p.changes.Subscribe(fn) }

// The selectors of the Secrets plan's steps (section 22.10).
const (
	HelmType    = "helm.sh/release.v1"
	HelmStep    = "type=" + HelmType
	NonHelmStep = "type!=" + HelmType
)

// SecretsPlan is the Secrets plan of section 22.3: non-Helm Secrets in full,
// Helm release Secrets as metadata with Keys = 1; with first, behind a
// metadata sweep of everything.
func SecretsPlan(first bool, sweep realtime.FullSweep) realtime.LoadPlan {
	p := realtime.LoadPlan{Steps: []realtime.LoadStep{
		{FieldSelector: NonHelmStep, Fidelity: realtime.FidelityFull},
		{FieldSelector: HelmStep, Fidelity: realtime.FidelityMetadata, Cells: map[string]realtime.Cell{"Keys": realtime.IntCell(1)}},
	}}
	if first {
		p.First = &realtime.LoadStep{Fidelity: realtime.FidelityMetadata}
		p.FullSweep = sweep
	}
	return p
}

// MetadataFirstPlan is DefaultPlan behind a metadata sweep.
func MetadataFirstPlan(sweep realtime.FullSweep) realtime.LoadPlan {
	p := realtime.DefaultPlan()
	p.First = &realtime.LoadStep{Fidelity: realtime.FidelityMetadata}
	p.FullSweep = sweep
	return p
}
