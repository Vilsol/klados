package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/session"
)

// A randomized model check of per-context state. Seeded sequences drive the
// real services through kubeconfig files appearing, disappearing, emptied,
// broken, reordered, moved (re-homed) and gaining or losing context names,
// in added paths and in $KUBECONFIG; restarts; restarts after one state
// file lost its last write (a crash); writes for a name's visible context
// and for any context, by id (read-only, Prometheus URL, saved forward,
// namespace, startup cluster), and by a held name itself; path removal in
// the app; and older-build runs that write by name.
//
// The oracle is the old name-keyed build: plain maps by context name, where
// a name means the first context of that name in load order. After every
// step, what the frontend observes for each name's visible context (the
// first listed context of the name, addressed by its id; GetConfig and
// GetSession read under the key the frontend reads, the held name or the
// id; and the effective read-only, Prometheus URL, forward and namespace the
// backend acts on) must equal what the old
// build shows, except where one of the deliberate differences below applies;
// any other divergence fails. Besides, the stored state is compared exactly
// with a reference of the design, ids with their derivation (re-homing and
// lengthening included), the failed sources with the model's own empty-file
// rule, and the issues report with the held names.
//
// State belongs to its context once migrated (decision 1): when a name
// comes to mean another context, the old build shows the name's state, this
// one the new context's own. That is no skipped difference but an
// assertion: the name's new context shows exactly the state it had when it
// was last observed (each context's state is recorded at every check, under
// its key: ctxSeen), the previous context keeps its own, and the oracle
// then continues from what the new context shows. The same at the end of a
// hold: the fields the held entry lacks show the id's own values.
//
// Deliberate differences from the old build, each recorded on the name and
// field where it starts (div); a write for the name, which both builds
// store the same way, ends it:
const (
	// The startup cluster is a context, not a name: when the name comes to
	// mean another context, it stays with the old one (decision 1).
	diffIdentity = "the startup cluster follows its context, not the name"
	// State under a name no file defined at the migration is legacy state
	// that attaches only to the one context of its name, never on ambiguity,
	// with forwards disabled and no startup cluster (decision 4, M9).
	diffLegacy = "legacy state attaches conservatively"
	// An older build's edit under a name whose context's id already has an
	// entry goes to legacy state at the next start (documented downgrade).
	diffDowngrade = "an older build's edit yields to the id's entry"
	// An older build drops the id memory, so ids are derived from paths
	// again: a context whose id was re-homed or lengthened gets another,
	// and the context at its old path may get its old one (documented
	// under "Downgrade"). What an older build cannot see (state by id) is
	// no difference once this build runs again: it shows the id's state
	// again, which the oracle takes over field by field.
	diffOlderBuild = "an older build re-derived the context's id"
	// A config.json older than session.json (its last write lost, or a
	// copy restored) can hold a name again whose session state already
	// moved to the context's id: that state is kept under the id and shows
	// again when the hold ends; a crash cannot cause this, since a release
	// writes config.json first.
	diffOlderConfig = "session state moved before the config was restored"
	// A context with state of its own keeps it at the end of a hold; the
	// held entry becomes legacy state, its startup cluster dropped (R1).
	diffOwn = "a context's own state is never shadowed by a held name"
)

// The second generator (R1) adds connections, and the first file of a held
// name that another file also defines failing to load or dropping the name
// and coming back, in either order, so that a held name comes to mean a
// context that may have settings of its own. After every step that changes
// kubeconfig files or their list, the promise is asserted directly
// (afterStep): a connected context is never left writable when it was
// connected read-only, a notice names only such a context, and a context
// with settings of its own keeps them.
//
// What it cannot generate: tabs, connectedClusters and lastActiveContext
// (session state other than the namespace), ~/.kube/config and the
// in-cluster context, imports, symlinks and a file listed twice, a newer
// schemaVersion, a config.json that cannot be written, writes that race a
// reload (TestHold_WriteDuringTheReleaseWaits covers those), and more than
// four files or three names.

var (
	modelRuns = flag.Int("model.runs", 300, "random sequences of the context-state model check")
	modelSeed = flag.Uint64("model.seed", 0, "run only this sequence of the context-state model check")
	modelFrom = flag.Uint64("model.from", 1, "the seed of the first random sequence (runs split across processes)")
)

// Seeds that failed against the code before the fourth review's fixes
// (state left under a name no list holds: 5, 181, 243), that the stronger
// oracle fails without the D1 fix (an id the memory lost becoming legacy
// state: 18, 50, 193), or that showed the model a difference it had to
// learn (the rest; 355 to 1876 with the stronger oracle: legacy state
// attaching to a name's new context, and a hold's end lost in a crash).
// The R1 fix added seeds 9, 170, 189, 219, 226, 248 and 283 (and failed 258,
// 843, 861 again): 843 found that a release a crash cut between the files
// left the context the session's part, which then counted as state of its
// own and kept the held read-only setting from applying (placement now
// counts settings in config.json only); the others taught the model that a
// context's own settings show instead of a held name's.
var modelRegressionSeeds = []uint64{5, 181, 243, 18, 50, 193, 12, 49, 54, 71, 94, 191, 258, 843, 861, 1310, 355, 382, 647, 748, 1035, 1103, 1138, 1178, 1876, 9, 170, 189, 219, 226, 248, 283, 3443}

// Sequences of the second generator (with R1's steps) that failed; they stay
// as regression cases. 2500 sequences of it passed when it was added. 2882,
// 3443 (also with the first generator) and 4341 failed at 5000 runs (review
// N8), a gap of the model, not a fault: a namespace set by id on a context
// that then ran under a held name stays the context's at the release (it is
// session state of its own, kept by the per-file release), where the old
// build shows the held entry's none. The model now takes the id's own value
// over where the held entry had none (lacked). 4341 reached it only through
// a half-written file handing the name on, which N1 removed.
var modelRegressionSeedsR1 = []uint64{2882, 3443, 4341}

// Sequences of the third generator (missing and empty flaps, resets) that
// failed; 30 found the same gap of the model as N8, through a reset. The
// others failed at 10000 runs, a gap of the model's reset step: the first
// of its two writes can put the held state in effect for the context at
// once (N3), so the second removes the held forward, not the context's.
var modelRegressionSeedsN = []uint64{30, 1994, 4550, 4801, 6517, 7221, 8346, 8647, 9224, 9858}

// modelSeen counts what the sequences reached, so that a run that never
// holds, releases, re-homes or crashes fails instead of passing vacuously.
var modelSeen = map[string]int{}

var (
	modelSlots  = []string{"f0", "f1", "f2", "f3"}
	modelNames  = []string{"n0", "n1", "n2"}
	modelFields = []string{"ro", "prom", "fwd", "ns"}
)

// mEntry is what is kept under one key, by field: ro (bool), prom
// (string), fwd (bool), ns (string).
type mEntry map[string]any

func (e mEntry) String() string {
	var parts []string
	for _, f := range modelFields {
		if v, ok := e[f]; ok {
			parts = append(parts, fmt.Sprintf("%s:%v", f, v))
		}
	}
	return "{" + strings.Join(parts, " ") + "}"
}

func cloneEntries(m map[string]mEntry) map[string]mEntry {
	out := map[string]mEntry{}
	for k, e := range m {
		out[k] = maps.Clone(e)
	}
	return out
}

func set(m map[string]mEntry, key, field string, v any) {
	if m[key] == nil {
		m[key] = mEntry{}
	}
	m[key][field] = v
}

func del(m map[string]mEntry, key, field string) {
	delete(m[key], field)
	if len(m[key]) == 0 {
		delete(m, key)
	}
}

func configField(f string) bool { return f != "ns" }

// mFile is a kubeconfig file: absent, empty, broken, or the names it
// defines, with servers from the content's origin (a moved file keeps its
// origin, so its contexts match their old selves for re-homing).
type mFile struct {
	present, empty, broken bool
	names                  []string
	origin                 int
}

func (f mFile) String() string {
	switch {
	case !f.present:
		return "absent"
	case f.empty:
		return "empty"
	case f.broken:
		return "broken"
	}
	return fmt.Sprintf("o%d%v", f.origin, f.names)
}

// mKnown is the id memory's entry for a context (cluster.KnownContext).
type mKnown struct {
	id, slot, name, server string
	retired, emptied       bool
}

type model struct {
	t      *testing.T
	rng    *rand.Rand
	dir    string
	canon  string
	files  map[string]mFile
	env    []string // $KUBECONFIG, "anchor" included
	listed []string // kubeconfigPaths
	origin int

	// The design's reference.
	byKey     map[string]mEntry
	legacy    map[string]mEntry
	legacyS   map[string]bool
	held      map[string]bool
	startup   string
	known     []mKnown
	ids       map[[2]string]string // loaded contexts
	wasFailed map[string]bool
	curFailed map[string]bool // the failed sources of the last load

	// The old build.
	old        map[string]mEntry
	oldStartup string
	div        map[string]map[string]string
	divStartup string
	visible    map[string]string // the context each name meant at the last check
	visibleID  map[string]string // and its id
	visibleKey map[string]string // and the key it read its state under
	ctxSeen    map[string]mEntry // each context's state at the last check it was loaded in, by key
	released   map[string]bool   // holds that ended since the last check
	ownKept    map[string]bool   // of those, the ones whose context kept state of its own or did not run under the held entry
	lacked     map[string]mEntry // of the others, what the context had of its own where the held entry had nothing
	attached   map[string]mEntry // legacy state attached since the last check
	placed     map[string]string // the context each held name's state is in effect for

	// The promise, checked directly: the contexts connected, what each
	// context showed by id at the last check, and whether it had state of
	// its own then.
	connected map[string]bool
	lastEff   map[string]mEntry
	lastOwn   map[string]bool
	stepKind  string
	notices   []string // the contexts of the app:notice events since the step began

	// gen is the generator: 1 is the one the regression seeds before R1
	// were found with; 2 adds the steps of R1 (rng2): connecting contexts,
	// and the first file of a held name failing or dropping the name and
	// coming back, in any order; 3 (every random sequence since the third
	// review) also lets that file go missing or empty.
	gen     int
	rng2    *rand.Rand
	flapped map[string]mFile

	app *AppService
	svc *ClusterService
	cfg *ConfigService
	met *MetricsService
	pf  *portforward.Manager
	log []string
}

