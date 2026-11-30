package realtime

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Load plans (docs/REALTIME_REDESIGN.md, section 22). The package comment
// gives the rules; the types and helpers here are their normative form, used
// by the Stores, the reference Stores and descriptor loading alike.

// LoadStep is one list-and-watch of a Store's plan: one Source, one Sink.
type LoadStep struct {
	// ANDed with the key's own selector (always empty for a Store that has a
	// plan); only field=value and field!=value terms (ValidatePlan).
	FieldSelector string
	// FidelityFull or FidelityMetadata.
	Fidelity Fidelity
	// Metadata steps only: constant cells by column id, for values known by
	// convention rather than read from the object (Helm release Secrets:
	// Keys = 1). A constant for column C also answers SortCellID(C).
	Cells map[string]Cell
}

// Equal reports whether s and o describe the same list-and-watch, so a
// re-plan can keep a running step (Store rules, "Re-planning").
func (s LoadStep) Equal(o LoadStep) bool {
	return s.FieldSelector == o.FieldSelector && s.Fidelity == o.Fidelity && maps.Equal(s.Cells, o.Cells)
}

// Partial is what a metadata step's objects hold, as the Projector needs it
// (Projector.Project). A Store builds it once per step with PartialFor.
type Partial struct {
	// Top-level fields filled besides apiVersion, kind and metadata: the
	// keys of SelectorFills(step.FieldSelector), sorted.
	Fields []string
	// The step's constant cells (LoadStep.Cells).
	Cells map[string]Cell
	// A later step delivers the object in full: cells that cannot be
	// computed are CellPending, else CellUnavailable. True for the first
	// sweep, false for a metadata step of Steps (they are final).
	Upgrades bool
}

// PartialFor is the Partial of a metadata step; nil for a full step.
// upgrades is true for the first sweep only.
func PartialFor(step LoadStep, upgrades bool) *Partial {
	if step.Fidelity != FidelityMetadata {
		return nil
	}
	return &Partial{Fields: slices.Sorted(maps.Keys(SelectorFills(step.FieldSelector))), Cells: step.Cells, Upgrades: upgrades}
}

// FullSweep says when the full steps of a plan with a first sweep run
// (setting realtime.loading.fullSweep, section 22.9).
type FullSweep uint8

const (
	// The full steps start as soon as the first sweep has loaded.
	FullSweepAlways FullSweep = iota
	// The full steps start on the first Store.Upgrade after the first sweep
	// has loaded (demand: "Load details", a sort or CEL filter on a cell
	// pending for details, an export). Metadata steps start without demand.
	FullSweepOnDemand
	// Always, unless the Store holds more than AutoFullSweepLimit visible
	// Records when its first sweep has loaded: then OnDemand. Decided once
	// per Store, at that moment.
	FullSweepAuto
)

// AutoFullSweepLimit is the size above which FullSweepAuto waits for demand.
const AutoFullSweepLimit = 50_000

// LoadPlan is how a Store loads its key (section 22.3).
type LoadPlan struct {
	// The metadata sweep of everything, run before Steps and retired once
	// every step of Steps has loaded (or cannot load); nil without metadata
	// first. Always LoadStep{Fidelity: FidelityMetadata}.
	First *LoadStep
	// The steady state. Their selectors partition the kind: every object
	// matches exactly one step.
	Steps []LoadStep
	// When the full steps run; FullSweepAlways without First.
	FullSweep FullSweep
}

// MaxLoadSteps and MaxStepCells bound a plan (ValidatePlan).
const (
	MaxLoadSteps = 8
	MaxStepCells = 16
)

// RetireTimeout is how long a retired sweep's entries that are newer than
// every step's list are kept waiting for a step to deliver them (Store
// rules, "Retirement").
const RetireTimeout = 60 * time.Second

// DefaultPlan is one full step without selector: how every Store loaded
// before load plans, and the plan of every Store with a field selector or a
// virtual Source.
func DefaultPlan() LoadPlan { return LoadPlan{Steps: []LoadStep{{Fidelity: FidelityFull}}} }

// IsDefault reports whether p loads like DefaultPlan.
func (p LoadPlan) IsDefault() bool { return p.Equal(DefaultPlan()) }

// Equal reports whether p and q are the same plan.
func (p LoadPlan) Equal(q LoadPlan) bool {
	if (p.First == nil) != (q.First == nil) || (p.First != nil && !p.First.Equal(*q.First)) {
		return false
	}
	return p.FullSweep == q.FullSweep && slices.EqualFunc(p.Steps, q.Steps, LoadStep.Equal)
}

