package engine

import (
	"context"
	"maps"
	"slices"
	"sync"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// Plans is the realtime.LoadPlans of the app (docs/REALTIME_REDESIGN.md,
// section 22.3): the steps a kind's descriptor declares, a first sweep when
// the settings of the context ask for one and the descriptor does not opt
// out, DefaultPlan for virtual kinds. Plan reads what NewPlans and Refresh
// cached; descriptors are read once per kind between Refreshes.
type Plans struct {
	ctx        context.Context
	descriptor func(gvr string) *resource.Descriptor
	virtual    func(gvr string) bool

	// Serialises Refresh, so callbacks run one at a time in publish order.
	publish sync.Mutex

	mu       sync.Mutex
	settings config.LoadingSettings
	kinds    map[string]kindPlan
	gen      uint64
	// The fault last logged per kind, so a plugin reload with the same
	// invalid plan logs nothing new.
	logged  map[string]string
	subs    map[uint64]func(string)
	nextSub uint64
}

type kindPlan struct {
	steps   []realtime.LoadStep
	never   bool
	virtual bool
}

func (k kindPlan) equal(o kindPlan) bool {
	return k.never == o.never && k.virtual == o.virtual && slices.EqualFunc(k.steps, o.steps, realtime.LoadStep.Equal)
}

var _ realtime.LoadPlans = (*Plans)(nil)

// NewPlans plans kinds by descriptor (plugin columns merged in, which keeps
// a built-in descriptor's loadPlan) and settings. virtual reports the GVRs
// served by virtual Sources, whose descriptors need not say IsVirtual; nil
// means none. ctx carries the logger.
func NewPlans(ctx context.Context, descriptor func(gvr string) *resource.Descriptor, virtual func(gvr string) bool, settings config.LoadingSettings) *Plans {
	return &Plans{
		ctx:        ctx,
		descriptor: descriptor,
		virtual:    virtual,
		settings:   settings,
		kinds:      map[string]kindPlan{},
		logged:     map[string]string{},
		subs:       map[uint64]func(string){},
	}
}

func (p *Plans) Plan(context, gvr string) realtime.LoadPlan {
	k := p.kind(gvr)
	if k.virtual {
		return realtime.DefaultPlan()
	}
	p.mu.Lock()
	s := p.settings.For(context)
	p.mu.Unlock()
	plan := realtime.LoadPlan{Steps: slices.Clone(k.steps)}
	if s.MetadataFirst && !k.never && slices.ContainsFunc(k.steps, func(st realtime.LoadStep) bool { return st.Fidelity == realtime.FidelityFull }) {
		plan.First = &realtime.LoadStep{Fidelity: realtime.FidelityMetadata}
		plan.FullSweep = fullSweep(s.FullSweep)
	}
	return plan
}

func fullSweep(s string) realtime.FullSweep {
	switch s {
	case config.FullSweepOnDemand:
		return realtime.FullSweepOnDemand
	case config.FullSweepAuto:
		return realtime.FullSweepAuto
	}
	return realtime.FullSweepAlways
}

func (p *Plans) kind(gvr string) kindPlan {
	p.mu.Lock()
	k, ok := p.kinds[gvr]
	gen := p.gen
	p.mu.Unlock()
	if ok {
		return k
	}
	k = p.compute(gvr)
	p.mu.Lock()
	if p.gen == gen {
		p.kinds[gvr] = k
	}
	p.mu.Unlock()
	return k
}

// compute reads gvr's descriptor; called without p.mu.
func (p *Plans) compute(gvr string) kindPlan {
	if p.virtual != nil && p.virtual(gvr) {
		return kindPlan{virtual: true}
	}
	d := p.descriptor(gvr)
	if d == nil {
		return kindPlan{steps: realtime.DefaultPlan().Steps}
	}
	if d.IsVirtual {
		return kindPlan{virtual: true}
	}
	plan, err := d.LoadPlan.Plan()
	if err != nil {
		p.mu.Lock()
		first := p.logged[gvr] != err.Error()
		p.logged[gvr] = err.Error()
		p.mu.Unlock()
		if first {
			slox.Warn(p.ctx, "ignoring an invalid load plan", "gvr", gvr, "error", err)
		}
		return kindPlan{steps: realtime.DefaultPlan().Steps}
	}
	return kindPlan{steps: plan.Steps, never: d.LoadPlan != nil && d.LoadPlan.MetadataFirst == resource.LoadPlanNever}
}

// OnChange follows the callback rules of the realtime package; fn runs on
// the goroutine calling Refresh.
func (p *Plans) OnChange(fn func(context string)) func() {
	p.mu.Lock()
	id := p.nextSub
	p.nextSub++
	p.subs[id] = fn
	p.mu.Unlock()
	return func() {
		p.mu.Lock()
		delete(p.subs, id)
		p.mu.Unlock()
	}
}

// Refresh takes new settings and reads the descriptors of the kinds planned
// so far again, then announces the contexts whose plans changed: "" when
// the global settings or a descriptor's plan did, else each context whose
// own settings resolve differently. Call it after the config or the plugins
// change.
func (p *Plans) Refresh(settings config.LoadingSettings) {
	p.publish.Lock()
	defer p.publish.Unlock()

	p.mu.Lock()
	gvrs := slices.Collect(maps.Keys(p.kinds))
	p.mu.Unlock()
	fresh := make(map[string]kindPlan, len(gvrs))
	for _, gvr := range gvrs {
		fresh[gvr] = p.compute(gvr)
	}

	p.mu.Lock()
	// Compared before the swap: once fresh is p.kinds, Plan adds to it.
	all := config.LoadingSettings{Global: p.settings.Global}.For("") != config.LoadingSettings{Global: settings.Global}.For("")
	for gvr, k := range fresh {
		if prev, ok := p.kinds[gvr]; ok && !prev.equal(k) {
			all = true
		}
	}
	old := p.settings
	p.settings, p.kinds = settings, fresh
	p.gen++
	ids := slices.Sorted(maps.Keys(p.subs))
	p.mu.Unlock()

	var changed []string
	if all {
		changed = []string{""}
	} else {
		names := map[string]bool{}
		for name := range old.Clusters {
			names[name] = true
		}
		for name := range settings.Clusters {
			names[name] = true
		}
		for _, name := range slices.Sorted(maps.Keys(names)) {
			if old.For(name) != settings.For(name) {
				changed = append(changed, name)
			}
		}
	}
	for _, id := range ids {
		for _, name := range changed {
			p.mu.Lock()
			fn, ok := p.subs[id]
			p.mu.Unlock()
			if !ok {
				break
			}
			fn(name)
		}
	}
}