func (m *model) path(slot string) string {
	if slot == "anchor" {
		return filepath.Join(m.dir, "anchor.yaml")
	}
	return filepath.Join(m.dir, slot+".yaml")
}

func (m *model) server(origin int, name string) string {
	return fmt.Sprintf("https://o%d-%s.invalid:6443", origin, name)
}

func (m *model) writeSlot(slot string) {
	p := m.path(slot)
	f := m.files[slot]
	switch {
	case !f.present:
		_ = os.Remove(p)
	case f.empty:
		testza.AssertNoError(m.t, os.WriteFile(p, nil, 0o600))
	case f.broken:
		testza.AssertNoError(m.t, os.WriteFile(p, []byte("apiVersion: v1\nclusters: [::: oops\n"), 0o600))
	default:
		var b strings.Builder
		b.WriteString("apiVersion: v1\nkind: Config\nusers:\n- name: u\n  user: {token: tok}\n")
		if len(f.names) > 0 {
			b.WriteString("clusters:\n")
			for _, n := range f.names {
				fmt.Fprintf(&b, "- name: %s\n  cluster: {server: %q}\n", n, m.server(f.origin, n))
			}
			b.WriteString("contexts:\n")
			for _, n := range f.names {
				fmt.Fprintf(&b, "- name: %s\n  context: {cluster: %s, user: u}\n", n, n)
			}
		}
		testza.AssertNoError(m.t, os.WriteFile(p, []byte(b.String()), 0o600))
	}
}

func (m *model) setKubeconfigEnv() {
	var paths []string
	for _, s := range m.env {
		paths = append(paths, m.path(s))
	}
	m.t.Setenv("KUBECONFIG", strings.Join(paths, string(os.PathListSeparator)))
}

func (m *model) listedPaths() []string {
	out := make([]string, len(m.listed))
	for i, s := range m.listed {
		out[i] = m.path(s)
	}
	return out
}

// order is the load order: $KUBECONFIG's entries, then the added paths.
func (m *model) order() []string { return slices.Concat(m.env, m.listed) }

func (m *model) loaded(slot string) bool {
	if slot == "anchor" {
		return true
	}
	f := m.files[slot]
	return f.present && !f.broken
}

func (m *model) names(slot string) []string {
	if slot == "anchor" || !m.loaded(slot) {
		return nil
	}
	return m.files[slot].names
}

// firstDefiner is the slot whose context a name means: the first in load
// order that loads and defines it.
func (m *model) firstDefiner(n string) string {
	for _, s := range m.order() {
		if slices.Contains(m.names(s), n) {
			return s
		}
	}
	return ""
}

func (m *model) definers(n string) int {
	c := 0
	for _, s := range m.order() {
		if slices.Contains(m.names(s), n) {
			c++
		}
	}
	return c
}

// failed is the model's own rule: a listed file that is missing or broken,
// or empty while contexts of it are remembered or right after the previous
// load of this process found it missing or broken.
func (m *model) failed() map[string]bool {
	out := map[string]bool{}
	for _, s := range m.order() {
		if s == "anchor" {
			continue
		}
		f := m.files[s]
		switch {
		case !f.present || f.broken:
			out[s] = true
		case f.empty:
			if m.wasFailed[s] || slices.ContainsFunc(m.known, func(k mKnown) bool { return k.slot == s && !k.retired }) {
				out[s] = true
			}
		}
	}
	return out
}

func (m *model) blockers(n string) []string {
	failed := m.curFailed
	fd := m.firstDefiner(n)
	var out []string
	for _, s := range m.order() {
		if s == fd {
			break
		}
		if failed[s] {
			out = append(out, s)
		}
	}
	return out
}

func (m *model) derive(slot, name string, n int) string {
	sum := sha256.Sum256([]byte(filepath.Join(m.canon, slot+".yaml") + "\x00" + name))
	return "k" + hex.EncodeToString(sum[:])[:n]
}

// hasState is the id memory's hasState (configMemory.StoredIDs): state
// stored under the id, or the id remembered for a name that is held.
func (m *model) hasState(id string) bool {
	if len(m.byKey[id]) > 0 || m.startup == id {
		return true
	}
	return slices.ContainsFunc(m.known, func(k mKnown) bool { return k.id == id && m.held[k.name] })
}

// pin is the reference of Manager.Pin: the context of held name n in the
// first listed file known to define it, a file that loads by its names, a
// failed one by the id memory. loaded says whether that context is loaded.
func (m *model) pin(n string) (id string, loaded bool) {
	for _, s := range m.order() {
		if m.curFailed[s] {
			for _, k := range m.known {
				if k.slot == s && k.name == n && !k.retired {
					return k.id, false
				}
			}
			continue
		}
		if slices.Contains(m.names(s), n) {
			return m.id(s, n), true
		}
	}
	return "", false
}

// cfgOwn and sessOwn: state of the context's own under its id, in
// config.json and in session.json (AppService.ownState).
func (m *model) cfgOwn(id string) bool {
	for _, f := range modelFields {
		if _, ok := m.byKey[id][f]; ok && configField(f) {
			return true
		}
	}
	return m.startup == id
}

func (m *model) sessOwn(id string) bool {
	_, ok := m.byKey[id]["ns"]
	return ok
}

// assign is the model of the id memory at a load (assignContextIDs): what
// keeps its id, what re-homes, what is derived, lengthened, kept, retired
// or forgotten.
func (m *model) assign() {
	type ctx struct{ slot, name, server string }
	var in []ctx
	for _, s := range m.order() {
		if s == "anchor" {
			continue
		}
		for _, n := range slices.Sorted(slices.Values(m.names(s))) {
			in = append(in, ctx{s, n, m.server(m.files[s].origin, n)})
		}
	}
	loaded, broken := map[string]bool{}, map[string]bool{}
	for _, s := range m.order() {
		if s == "anchor" {
			continue
		}
		if m.loaded(s) {
			loaded[s] = true
		} else if m.files[s].present {
			broken[s] = true
		}
	}
	remembered := map[[2]string]string{}
	for _, k := range m.known {
		if _, dup := remembered[[2]string{k.slot, k.name}]; !dup {
			remembered[[2]string{k.slot, k.name}] = k.id
		}
	}
	ids := make([]string, len(in))
	taken, claimed := map[string]bool{}, map[[2]string]bool{}
	for i, c := range in {
		if id, ok := remembered[[2]string{c.slot, c.name}]; ok && !taken[id] {
			ids[i], taken[id], claimed[[2]string{c.slot, c.name}] = id, true, true
		}
	}
	held := maps.Clone(broken)
	live, anyClaimed := map[string]bool{}, map[string]bool{}
	for _, k := range m.known {
		if loaded[k.slot] {
			live[k.slot] = live[k.slot] || !k.retired
			anyClaimed[k.slot] = anyClaimed[k.slot] || claimed[[2]string{k.slot, k.name}]
		}
	}
	for s := range live {
		if live[s] && !anyClaimed[s] {
			held[s] = true
		}
	}
	var orphans, kept []mKnown
	for _, k := range m.known {
		switch {
		case claimed[[2]string{k.slot, k.name}] || taken[k.id]:
		case held[k.slot]:
			if loaded[k.slot] {
				k.emptied = true
			}
			kept, taken[k.id] = append(kept, k), true
		case k.retired || k.emptied || loaded[k.slot]:
			if m.hasState(k.id) {
				k.retired = true
				kept, taken[k.id] = append(kept, k), true
			}
		default:
			orphans, taken[k.id] = append(orphans, k), true
		}
	}
	cands, matched := make([][]int, len(orphans)), map[int]int{}
	for o, k := range orphans {
		for i, c := range in {
			if ids[i] == "" && c.name == k.name && c.server == k.server {
				cands[o] = append(cands[o], i)
				matched[i]++
			}
		}
	}
	var unclaimed []mKnown
	for o, k := range orphans {
		if len(cands[o]) == 1 && matched[cands[o][0]] == 1 {
			ids[cands[o][0]] = k.id
			modelSeen["re-homed"]++
			continue
		}
		if !m.hasState(k.id) && k.id == m.derive(k.slot, k.name, 10) {
			delete(taken, k.id)
			continue
		}
		unclaimed = append(unclaimed, k)
	}
	for i, c := range in {
		if ids[i] != "" {
			continue
		}
		id := m.derive(c.slot, c.name, 10)
		for n := 16; taken[id] && n <= 70; n += 6 {
			id = m.derive(c.slot, c.name, min(n, 64))
		}
		ids[i], taken[id] = id, true
	}
	m.known = nil
	m.ids = map[[2]string]string{}
	for i, c := range in {
		m.known = append(m.known, mKnown{id: ids[i], slot: c.slot, name: c.name, server: c.server})
		m.ids[[2]string{c.slot, c.name}] = ids[i]
	}
	m.known = append(m.known, kept...)
	m.known = append(m.known, unclaimed...)
}