// LoadPlans decides the plan of every Store whose key has no field selector;
// the engine implements it over descriptors and settings (section 22.3),
// realtimetest.Plans scripts it.
//
//   - Plan reads caches only and never blocks; Stores call it when they
//     start a Store, and again after OnChange for its context. It returns
//     DefaultPlan for virtual GVRs (their Sources ignore steps) and gives no
//     First to a kind whose descriptor says metadataFirst: never.
//   - A Store validates what Plan returns (ValidatePlan) and uses
//     DefaultPlan instead when it fails, logging it once per Store.
//   - OnChange follows the callback rules (package rules 2 to 5). fn gets a
//     context whose plans may have changed, "" for every context; it is a
//     hint, so a call that changes nothing is harmless.
type LoadPlans interface {
	Plan(context, gvr string) LoadPlan
	OnChange(fn func(context string)) (cancel func())
}

// ValidatePlan checks the rules of section 22.3:
//   - 1 to MaxLoadSteps steps, each FidelityFull or FidelityMetadata;
//   - selectors made only of field=value and field!=value terms
//     (comma-separated, no "==", no backslash escapes);
//   - one step: no selector. Several: every selector is on one and the same
//     field F; each step but one is a single F=v with its own v, and exactly
//     one step is F!=v for every such v and nothing else, so the steps
//     partition the kind;
//   - constant cells only on metadata steps, at most MaxStepCells, keyed by
//     a non-empty column id that is not a derived id, holding a string, int,
//     double, bool or time;
//   - First nil, or exactly LoadStep{Fidelity: FidelityMetadata}, and only
//     when some step is full; FullSweep other than FullSweepAlways only with
//     First.
func ValidatePlan(p LoadPlan) error {
	if len(p.Steps) == 0 || len(p.Steps) > MaxLoadSteps {
		return fmt.Errorf("a plan has 1 to %d steps, not %d", MaxLoadSteps, len(p.Steps))
	}
	full := false
	for i, s := range p.Steps {
		if err := validateStep(s); err != nil {
			return fmt.Errorf("step %d: %w", i, err)
		}
		full = full || s.Fidelity == FidelityFull
	}
	if err := validatePartition(p.Steps); err != nil {
		return err
	}
	if p.First != nil {
		if p.First.FieldSelector != "" || p.First.Fidelity != FidelityMetadata || len(p.First.Cells) > 0 {
			return errors.New("the first sweep is a metadata step without selector or cells")
		}
		if !full {
			return errors.New("a first sweep needs a full step to upgrade to")
		}
	}
	if p.FullSweep > FullSweepAuto {
		return fmt.Errorf("unknown full sweep mode %d", p.FullSweep)
	}
	if p.First == nil && p.FullSweep != FullSweepAlways {
		return errors.New("a full sweep mode other than always needs a first sweep")
	}
	return nil
}

func validateStep(s LoadStep) error {
	if s.Fidelity != FidelityFull && s.Fidelity != FidelityMetadata {
		return fmt.Errorf("fidelity %d is neither full nor metadata", s.Fidelity)
	}
	if _, err := parseSelector(s.FieldSelector); err != nil {
		return err
	}
	if len(s.Cells) > 0 && s.Fidelity != FidelityMetadata {
		return errors.New("constant cells on a full step")
	}
	if len(s.Cells) > MaxStepCells {
		return fmt.Errorf("%d constant cells, at most %d", len(s.Cells), MaxStepCells)
	}
	for id, c := range s.Cells {
		if id == "" || IsDerivedCellID(id) {
			return fmt.Errorf("constant cell id %q is not a column id", id)
		}
		switch c.Kind() {
		case CellString, CellInt, CellDouble, CellBool, CellTime:
		default:
			return fmt.Errorf("constant cell %q is not a scalar", id)
		}
	}
	return nil
}