// load is the model of one kubeconfig load in step with the real one: ids,
// then the failed sources (whose empty-file rule needs this load's memory
// and the previous load's failures).
func (m *model) load() {
	m.assign()
	failed := m.failed()
	m.curFailed = failed
	real := map[string]bool{}
	for _, fs := range m.app.clusterMgr.Blockers("no-such-context") {
		real[strings.TrimSuffix(filepath.Base(fs.Path), ".yaml")] = true
	}
	if fmt.Sprint(slices.Sorted(maps.Keys(real))) != fmt.Sprint(slices.Sorted(maps.Keys(failed))) {
		m.t.Fatalf("%s\nfailed sources: real %v model %v", m.trace(), slices.Sorted(maps.Keys(real)), slices.Sorted(maps.Keys(failed)))
	}
	m.wasFailed = map[string]bool{}
	for _, s := range m.order() {
		if s != "anchor" && (!m.files[s].present || m.files[s].broken) {
			m.wasFailed[s] = true
		}
	}
	m.checkIDs()
}

func (m *model) id(slot, name string) string {
	id, ok := m.ids[[2]string{slot, name}]
	if !ok {
		m.t.Fatalf("%s: %s/%s is not loaded", m.trace(), slot, name)
	}
	return id
}

func (m *model) checkIDs() {
	seen := map[string]bool{}
	got := map[[2]string]string{}
	for _, kc := range m.app.clusterMgr.ListContexts() {
		slot := strings.TrimSuffix(filepath.Base(kc.SourcePath), ".yaml")
		if slot == "anchor" {
			continue
		}
		if seen[string(kc.ID)] {
			m.t.Fatalf("%s: two contexts have id %s", m.trace(), kc.ID)
		}
		seen[string(kc.ID)] = true
		got[[2]string{slot, kc.Name}] = string(kc.ID)
	}
	if fmt.Sprint(got) != fmt.Sprint(m.ids) {
		m.t.Fatalf("%s\nids: real %v model %v", m.trace(), got, m.ids)
	}
}

func (m *model) trace() string { return strings.Join(m.log, " | ") }

// isStateKey is what the services take for a context id: a loaded or
// remembered context's, or any key of an id's form.
func (m *model) isStateKey(k string) bool {
	return cluster.LooksLikeID(k) || slices.ContainsFunc(m.known, func(e mKnown) bool { return e.id == k })
}

// start is a start of the real services over the files, in step with the
// model: the first load, then the migration of files from before ids
// (when stored is not nil), then what follows every load.
func (m *model) start(stored map[string]mEntry) {
	m.wasFailed = map[string]bool{}
	app, svc := startApp(m.t)
	m.app, m.svc = app, svc
	m.connected = map[string]bool{}
	app.emit = func(name string, data any) {
		if d, ok := data.(map[string]string); ok && name == "app:notice" {
			m.notices = append(m.notices, d["context"])
		}
	}
	m.cfg = NewConfigService(app.ctx, app.config)
	m.cfg.SetAppService(app)
	m.met = &MetricsService{appService: app, ctx: app.ctx}
	m.pf = portforward.NewManager(app.clusterMgr, app.config, func(string, any) {}, app.ctx)
	m.load()
	if stored != nil {
		m.migrate(stored)
	}
	m.settle()
}

func (m *model) reload() {
	m.app.clusterMgr.ReloadKubeconfigs(m.listedPaths())
	m.load()
	m.settle()
}

// migrate is the reference migration of files from before ids.
func (m *model) migrate(stored map[string]mEntry) {
	loadedID := map[string]bool{}
	for _, id := range m.ids {
		loadedID[id] = true
	}
	m.byKey = map[string]mEntry{}
	for _, field := range modelFields {
		for k, e := range stored {
			if v, ok := e[field]; ok && loadedID[k] {
				set(m.byKey, k, field, v)
			}
		}
		for _, k := range slices.Sorted(maps.Keys(stored)) {
			v, ok := stored[k][field]
			if !ok || loadedID[k] {
				continue
			}
			fd := m.firstDefiner(k)
			switch {
			case fd == "" && cluster.LooksLikeID(k):
				// An id no context has now (an older build dropped the
				// memory): it stays (review D1).
				set(m.byKey, k, field, v)
			case fd == "":
				set(m.legacy, k, field, v)
				m.mark(k, field, diffLegacy)
			case len(m.blockers(k)) > 0:
				m.held[k] = true
				set(m.byKey, k, field, v)
			default:
				id := m.id(fd, k)
				if _, taken := m.byKey[id][field]; taken {
					set(m.legacy, k, field, v)
					m.mark(k, field, diffDowngrade)
					continue
				}
				set(m.byKey, id, field, v)
			}
		}
	}
	if s := m.startup; s != "" && !loadedID[s] {
		switch fd := m.firstDefiner(s); {
		case fd == "" && cluster.LooksLikeID(s):
		case fd == "":
			m.legacyS[s] = true
			m.startup = ""
			m.divStartup = diffLegacy
		case len(m.blockers(s)) > 0:
			m.held[s] = true
		default:
			m.startup = m.id(fd, s)
		}
	}
	if len(m.held) > 0 {
		modelSeen["held at a migration"]++
	}
}

// settle is the reference of what follows every load: state under a key
// that is no id and no held name is held; held names nothing blocks move to
// their context, file by file where it has no state of its own there (else
// legacy state, read-only carried over), or become legacy state; held names
// are placed; legacy state attaches to the one unblocked context of its
// name, forwards disabled.
func (m *model) settle() {
	for _, k := range slices.Sorted(maps.Keys(m.byKey)) {
		if !m.held[k] && !m.isStateKey(k) {
			m.held[k] = true
			modelSeen["stray state held"]++
		}
	}
	cfgOwn, sessOwn := map[string]bool{}, map[string]bool{}
	for _, id := range m.ids {
		cfgOwn[id], sessOwn[id] = m.cfgOwn(id), m.sessOwn(id)
	}
	for _, n := range slices.Sorted(maps.Keys(m.held)) {
		if len(m.blockers(n)) > 0 {
			continue
		}
		delete(m.held, n)
		e := m.byKey[n]
		delete(m.byKey, n)
		modelSeen["hold ended"]++
		fd := m.firstDefiner(n)
		if fd == "" {
			for f, v := range e {
				set(m.legacy, n, f, v)
				m.mark(n, f, diffLegacy)
			}
			if m.startup == n {
				m.legacyS[n] = true
				m.startup = ""
				m.divStartup = diffLegacy
			}
			continue
		}
		// Each file on its own: a context with state of its own in a file
		// keeps it, the held entry's part goes to legacy state (read-only
		// carries over first); else the held entry moves in.
		id := m.id(fd, n)
		m.released[n] = true
		delete(m.ctxSeen, id)
		// The oracle followed the context's own state while the held
		// entry was in effect for no context: it takes over what the
		// release leaves there.
		m.ownKept[n] = m.placed[n] != id
		// What the id has of its own where the held entry has nothing (a
		// namespace set by id while another context ran under the name)
		// stays the id's: it shows once the hold ends (review N8).
		m.lacked[n] = mEntry{}
		for f, v := range m.byKey[id] {
			if _, has := e[f]; !has {
				m.lacked[n][f] = v
			}
		}
		kept := false
		for f, v := range e {
			own := sessOwn[id]
			if configField(f) {
				own = cfgOwn[id]
			}
			if !own {
				set(m.byKey, id, f, v)
				continue
			}
			kept = true
			if f == "ro" && v == true && m.byKey[id]["ro"] != true {
				set(m.byKey, id, "ro", true)
				modelSeen["read-only carried at a release"]++
			}
			set(m.legacy, n, f, v)
		}
		if m.startup == n {
			if cfgOwn[id] {
				m.legacyS[n] = true
				m.startup = ""
				kept = true
				m.divStartup = diffOwn
			} else {
				m.startup = id
			}
		}
		if kept {
			m.ownKept[n] = true
			modelSeen["own state kept at a release"]++
		}
	}
	m.place()
	for _, n := range slices.Sorted(maps.Keys(m.legacy)) {
		fd := m.firstDefiner(n)
		if fd == "" || m.definers(n) != 1 || len(m.blockers(n)) > 0 {
			continue
		}
		id := m.id(fd, n)
		for _, f := range modelFields {
			v, ok := m.legacy[n][f]
			if !ok {
				continue
			}
			if _, taken := m.byKey[id][f]; taken {
				continue
			}
			if f == "fwd" {
				v = false
			}
			set(m.byKey, id, f, v)
			del(m.legacy, n, f)
			delete(m.ctxSeen, id)
			modelSeen["legacy state attached"]++
			// The name's one context shows what attached (a forward
			// disabled): asserted from here on, instead of the old build's.
			if !m.held[n] {
				set(m.old, n, f, v)
				m.unmark(n, f)
				set(m.attached, n, f, v)
			}
		}
	}
	for _, n := range slices.Sorted(maps.Keys(m.legacyS)) {
		if fd := m.firstDefiner(n); fd != "" && m.definers(n) == 1 && len(m.blockers(n)) == 0 {
			delete(m.legacyS, n)
		}
	}
}

// stateKey is where state for the loaded context (slot, name) is: the held
// name while its state is in effect for that context (place), else its id.
func (m *model) stateKey(slot, n string) string {
	if id := m.id(slot, n); m.held[n] && m.placed[n] == id {
		return n
	}
	return m.id(slot, n)
}

// place is the reference of AppService.placeHeld: a held name's state is in
// effect for the context it is pinned to (pin), while that context is
// loaded (review N1) and has no settings of its own in config.json (review
// R1).
func (m *model) place() {
	m.placed = map[string]string{}
	for n := range m.held {
		id, loaded := m.pin(n)
		if fd := m.firstDefiner(n); fd != "" && (!loaded || id != m.id(fd, n)) {
			modelSeen["held name pinned past its first loaded context"]++
		}
		if !loaded {
			continue
		}
		if !m.cfgOwn(id) {
			m.placed[n] = id
		} else {
			modelSeen["held state shadowed by own state"]++
		}
	}
}

// heldGuards reports whether a held name pinned to the loaded context id
// has its read-only flag set (review N2).
func (m *model) heldGuards(id string) bool {
	for n := range m.held {
		if pin, loaded := m.pin(n); loaded && pin == id && m.byKey[n]["ro"] == true {
			return true
		}
	}
	return false
}

// mark records a deliberate difference; the first reason stays.
func (m *model) mark(n, field, why string) {
	if m.div[n] == nil {
		m.div[n] = map[string]string{}
	}
	if _, ok := m.div[n][field]; !ok {
		m.div[n][field] = why
	}
}

func (m *model) unmark(n, field string) { delete(m.div[n], field) }

// clientKey is the id of name n's visible context, the first listed context
// of that name (the one a name-keyed client meant), and the key the
// frontend reads that context's state under in GetConfig and GetSession
// (stateKey in frontend/src/lib/stores/cluster.svelte.ts): the name while
// heldContextNames lists it, else the id.
func (m *model) clientKey(snap *config.Snapshot, n string) (id, key string) {
	for _, kc := range m.svc.ListContexts() {
		if kc.Name != n {
			continue
		}
		if slices.Contains(snap.HeldContextNames, n) {
			return string(kc.ID), n
		}
		return string(kc.ID), string(kc.ID)
	}
	return "", ""
}

// clientName is the name the frontend shows for a stored context key: the
// name of the listed context with that id, else the key as it is (a held
// name, free text).
func (m *model) clientName(key string) string {
	for _, kc := range m.svc.ListContexts() {
		if string(kc.ID) == key {
			return kc.Name
		}
	}
	return key
}

// observe is what the frontend, picking name n's visible context from the
// list (the first of that name, the one a name-keyed client meant), and the
// backend's guards see for that context. The frontend reads the snapshots
// by clientKey and addresses the context by its id.
func (m *model) observe(n string) (view, effective mEntry) {
	view, effective = mEntry{}, mEntry{}
	snap, err := m.cfg.GetConfig()
	testza.AssertNoError(m.t, err)
	id, key := m.clientKey(snap, n)
	if p := snap.Clusters[key]; p != nil && p.ReadOnly != nil {
		view["ro"] = *p.ReadOnly
	}
	if mc := snap.Metrics[key]; mc != nil && mc.PrometheusURL != "" {
		view["prom"] = mc.PrometheusURL
	}
	if f := snap.PortForwards[key]; len(f) > 0 {
		view["fwd"] = f[0].Enabled
	}
	sess, err := m.app.GetSession()
	testza.AssertNoError(m.t, err)
	if ns, ok := sess.ActiveNamespaces[key]; ok {
		view["ns"] = ns
	}
	resolved := m.cfg.GetResolvedPrefs(id)
	if resolved.ReadOnly {
		effective["ro"] = true
	} else if _, ok := view["ro"]; ok {
		effective["ro"] = false
	}
	if resolved.Metrics != nil && resolved.Metrics.PrometheusURL != "" {
		effective["prom"] = resolved.Metrics.PrometheusURL
	}
	if saved := m.pf.ListSavedForwards(id); len(saved) > 0 {
		effective["fwd"] = saved[0].Enabled
	}
	if ns := m.svc.GetActiveNamespace(id); ns != "" {
		effective["ns"] = ns
	}
	return view, effective
}

// check compares the real services with the design's reference and, through
// what the frontend observes, with the old build.
func (m *model) check() {
	m.t.Helper()
	if os.Getenv("MODEL_DEBUG") != "" {
		m.t.Logf("after %q: byKey %v held %v placed %v legacy %v old %v", m.log[len(m.log)-1], m.byKey, m.held, m.placed, m.legacy, m.old)
	}

	prevSeen := m.ctxSeen
	m.ctxSeen = map[string]mEntry{}
	for k, e := range prevSeen {
		m.ctxSeen[k] = e
	}
	m.checkStored()

	failed := m.curFailed
	for _, n := range modelNames {
		fd := m.firstDefiner(n)
		prev, ok := m.visible[n]
		prevKey := m.visibleKey[n]
		curKey := ""
		if fd != "" {
			curKey = m.stateKey(fd, n)
		}
		// The held entry follows the name, as the old build's state did;
		// any other change of the key the name's context reads is a
		// context's own state showing (decision 1, R1).
		changed := ok && (prev != fd || prevKey != curKey) && !(prevKey == n && curKey == n)
		if changed && m.oldStartup == n {
			m.divStartup = diffIdentity
		}
		prevID := m.visibleID[n]
		m.visible[n], m.visibleID[n], m.visibleKey[n] = fd, "", curKey
		if changed && prev != "" && prev != fd && !m.released[n] {
			// The previous context keeps its own state.
			if id, loaded := m.ids[[2]string{prev, n}]; loaded && id == prevID {
				if before, seen := prevSeen[id]; seen && before.String() != m.ctxSeen[id].String() {
					m.t.Fatalf("%s\n%s/%s, no longer what %s means, had %s and now shows %s", m.trace(), prev, n, n, before, m.ctxSeen[id])
				}
				modelSeen["previous context kept its state"]++
			}
		}
		if fd == "" {
			continue
		}
		m.visibleID[n] = m.id(fd, n)
		view, effective := m.observe(n)
		// The guard of a context a held name is pinned to is its own
		// setting or the held entry's, whichever protects (review N2): the
		// frontend reads it from GetResolvedPrefs, beside the entry.
		shown := maps.Clone(view)
		if m.heldGuards(m.visibleID[n]) {
			shown["ro"] = true
		}
		if shown.String() != effective.String() {
			m.t.Fatalf("%s\n%s: the settings page shows %s, the backend acts on %s", m.trace(), n, view, effective)
		}
		// Asserted just above; the old build's state is compared without
		// the pinned held flag, which it applied only where it placed it.
		effective = maps.Clone(effective)
		if v, ok := view["ro"]; ok {
			effective["ro"] = v
		} else {
			delete(effective, "ro")
		}
		if m.released[n] && m.ownKept[n] && !m.held[n] {
			// The context kept state of its own at the end of the hold, or
			// had not run under the held entry: it shows what the release
			// left, as stored (checkStored), from here on.
			m.old[n] = maps.Clone(effective)
			delete(m.div, n)
		} else if m.released[n] && !m.held[n] {
			// It ran under the held entry, which moved in; where that had
			// nothing, the id's own value shows.
			for _, f := range slices.Sorted(maps.Keys(m.lacked[n])) {
				v := m.lacked[n][f]
				if fmt.Sprint(effective[f]) != fmt.Sprint(v) {
					m.t.Fatalf("%s\n%s.%s: the released context shows %v, its own value was %v", m.trace(), n, f, effective[f], v)
				}
				set(m.old, n, f, v)
				m.unmark(n, f)
				modelSeen["own value shown where the held entry had none"]++
			}
		}
		if changed && !m.released[n] {
			// The name's new context shows its own state, as it had it.
			before, seen := prevSeen[curKey]
			for _, f := range modelFields {
				if _, marked := m.div[n][f]; marked {
					continue
				}
				if _, attached := m.attached[n][f]; attached {
					continue
				}
				if seen {
					if fmt.Sprint(before[f]) != fmt.Sprint(effective[f]) {
						m.t.Fatalf("%s\n%s.%s: %s/%s, which %s now means, had %v under %s and shows %v", m.trace(), n, f, fd, n, n, before[f], curKey, effective[f])
					}
					modelSeen["state followed its context"]++
				} else {
					modelSeen["a new context's own state"]++
				}
				if v, has := effective[f]; has {
					set(m.old, n, f, v)
				} else {
					del(m.old, n, f)
				}
			}
		}
		for _, f := range modelFields {
			if why, ok := m.div[n][f]; ok {
				modelSeen["divergence: "+why]++
				continue
			}
			modelSeen["compared with the old build"]++
			want, got := m.old[n][f], effective[f]
			if fmt.Sprint(want) != fmt.Sprint(got) {
				m.t.Fatalf("%s\n%s.%s: the old build shows %v, this one %v, and no deliberate difference applies", m.trace(), n, f, want, got)
			}
		}
		if m.held[n] {
			for _, s := range m.blockers(n) {
				if !strings.Contains(noteFor(m.svc, m.path(s)), n) {
					m.t.Fatalf("%s\nthe issues report does not say that %s holds %s back", m.trace(), s, n)
				}
			}
		}
	}
	// Held state acts only on the context its name is pinned to (review
	// N1): no other context reads it, and a held name addresses no other.
	for k, id := range m.ids {
		pin, loaded := m.pin(k[1])
		if key := m.app.clusterMgr.StateKey(id); key != id {
			if !m.held[k[1]] || !loaded || pin != id {
				m.t.Fatalf("%s\n%s/%s reads the state held under %q, pinned to %v (loaded: %v)", m.trace(), k[0], k[1], key, pin, loaded)
			}
			modelSeen["promise: held state only on its pinned context"]++
		}
	}
	for n := range m.held {
		if id, ok := m.app.clusterMgr.ContextOfStateKey(n); ok {
			if pin, loaded := m.pin(n); !loaded || string(id) != pin {
				m.t.Fatalf("%s\nheld %s addresses %s, pinned to %v (loaded: %v)", m.trace(), n, id, pin, loaded)
			}
		}
	}

	for s := range failed {
		blocks := false
		for n := range m.held {
			blocks = blocks || slices.Contains(m.blockers(n), s)
		}
		for _, n := range slices.Concat(slices.Collect(maps.Keys(m.legacy)), slices.Collect(maps.Keys(m.legacyS))) {
			blocks = blocks || (m.definers(n) == 1 && slices.Contains(m.blockers(n), s))
		}
		if note := noteFor(m.svc, m.path(s)); blocks != strings.Contains(note, "To end this") {
			m.t.Fatalf("%s\nissue note for %s: %q, holds something back: %v", m.trace(), s, note, blocks)
		}
	}

	clear(m.released)
	clear(m.ownKept)
	clear(m.lacked)
	clear(m.attached)
	snap, err := m.cfg.GetConfig()
	testza.AssertNoError(m.t, err)
	if m.divStartup == "" {
		if want, got := m.oldStartup, m.clientName(snap.StartupCluster); got != want {
			m.t.Fatalf("%s\nstartup cluster: the old build shows %q, this one %q", m.trace(), want, got)
		}
	}
}