func validatePartition(steps []LoadStep) error {
	if len(steps) == 1 {
		if steps[0].FieldSelector != "" {
			return errors.New("a single step has no selector: it must cover the whole kind")
		}
		return nil
	}
	field := ""
	values := map[string]bool{}
	var negated []selectorTerm
	negSteps := 0
	for i, s := range steps {
		terms, _ := parseSelector(s.FieldSelector)
		if len(terms) == 0 {
			return fmt.Errorf("step %d has no selector, so the steps overlap", i)
		}
		for _, t := range terms {
			if field == "" {
				field = t.field
			}
			if t.field != field {
				return fmt.Errorf("steps split on %q and %q: one field only", field, t.field)
			}
		}
		if terms[0].negated {
			for _, t := range terms {
				if !t.negated {
					return fmt.Errorf("step %d mixes = and != terms", i)
				}
			}
			negSteps++
			negated = terms
			continue
		}
		if len(terms) != 1 {
			return fmt.Errorf("step %d: a step selecting by = has one term", i)
		}
		if values[terms[0].value] {
			return fmt.Errorf("two steps select %s=%s", field, terms[0].value)
		}
		values[terms[0].value] = true
	}
	if negSteps != 1 {
		return fmt.Errorf("%d steps select by !=; exactly one must hold everything the others do not", negSteps)
	}
	seen := map[string]bool{}
	for _, t := range negated {
		if !values[t.value] || seen[t.value] {
			return fmt.Errorf("the != step must exclude exactly the values of the = steps, once each")
		}
		seen[t.value] = true
	}
	if len(seen) != len(values) {
		return fmt.Errorf("the != step must exclude every value of the = steps")
	}
	return nil
}

type selectorTerm struct {
	field, value string
	negated      bool
}

func parseSelector(sel string) ([]selectorTerm, error) {
	if sel == "" {
		return nil, nil
	}
	if strings.ContainsRune(sel, '\\') {
		return nil, fmt.Errorf("selector %q: escapes are not supported", sel)
	}
	var out []selectorTerm
	for term := range strings.SplitSeq(sel, ",") {
		t := selectorTerm{}
		var ok bool
		if t.field, t.value, ok = strings.Cut(term, "!="); ok {
			t.negated = true
		} else if t.field, t.value, ok = strings.Cut(term, "="); !ok || strings.HasPrefix(t.value, "=") {
			return nil, fmt.Errorf("selector %q: only field=value and field!=value terms", sel)
		}
		if t.field == "" || strings.ContainsAny(t.field, " =!") || strings.ContainsAny(t.value, "=!") {
			return nil, fmt.Errorf("selector %q: malformed term %q", sel, term)
		}
		out = append(out, t)
	}
	return out, nil
}

// SelectorFills returns the top-level fields a selector fixes: field=value
// terms whose field has no dot ("type=helm.sh/release.v1" gives type). A
// metadata step's objects get these fields (section 22.5); nested fields are
// never filled. Malformed selectors fill nothing.
func SelectorFills(sel string) map[string]string {
	terms, err := parseSelector(sel)
	out := map[string]string{}
	if err != nil {
		return out
	}
	for _, t := range terms {
		if !t.negated && !strings.Contains(t.field, ".") {
			out[t.field] = t.value
		}
	}
	return out
}

// CompareResourceVersions orders two resourceVersions of one object, or an
// object's against a list's (section 22.4: valid for etcd-backed kinds),
// parsed as unsigned integers; when either does not parse they compare
// equal.
func CompareResourceVersions(a, b string) int {
	x, errA := strconv.ParseUint(a, 10, 64)
	y, errB := strconv.ParseUint(b, 10, 64)
	switch {
	case errA != nil || errB != nil || x == y:
		return 0
	case x < y:
		return -1
	}
	return 1
}

// StepDone reports whether a step (or a Store) whose Source last reported
// state has finished its first snapshot: it has loaded (Live, Polling,
// Relisting) or cannot load until something changes (Forbidden,
// Unsupported, TooLarge). The classification LoadComplete uses.
func StepDone(state SourceState) bool {
	switch state {
	case StateLive, StatePolling, StateRelisting, StateForbidden, StateUnsupported, StateTooLarge:
		return true
	}
	return false
}

// CombineSteps is a Store's status over its steps without a first sweep
// (Store rules, "Status"): the worst state with that step's Message, Synced summed, and
// Loaded and Expected as LoadProgress over the steps (last holds per step
// the last status that had progress, see KeepProgress) while any step's
// snapshot is open, else 0. Since is left zero: the Store sets it when
// State changes. For one step it is that step's status unchanged, Since
// aside.
func CombineSteps(steps, last []Status) Status {
	if len(steps) == 0 {
		return Status{State: StateSyncing}
	}
	out := Status{State: steps[0].State, Message: steps[0].Message}
	open := false
	for _, s := range steps {
		if Worst(out.State, s.State) != out.State {
			out.State, out.Message = s.State, s.Message
		}
		out.Synced += s.Synced
		open = open || s.Loaded > 0 || s.Expected > 0
	}
	if open {
		out.Loaded, out.Expected = LoadProgress(steps, last)
	}
	return out
}