// checkStored compares the stored state exactly with the design's
// reference: no key outside ids, held names and legacy state.
func (m *model) checkStored() {
	m.t.Helper()
	real, realLegacy, realLegacyS := map[string]mEntry{}, map[string]mEntry{}, map[string]bool{}
	var startup string
	var held []string
	m.app.config.Read(func(c *config.Config) {
		for k, p := range c.Clusters {
			if p != nil && p.ReadOnly != nil {
				set(real, k, "ro", *p.ReadOnly)
			}
		}
		for k, mc := range c.Metrics {
			if mc != nil && mc.PrometheusURL != "" {
				set(real, k, "prom", mc.PrometheusURL)
			}
		}
		for k, f := range c.PortForwards {
			if len(f) > 0 {
				set(real, k, "fwd", f[0].Enabled)
			}
		}
		for n, l := range c.LegacyContexts {
			if l == nil {
				continue
			}
			if len(l.Cluster) > 0 {
				var p config.ClusterPrefs
				testza.AssertNoError(m.t, json.Unmarshal(l.Cluster, &p))
				if p.ReadOnly != nil {
					set(realLegacy, n, "ro", *p.ReadOnly)
				}
			}
			if len(l.Metrics) > 0 {
				var mc config.MetricsConfig
				testza.AssertNoError(m.t, json.Unmarshal(l.Metrics, &mc))
				set(realLegacy, n, "prom", mc.PrometheusURL)
			}
			if len(l.PortForwards) > 0 {
				var f []config.SavedPortForward
				testza.AssertNoError(m.t, json.Unmarshal(l.PortForwards, &f))
				set(realLegacy, n, "fwd", f[0].Enabled)
			}
			if l.StartupCluster {
				realLegacyS[n] = true
			}
		}
		startup = c.StartupCluster
		held = slices.Sorted(slices.Values(c.HeldContextNames))
	})
	m.app.session.Read(func(s *session.Session) {
		for k, ns := range s.ActiveNamespaces {
			set(real, k, "ns", ns)
		}
		for n, l := range s.LegacyContexts {
			if l != nil && len(l.ActiveNamespace) > 0 {
				var ns string
				testza.AssertNoError(m.t, json.Unmarshal(l.ActiveNamespace, &ns))
				set(realLegacy, n, "ns", ns)
			}
		}
	})
	show := func(e map[string]mEntry) string {
		var parts []string
		for _, k := range slices.Sorted(maps.Keys(e)) {
			parts = append(parts, k+"="+e[k].String())
		}
		return strings.Join(parts, " ")
	}
	for k := range real {
		if !m.isStateKey(k) && !slices.Contains(held, k) {
			m.t.Fatalf("%s\nstate stored under %q, neither a context id nor a held name", m.trace(), k)
		}
	}
	if show(real) != show(m.byKey) {
		m.t.Fatalf("%s\nstored state:\n  real  %s\n  model %s", m.trace(), show(real), show(m.byKey))
	}
	if show(realLegacy) != show(m.legacy) {
		m.t.Fatalf("%s\nlegacy state:\n  real  %s\n  model %s", m.trace(), show(realLegacy), show(m.legacy))
	}
	if fmt.Sprint(slices.Sorted(maps.Keys(realLegacyS))) != fmt.Sprint(slices.Sorted(maps.Keys(m.legacyS))) {
		m.t.Fatalf("%s\nlegacy startup: real %v model %v", m.trace(), realLegacyS, m.legacyS)
	}
	if fmt.Sprint(held) != fmt.Sprint(slices.Sorted(maps.Keys(m.held))) {
		m.t.Fatalf("%s\nheld: real %v model %v", m.trace(), held, slices.Sorted(maps.Keys(m.held)))
	}
	if startup != m.startup {
		m.t.Fatalf("%s\nstartup cluster: real %q model %q", m.trace(), startup, m.startup)
	}
	m.lastEff, m.lastOwn = map[string]mEntry{}, map[string]bool{}
	for k, e := range m.ids {
		key := m.stateKey(k[0], k[1])
		got := mEntry{}
		resolved := m.app.config.ResolveForCluster(m.app.stateKey(e))
		if resolved.ReadOnly {
			got["ro"] = true
		} else if _, ok := m.byKey[key]["ro"]; ok {
			got["ro"] = false
		}
		if resolved.Metrics != nil && resolved.Metrics.PrometheusURL != "" {
			got["prom"] = resolved.Metrics.PrometheusURL
		}
		if saved := m.pf.ListSavedForwards(e); len(saved) > 0 {
			got["fwd"] = saved[0].Enabled
		}
		if ns := m.svc.GetActiveNamespace(e); ns != "" {
			got["ns"] = ns
		}
		if got.String() != mEntry(m.byKey[key]).String() {
			m.t.Fatalf("%s\n%s/%s by id: the backend acts on %s, stored %s", m.trace(), k[0], k[1], got, m.byKey[key])
		}
		// The guard, by construction: the setting under the context's state
		// key, or, while a held name is pinned to it, the held entry's too.
		wantRO := m.byKey[key]["ro"] == true || m.heldGuards(e)
		if m.app.ReadOnly(e) != wantRO {
			m.t.Fatalf("%s\n%s/%s: the guard says read-only %v, own or held says %v", m.trace(), k[0], k[1], m.app.ReadOnly(e), wantRO)
		}
		if wantRO && m.byKey[key]["ro"] != true {
			modelSeen["promise: a pinned held read-only flag guards"]++
		}
		m.lastEff[e], m.lastOwn[e] = got, m.cfgOwn(e)
		// A context's own state, by its id; while a held name's state is in
		// effect for it, it shows the held entry, observed under the name.
		if key == e {
			m.ctxSeen[e] = got
		} else {
			delete(m.ctxSeen, e)
			m.ctxSeen[key] = got
		}
	}
}

func (m *model) randFile() mFile {
	switch r := m.rng.IntN(10); {
	case r < 2:
		return mFile{}
	case r == 2:
		return mFile{present: true, empty: true}
	case r == 3:
		return mFile{present: true, broken: true}
	default:
		var names []string
		for _, n := range modelNames {
			if m.rng.IntN(2) == 0 {
				names = append(names, n)
			}
		}
		m.origin++
		return mFile{present: true, names: names, origin: m.origin}
	}
}

func (m *model) randValue(field string) any {
	switch field {
	case "ns":
		return fmt.Sprint("ns-", m.rng.IntN(4))
	case "prom":
		return fmt.Sprintf("http://p%d.invalid", m.rng.IntN(4))
	}
	return m.rng.IntN(2) == 0
}

// write performs a per-cluster write through the real services.
func (m *model) write(ref, field string, v any) {
	var err error
	switch field {
	case "ro":
		b := v.(bool)
		err = m.cfg.UpdateClusterSettings(ref, config.ClusterSettingsPatch{ReadOnly: config.Optional[bool]{Set: true, Value: &b}})
	case "prom":
		// Saved, then the sources are detected again, which needs a
		// connection: an error after the save.
		if err = m.met.SetPrometheusEndpoint(ref, v.(string)); err != nil {
			var unknown *UnknownContextError
			if errors.As(err, &unknown) {
				m.t.Fatalf("%s: %v", m.trace(), err)
			}
			err = nil
		}
	case "fwd":
		err = m.pf.SaveForward(ref, config.SavedPortForward{ID: "pf", Namespace: "db", Resource: "svc", TargetKind: "Service", TargetName: "pg", LocalPort: 5432, RemotePort: 5432, Enabled: v.(bool)})
	default:
		err = m.svc.SwitchNamespace(ref, v.(string))
	}
	testza.AssertNoError(m.t, err, m.trace())
}

func (m *model) logf(format string, args ...any) { m.log = append(m.log, fmt.Sprintf(format, args...)) }

// step runs one random operation; it returns false when the operation does
// not apply to the current state.
func (m *model) step(allowCrash bool) bool {
	m.stepKind = "reload"
	if m.gen >= 3 && m.rng2.IntN(100) < 5 {
		return m.stepReset()
	}
	if m.gen >= 2 && m.rng2.IntN(100) < 15 {
		return m.stepR1()
	}
	switch r := m.rng.IntN(100); {
	case r < 22:
		slot := modelSlots[m.rng.IntN(len(modelSlots))]
		m.files[slot] = m.randFile()
		m.writeSlot(slot)
		m.logf("file %s=%s", slot, m.files[slot])
		m.reload()
	case r < 28:
		var from, to []string
		for _, s := range m.order() {
			if s == "anchor" {
				continue
			}
			if len(m.names(s)) > 0 {
				from = append(from, s)
			}
			if !m.files[s].present {
				to = append(to, s)
			}
		}
		if len(from) == 0 || len(to) == 0 {
			return false
		}
		a, b := from[m.rng.IntN(len(from))], to[m.rng.IntN(len(to))]
		m.files[b], m.files[a] = m.files[a], mFile{}
		m.writeSlot(b)
		m.writeSlot(a)
		m.logf("move %s->%s", a, b)
		modelSeen["file moved"]++
		m.reload()
	case r < 33:
		m.rng.Shuffle(len(m.listed), func(i, j int) { m.listed[i], m.listed[j] = m.listed[j], m.listed[i] })
		m.rng.Shuffle(len(m.env), func(i, j int) { m.env[i], m.env[j] = m.env[j], m.env[i] })
		m.logf("order env %v listed %v", m.env, m.listed)
		m.setKubeconfigEnv()
		paths := m.listedPaths()
		testza.AssertNoError(m.t, m.app.config.Update(func(c *config.Config) { c.KubeconfigPaths = paths }))
		m.reload()
	case r < 38:
		if len(m.listed) == 0 {
			return false
		}
		s := m.listed[m.rng.IntN(len(m.listed))]
		m.logf("remove %s", s)
		m.removeInModel(s)
		_, err := m.svc.RemoveKubeconfigPath(m.path(s))
		testza.AssertNoError(m.t, err)
		m.load()
		m.settle()
	case r < 42:
		var unlisted []string
		for _, s := range modelSlots {
			if !slices.Contains(m.order(), s) && len(m.names(s)) > 0 {
				unlisted = append(unlisted, s)
			}
		}
		if len(unlisted) == 0 {
			return false
		}
		s := unlisted[m.rng.IntN(len(unlisted))]
		m.logf("add %s", s)
		m.listed = append(m.listed, s)
		_, err := m.svc.AddKubeconfigPath(m.path(s))
		testza.AssertNoError(m.t, err)
		m.load()
		m.settle()
	case r < 46:
		if !allowCrash {
			return false
		}
		m.logf("restart")
		testza.AssertNoError(m.t, m.app.session.Close())
		m.start(nil)
		m.stepKind = "restart"
	case r < 52:
		if !allowCrash {
			return false
		}
		m.crash()
		m.stepKind = "crash"
	case r < 57:
		if !allowCrash {
			return false
		}
		m.downgrade()
		m.stepKind = "downgrade"
	case r < 80:
		n := modelNames[m.rng.IntN(len(modelNames))]
		field := modelFields[m.rng.IntN(len(modelFields))]
		v := m.randValue(field)
		fd := m.firstDefiner(n)
		if fd == "" && !m.held[n] {
			return false
		}
		// What the old build wrote by name, the frontend writes for the
		// name's visible context, by its id; a held name no loaded file
		// defines has no context to pick, and is written as itself.
		ref := n
		if fd != "" {
			ref = m.id(fd, n)
		}
		m.logf("write %s.%s=%v for the name", n, field, v)
		m.stepKind = "write"
		if m.held[n] {
			modelSeen["write to a held name"]++
		}
		m.write(ref, field, v)
		key := n
		if fd != "" {
			key = m.stateKey(fd, n)
		}
		// A key written since it was last observed shows what was written.
		delete(m.ctxSeen, key)
		set(m.byKey, key, field, v)
		set(m.old, n, field, v)
		m.unmark(n, field)
	default:
		var ctxs [][2]string
		for _, s := range m.order() {
			for _, n := range m.names(s) {
				ctxs = append(ctxs, [2]string{s, n})
			}
		}
		if len(ctxs) == 0 {
			return false
		}
		c := ctxs[m.rng.IntN(len(ctxs))]
		visible := m.firstDefiner(c[1]) == c[0]
		m.stepKind = "write"
		if m.rng.IntN(4) == 0 {
			m.logf("startup %s/%s", c[0], c[1])
			testza.AssertNoError(m.t, m.cfg.SetStartupBehavior("specific", m.id(c[0], c[1])))
			m.startup = m.stateKey(c[0], c[1])
			if visible {
				m.oldStartup, m.divStartup = c[1], ""
			} else {
				m.divStartup = diffIdentity
			}
			return true
		}
		field := modelFields[m.rng.IntN(len(modelFields))]
		v := m.randValue(field)
		m.logf("write %s/%s.%s=%v by id", c[0], c[1], field, v)
		m.write(m.id(c[0], c[1]), field, v)
		set(m.byKey, m.stateKey(c[0], c[1]), field, v)
		if visible {
			set(m.old, c[1], field, v)
			m.unmark(c[1], field)
		}
	}
	return true
}