// Details is the progress of a Store's full sweep while its first sweep
// still holds rows (Status.Details). Zero without a first sweep, which is
// every Store without a plan, and after retirement.
type Details struct {
	// Visible Records whose UID no step of Steps holds yet (only the first
	// sweep holds them): they wait for a step. Exact: counted at commit.
	Pending int64
	// Visible Records whose UID a step of Steps holds. Pending+Loaded is the
	// Store's Record count; Loaded only rises while nothing is deleted.
	Loaded int64
	// The full steps wait for Store.Upgrade (FullSweepOnDemand, or
	// FullSweepAuto above its limit) and have not been started.
	OnDemand bool
	// Trouble of the steps: the worst state (by Worst) among the steps of
	// Steps, full or metadata, that have started and are not done (StepDone
	// false; LIVE, POLLING and RELISTING are done), with that
	// step's Message, unless it is StateSyncing or StateUnspecified, which
	// are loading as usual. Zero otherwise. The Store's own state stays the
	// first sweep's: rows are complete even while their details fail
	// (StateError, StateDisconnected), and this is how a client learns why
	// details do not arrive.
	State   SourceState
	Message string
}

// DetailsProgress sums the Details of a View's Stores (the statuses they last
// delivered): Pending and Loaded added, OnDemand when any Store with pending
// Records waits for demand, State and Message of the worst Store's.
// Store-wide counts, not filtered to the View's rows (ViewStatus.details_*).
func DetailsProgress(stores []Status) Details {
	var d Details
	for _, s := range stores {
		d.Pending += s.Details.Pending
		d.Loaded += s.Details.Loaded
		d.OnDemand = d.OnDemand || (s.Details.OnDemand && s.Details.Pending > 0)
		if st := s.Details.State; st != StateUnspecified && (d.State == StateUnspecified || Worst(d.State, st) != d.State) {
			d.State, d.Message = st, s.Details.Message
		}
	}
	return d
}

// Settles reports whether a View may apply its sort (section 22.7): its
// first load is complete (LoadComplete) and, while sortPendingForDetails > 0
// (matching Records whose sort cell is CellPending because they are
// metadata Records, Record.MetadataOnly), no Store of the View has pending
// details (Details.Pending > 0), whether they are loading or wait for
// demand: a sort on a pending cell is itself demand (View, "Demand"), so
// waiting for it costs only the time the full sweep takes, and applying the
// sort earlier would move every row as details arrive. Once a View has
// applied its sort it never returns to arrival order, whatever Settles says
// later.
func Settles(cov CoverageState, stores []Status, sortPendingForDetails int) bool {
	if !LoadComplete(cov, stores) {
		return false
	}
	if sortPendingForDetails == 0 {
		return true
	}
	for _, s := range stores {
		if s.Details.Pending > 0 {
			return false
		}
	}
	return true
}

// StepRole is the part of a Store's plan a step belongs to.
type StepRole uint8

const (
	// A step of the plan's Steps.
	RoleStep StepRole = iota
	// The plan's first sweep, also its entries kept after retirement.
	RoleFirst
)

// Entry describes what one step holds for one UID, for Visible.
type Entry struct {
	Role StepRole
	// The step's fidelity (LoadStep.Fidelity), also in rows-only mode,
	// where no Record keeps object bytes.
	Fidelity        Fidelity
	ResourceVersion string
	// When the Store started the step, increasing per Store: breaks the
	// last ties in favour of the later step.
	Seq uint64
	// Set while a tombstone of the UID is above ResourceVersion (Store
	// rules, "Deletes").
	Hidden bool
}

// Visible returns the index of the entry whose Record a Store shows for one
// UID, or -1 when there is none or every entry is hidden. Among the entries
// not hidden: higher Fidelity first, then Role (RoleStep before RoleFirst),
// then the newer ResourceVersion (CompareResourceVersions),
// then the higher Seq.
func Visible(entries []Entry) int {
	best := -1
	for i, e := range entries {
		if e.Hidden {
			continue
		}
		if best < 0 || entryBefore(e, entries[best]) {
			best = i
		}
	}
	return best
}

func entryBefore(a, b Entry) bool {
	if a.Fidelity != b.Fidelity {
		return a.Fidelity > b.Fidelity
	}
	if a.Role != b.Role {
		return a.Role < b.Role
	}
	if c := CompareResourceVersions(a.ResourceVersion, b.ResourceVersion); c != 0 {
		return c > 0
	}
	return a.Seq > b.Seq
}