// stepR1 is one step of the second generator: a connection, or the first
// file of a held name that another file also defines failing to load or
// dropping the name (a tool rewriting it, caught half-written, or an edit),
// or such a file coming back. A held name then comes to mean a context
// that may have settings of its own, and back, in any order.
func (m *model) stepR1() bool {
	switch r := m.rng2.IntN(100); {
	case r < 35:
		var ids []string
		for _, id := range m.ids {
			if !m.connected[id] {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			return false
		}
		slices.Sort(ids)
		id := ids[m.rng2.IntN(len(ids))]
		m.logf("connect %s", id)
		m.stepKind = "connect"
		testza.AssertNoError(m.t, m.app.clusterMgr.Connect(context.Background(), id))
		m.connected[id] = true
		modelSeen["connected"]++
	case r < 70:
		var slots []string
		for _, n := range slices.Sorted(maps.Keys(m.held)) {
			if _, out := m.flapped[m.firstDefiner(n)]; !out && m.firstDefiner(n) != "" && m.definers(n) > 1 {
				fd := m.firstDefiner(n)
				slots = append(slots, fd+" "+n)
			}
		}
		if len(slots) == 0 {
			return false
		}
		pick := strings.Fields(slots[m.rng2.IntN(len(slots))])
		slot, n := pick[0], pick[1]
		m.flapped[slot] = m.files[slot]
		f := m.files[slot]
		// The third generator also lets the file go missing or empty.
		kinds := 2
		if m.gen >= 3 {
			kinds = 4
		}
		switch m.rng2.IntN(kinds) {
		case 0:
			f = mFile{present: true, broken: true}
		case 1:
			f.names = slices.DeleteFunc(slices.Clone(f.names), func(x string) bool { return x == n })
		case 2:
			f = mFile{}
		default:
			f = mFile{present: true, empty: true}
		}
		m.files[slot] = f
		m.writeSlot(slot)
		m.logf("flap %s=%s (held %s)", slot, f, n)
		modelSeen["held name came to mean another context"]++
		m.reload()
	default:
		if len(m.flapped) == 0 {
			return false
		}
		slots := slices.Sorted(maps.Keys(m.flapped))
		slot := slots[m.rng2.IntN(len(slots))]
		m.files[slot] = m.flapped[slot]
		delete(m.flapped, slot)
		m.writeSlot(slot)
		m.logf("back %s=%s", slot, m.files[slot])
		modelSeen["flapped file came back"]++
		m.reload()
	}
	return true
}

// stepReset is a step of the third generator: the user resets a context's
// cluster settings (DeleteClusterPrefs) and removes its saved forward,
// which delete them under its state key. A context a held name is pinned to may lose its last setting
// of its own and so come under the held state, at once (review N3).
func (m *model) stepReset() bool {
	var ctxs [][2]string
	for _, s := range m.order() {
		for _, n := range m.names(s) {
			ctxs = append(ctxs, [2]string{s, n})
		}
	}
	if len(ctxs) == 0 {
		return false
	}
	// Half of the time, a context a held name is pinned to but not in
	// effect for, when there is one.
	var pinned [][2]string
	for _, c := range ctxs {
		if id := m.id(c[0], c[1]); m.held[c[1]] && m.placed[c[1]] != id {
			if pin, loaded := m.pin(c[1]); loaded && pin == id {
				pinned = append(pinned, c)
			}
		}
	}
	if len(pinned) > 0 && m.rng2.IntN(2) == 0 {
		ctxs = pinned
	}
	c := ctxs[m.rng2.IntN(len(ctxs))]
	key := m.stateKey(c[0], c[1])
	m.logf("reset %s/%s", c[0], c[1])
	m.stepKind = "write"
	modelSeen["settings reset"]++
	placedBefore := fmt.Sprint(m.placed)
	defer func() {
		if fmt.Sprint(m.placed) != placedBefore {
			modelSeen["held state placed again by a write"]++
		}
	}()
	// Two writes: the first may put the held state in effect for the
	// context at once (N3), and the second then removes the held forward.
	for _, f := range []string{"ro", "fwd"} {
		if f == "ro" {
			testza.AssertNoError(m.t, m.cfg.DeleteClusterPrefs(m.id(c[0], c[1])))
		} else {
			testza.AssertNoError(m.t, m.pf.RemoveSavedForward(m.id(c[0], c[1]), "pf"))
		}
		delete(m.ctxSeen, key)
		del(m.byKey, key, f)
		if m.firstDefiner(c[1]) == c[0] {
			del(m.old, c[1], f)
			m.unmark(c[1], f)
		}
		m.place()
		key = m.stateKey(c[0], c[1])
	}
	return true
}

// promise is what a step starts from, for afterStep.
type promise struct {
	readOnly map[string]bool // connected contexts: read-only?
	eff      map[string]mEntry
	own      map[string]bool
}

func (m *model) beforeStep() promise {
	p := promise{readOnly: map[string]bool{}, eff: m.lastEff, own: m.lastOwn}
	for id := range m.connected {
		if _, err := m.app.clusterMgr.GetConnection(id); err == nil {
			p.readOnly[id] = m.app.ReadOnly(id)
		}
	}
	m.notices = nil
	return p
}

// afterStep asserts the promise directly, after a step that changed
// kubeconfig files or their list: no setting of a context is less
// protective than it was, and nothing is started on a context the user
// configured on its own. A connected context is never left writable when it
// was connected read-only (it is disconnected, with a notice naming it, and
// a notice names only such a context); a context with settings of its own
// keeps them (read-only may only turn on, a field it lacked may attach, a
// forward never attaches enabled).
func (m *model) afterStep(p promise) {
	if m.stepKind != "reload" {
		return
	}
	lowered := map[string]bool{}
	for id, ro := range p.readOnly {
		_, err := m.app.clusterMgr.GetConnection(id)
		now := m.app.ReadOnly(id)
		if ro && !now {
			lowered[id] = true
			if err == nil {
				m.t.Fatalf("%s\n%s stays connected, writable after a reload, though it was connected read-only", m.trace(), id)
			}
			modelSeen["promise: a lowered guard disconnected"]++
		} else if ro {
			modelSeen["promise: a connected read-only context kept its guard"]++
		}
	}
	for _, id := range m.notices {
		if !lowered[id] {
			m.t.Fatalf("%s\na notice disconnected %s, whose guard the reload did not lower", m.trace(), id)
		}
	}
	for id, was := range p.eff {
		now, loaded := m.lastEff[id]
		if !loaded || !p.own[id] {
			continue
		}
		modelSeen["promise: own settings across a reload"]++
		for _, f := range modelFields {
			before, had := was[f]
			after, has := now[f]
			switch {
			case f == "ro" && after == true:
			case had && fmt.Sprint(before) != fmt.Sprint(after):
				m.t.Fatalf("%s\n%s had its own %s=%v and shows %v after a reload", m.trace(), id, f, before, after)
			case !had && has && f == "fwd" && after == true:
				m.t.Fatalf("%s\nan enabled forward came to %s, which has settings of its own, in a reload", m.trace(), id)
			}
		}
	}
}

// removeInModel is path removal in the app, in both builds: the old one
// deletes the state of the names the file's contexts are visible under;
// this one the state of the file's contexts by id, and of a held name that
// means one of them.
func (m *model) removeInModel(s string) {
	for _, n := range m.names(s) {
		id := m.id(s, n)
		delete(m.byKey, id)
		delete(m.ctxSeen, id)
		if m.startup == id {
			m.startup = ""
		}
		if m.firstDefiner(n) == s {
			delete(m.old, n)
			delete(m.div, n)
			if m.oldStartup == n {
				m.oldStartup = ""
			}
			if m.held[n] {
				modelSeen["held state forgotten with its file"]++
				delete(m.held, n)
				delete(m.byKey, n)
				if m.startup == n {
					m.startup = ""
				}
			}
		}
	}
	for i := range m.known {
		if m.known[i].slot == s {
			m.known[i].retired = true
		}
	}
	m.listed = slices.DeleteFunc(m.listed, func(x string) bool { return x == s })
}

// forgetHeldSeen drops what was observed under held names: a step that
// loses or rewrites stored state by name leaves it unknown.
func (m *model) forgetHeldSeen() {
	for k := range m.ctxSeen {
		if !m.isStateKey(k) {
			delete(m.ctxSeen, k)
		}
	}
}

// snapshot is the model's state and both state files, for a crash.
type snapshot struct {
	files               map[string][]byte
	byKey, legacy, old  map[string]mEntry
	legacyS, held       map[string]bool
	startup, oldStartup string
	divStartup          string
	known               []mKnown
	listed              []string
	div                 map[string]map[string]string
}

func (m *model) snapshot() snapshot {
	s := snapshot{files: map[string][]byte{}, byKey: cloneEntries(m.byKey), legacy: cloneEntries(m.legacy), old: cloneEntries(m.old), legacyS: maps.Clone(m.legacyS), held: maps.Clone(m.held), startup: m.startup, oldStartup: m.oldStartup, divStartup: m.divStartup, known: slices.Clone(m.known), listed: slices.Clone(m.listed), div: map[string]map[string]string{}}
	for n, d := range m.div {
		s.div[n] = maps.Clone(d)
	}
	for _, p := range stateFiles() {
		if data, err := os.ReadFile(p); err == nil {
			s.files[p] = data
		}
	}
	return s
}

// crash runs one more step, then loses the last writes of one state file,
// as a crash between the two files' writes would, and starts again.
func (m *model) crash() {
	// Session saves are debounced; a clean restart first, so that the
	// files hold what the model holds when the step starts.
	testza.AssertNoError(m.t, m.app.session.Close())
	m.start(nil)
	before := m.snapshot()
	for !m.step(false) {
	}
	testza.AssertNoError(m.t, m.app.session.Close())
	lose := stateFiles()[m.rng.IntN(2)]
	isConfig := strings.HasSuffix(lose, "config.json")
	m.logf("crash: %s loses that step", filepath.Base(lose))
	m.forgetHeldSeen()
	modelSeen["crash"]++
	if data, ok := before.files[lose]; ok {
		testza.AssertNoError(m.t, os.WriteFile(lose, data, 0o600))
	} else {
		_ = os.Remove(lose)
	}
	// Each file's part of both builds' state goes back.
	keep := func(f string) bool { return configField(f) != isConfig }
	revert := func(now, then map[string]mEntry) {
		for k, e := range now {
			for f := range e {
				if !keep(f) {
					del(now, k, f)
				}
			}
		}
		for k, e := range then {
			for f, v := range e {
				if !keep(f) {
					set(now, k, f, v)
				}
			}
		}
	}
	revert(m.byKey, before.byKey)
	revert(m.legacy, before.legacy)
	revert(m.old, before.old)
	for _, n := range modelNames {
		for _, f := range modelFields {
			if keep(f) {
				continue
			}
			if why, ok := before.div[n][f]; ok {
				m.mark(n, f, why)
			} else {
				m.unmark(n, f)
			}
		}
	}
	if isConfig {
		m.legacyS, m.held, m.startup, m.known, m.listed = before.legacyS, before.held, before.startup, before.known, before.listed
		m.oldStartup, m.divStartup = before.oldStartup, before.divStartup
	}
	m.start(nil)
	if isConfig {
		for n := range m.held {
			_, had := before.byKey[n]["ns"]
			_, has := m.byKey[n]["ns"]
			if had && !has {
				m.mark(n, "ns", diffOlderConfig)
			}
		}
	}
}

// downgrade runs "an older build": it drops what it does not know
// (schemaVersion, the id memory, legacy state, the held list), sees only
// state stored by name, and writes by name; then this build starts again.
func (m *model) downgrade() {
	n := modelNames[m.rng.IntN(len(modelNames))]
	field := modelFields[m.rng.IntN(len(modelFields))]
	v := m.randValue(field)
	m.logf("downgrade, older build writes %s.%s=%v", n, field, v)
	m.forgetHeldSeen()
	modelSeen["downgrade"]++
	testza.AssertNoError(m.t, m.app.session.Close())
	rewrite := func(p string, edit func(map[string]any)) {
		data, err := os.ReadFile(p)
		if os.IsNotExist(err) {
			data = []byte("{}")
		} else {
			testza.AssertNoError(m.t, err)
		}
		var doc map[string]any
		testza.AssertNoError(m.t, json.Unmarshal(data, &doc))
		for _, k := range []string{"schemaVersion", "knownContexts", "legacyContexts", "heldContextNames"} {
			delete(doc, k)
		}
		edit(doc)
		out, err := json.Marshal(doc)
		testza.AssertNoError(m.t, err)
		testza.AssertNoError(m.t, os.WriteFile(p, out, 0o600))
	}
	sub := func(doc map[string]any, key string) map[string]any {
		if s, ok := doc[key].(map[string]any); ok {
			return s
		}
		s := map[string]any{}
		doc[key] = s
		return s
	}
	files := stateFiles()
	rewrite(files[0], func(doc map[string]any) {
		switch field {
		case "ro":
			c, _ := sub(doc, "clusters")[n].(map[string]any)
			if c == nil {
				c = map[string]any{}
			}
			c["readOnly"] = v
			sub(doc, "clusters")[n] = c
		case "prom":
			sub(doc, "metrics")[n] = map[string]any{"prometheusUrl": v}
		case "fwd":
			sub(doc, "portForwards")[n] = []any{map[string]any{"id": "pf", "namespace": "db", "resource": "svc", "targetKind": "Service", "targetName": "pg", "localPort": 5432, "remotePort": 5432, "enabled": v}}
		}
	})
	rewrite(files[1], func(doc map[string]any) {
		if field == "ns" {
			sub(doc, "activeNamespaces")[n] = v
		}
	})

	stored := cloneEntries(m.byKey)
	set(stored, n, field, v)
	// The older build saw only what is stored by name.
	m.old, m.div = map[string]mEntry{}, map[string]map[string]string{}
	for _, name := range modelNames {
		if e, ok := stored[name]; ok {
			m.old[name] = maps.Clone(e)
		}
	}
	m.oldStartup, m.divStartup = "", ""
	if slices.Contains(modelNames, m.startup) {
		m.oldStartup = m.startup
	} else if m.startup != "" {
		m.divStartup = diffOlderBuild
	}
	m.legacy, m.legacyS, m.held, m.known = map[string]mEntry{}, map[string]bool{}, map[string]bool{}, nil
	before := map[string]string{}
	for _, name := range modelNames {
		if fd := m.firstDefiner(name); fd != "" {
			before[name] = m.id(fd, name)
		}
	}
	m.start(stored)
	for _, name := range modelNames {
		fd := m.firstDefiner(name)
		if fd == "" {
			continue
		}
		if m.id(fd, name) != before[name] {
			for _, f := range modelFields {
				m.mark(name, f, diffOlderBuild)
			}
			modelSeen["id re-derived after an older build"]++
			continue
		}
		// This build shows the id's state again, where the older build
		// had nothing under the name; a held name's, the name's, while it
		// is in effect for the context; else the context's own (R1).
		if m.stateKey(fd, name) == name {
			continue
		}
		if m.held[name] {
			m.old[name] = maps.Clone(m.byKey[m.id(fd, name)])
			delete(m.div, name)
			modelSeen["an older build's edit of a held name yields to the id's state"]++
			continue
		}
		for f, v := range stored[before[name]] {
			if _, byName := m.old[name][f]; !byName {
				set(m.old, name, f, v)
			}
		}
	}
}

func runModel(t *testing.T, seed uint64, gen, steps int) {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	dir := t.TempDir()
	canon, err := filepath.EvalSymlinks(dir)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "anchor.yaml"), []byte(multiContextKubeconfig("https://anchor.invalid:6443", "anchor")), 0o600))
	m := &model{t: t, rng: rng, dir: dir, canon: canon, files: map[string]mFile{}, byKey: map[string]mEntry{}, legacy: map[string]mEntry{}, legacyS: map[string]bool{}, held: map[string]bool{}, old: map[string]mEntry{}, div: map[string]map[string]string{}, visible: map[string]string{}, visibleID: map[string]string{}, ctxSeen: map[string]mEntry{}, visibleKey: map[string]string{}, released: map[string]bool{}, ownKept: map[string]bool{}, lacked: map[string]mEntry{}, attached: map[string]mEntry{}, placed: map[string]string{}, connected: map[string]bool{}, lastEff: map[string]mEntry{}, lastOwn: map[string]bool{}, gen: gen, rng2: rand.New(rand.NewPCG(seed^0x51ed270b27, seed)), flapped: map[string]mFile{}}
	for _, s := range modelSlots {
		m.files[s] = m.randFile()
		m.writeSlot(s)
	}
	slots := slices.Clone(modelSlots)
	rng.Shuffle(len(slots), func(i, j int) { slots[i], slots[j] = slots[j], slots[i] })
	inEnv := rng.IntN(3)
	m.env = append([]string{"anchor"}, slots[:inEnv]...)
	m.listed = slots[inEnv:]
	rng.Shuffle(len(m.env), func(i, j int) { m.env[i], m.env[j] = m.env[j], m.env[i] })
	m.setKubeconfigEnv()

	// The older build's files: state by name.
	initial := map[string]mEntry{}
	clusters, metrics, forwards, namespaces := map[string]any{}, map[string]any{}, map[string]any{}, map[string]any{}
	for _, n := range modelNames {
		if rng.IntN(2) == 0 {
			v := rng.IntN(2) == 0
			set(initial, n, "ro", v)
			clusters[n] = map[string]any{"readOnly": v}
		}
		if rng.IntN(4) == 0 {
			v := fmt.Sprintf("http://p%d.invalid", rng.IntN(4))
			set(initial, n, "prom", v)
			metrics[n] = map[string]any{"prometheusUrl": v}
		}
		if rng.IntN(3) == 0 {
			v := rng.IntN(2) == 0
			set(initial, n, "fwd", v)
			forwards[n] = []any{map[string]any{"id": "pf", "namespace": "db", "resource": "svc", "targetKind": "Service", "targetName": "pg", "localPort": 5432, "remotePort": 5432, "enabled": v}}
		}
		if rng.IntN(2) == 0 {
			v := fmt.Sprint("ns-", rng.IntN(4))
			set(initial, n, "ns", v)
			namespaces[n] = v
		}
	}
	if rng.IntN(2) == 0 {
		m.startup = modelNames[rng.IntN(len(modelNames))]
		m.oldStartup = m.startup
	}
	cfgDoc := map[string]any{"kubeconfigPaths": m.listedPaths(), "clusters": clusters, "metrics": metrics, "portForwards": forwards}
	if m.startup != "" {
		cfgDoc["startupCluster"] = m.startup
	}
	cfgJSON, _ := json.Marshal(cfgDoc)
	sessJSON, _ := json.Marshal(map[string]any{"activeNamespaces": namespaces})
	writeStateFiles(t, string(cfgJSON), string(sessJSON))
	m.old = cloneEntries(initial)
	files := map[string]string{}
	for s, f := range m.files {
		files[s] = f.String()
	}
	m.logf("seed %d: files %v env %v listed %v state %v startup %q", seed, files, m.env, m.listed, initial, m.startup)

	m.start(initial)
	m.check()
	for range steps {
		p := m.beforeStep()
		for !m.step(true) {
		}
		if m.stepKind == "write" {
			// A state write places the held names again (review N3).
			before := fmt.Sprint(m.placed)
			m.place()
			if fmt.Sprint(m.placed) != before {
				modelSeen["held state placed again by a write"]++
			}
		}
		m.check()
		m.afterStep(p)
	}
}

func TestContextStateModel(t *testing.T) {
	type run struct {
		seed uint64
		gen  int
	}
	var runs []run
	for _, seed := range modelRegressionSeeds {
		runs = append(runs, run{seed, 1})
	}
	for _, seed := range modelRegressionSeedsR1 {
		runs = append(runs, run{seed, 2})
	}
	for _, seed := range modelRegressionSeedsN {
		runs = append(runs, run{seed, 3})
	}
	for i := range *modelRuns {
		runs = append(runs, run{uint64(i) + *modelFrom, 3})
	}
	if *modelSeed != 0 {
		runs = []run{{*modelSeed, 1}, {*modelSeed, 2}, {*modelSeed, 3}}
	}
	seeds := runs
	clear(modelSeen)
	for _, r := range runs {
		t.Run(fmt.Sprintf("seed %d gen %d", r.seed, r.gen), func(t *testing.T) { runModel(t, r.seed, r.gen, 16) })
	}
	skipped := 0
	for k, n := range modelSeen {
		if strings.HasPrefix(k, "divergence: ") {
			skipped += n
		}
	}
	if total := skipped + modelSeen["compared with the old build"]; total > 0 {
		t.Logf("old-build comparisons skipped: %d of %d (%.1f%%)", skipped, total, 100*float64(skipped)/float64(total))
	}
	for _, k := range slices.Sorted(maps.Keys(modelSeen)) {
		if strings.HasPrefix(k, "divergence: ") {
			t.Logf("%s: %d", k, modelSeen[k])
		}
	}
	for _, what := range []string{"connected", "held name pinned past its first loaded context", "promise: held state only on its pinned context", "promise: a pinned held read-only flag guards", "settings reset", "held state placed again by a write", "held name came to mean another context", "flapped file came back", "promise: a lowered guard disconnected", "promise: a connected read-only context kept its guard", "promise: own settings across a reload", "held at a migration", "hold ended", "own state kept at a release", "read-only carried at a release", "held state shadowed by own state", "legacy state attached", "held state forgotten with its file", "write to a held name", "downgrade", "crash", "file moved", "re-homed", "stray state held", "state followed its context", "previous context kept its state", "divergence: " + diffLegacy} {
		t.Logf("%s: %d", what, modelSeen[what])
		// Rare paths are asserted on long runs only; each has a unit test.
		rare := what == "read-only carried at a release" || what == "stray state held"
		if len(seeds) >= 100 && (!rare || len(seeds) >= 1000) {
			testza.AssertTrue(t, modelSeen[what] > 0, "no sequence reached: "+what)
		}
	}
}
