package services

import (
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/session"
)

// A randomized model check of the promise about state kept under context
// names (parked state, docs/KUBECONFIG_IDENTITY.md). Seeded sequences drive
// the real services through kubeconfig files failing, returning, moving
// (with the old path still listed or not), reordered, emptied, gaining and
// losing names, two and three files defining one name, paths added and
// removed in the app, restarts, restarts with one state file's writes of
// the step dropped, the id memory lost or put back from an older copy,
// name-keyed entries an older build writes, user edits by id (read-only,
// display name, Prometheus URL, forwards, namespace, connection, startup
// cluster, a reset), the global read-only switch, Apply to… and Discard.
//
// The reference is the model's own and knows nothing of how the code walks
// lists: it knows what each file holds and whether it is missing, broken or
// empty, and from that alone (load order, a name's first file, the files
// before it that did not load) what the rule allows. Where that is not
// determined (only an emptied file comes before the name's first file,
// which blocks while the id memory remembers it), it accepts either answer
// and goes on from what it observes. Every value it puts in a state file is
// unique, so it can find where each one went. After every step it asserts:
//
//	P1 no connection, last active context, startup cluster or enabled
//	   forward comes from parked state (only from the user's writes by id
//	   and from the migration's moves);
//	P2 every loaded context is read-only exactly when its own settings
//	   (the model's record of the user's writes and of merges) or a held
//	   parked entry of its name say so; a reload makes no context writable
//	   unless its name's hold ended; GetResolvedPrefs says when the hold is
//	   the reason, and the issues panel lists what is parked;
//	P3 every parked value is parked under its name, merged into exactly one
//	   context of that name by the conservative rule, or gone because the
//	   user discarded it, removed the file of the context it was recorded
//	   for with nothing in doubt, or the context had its own value; by
//	   itself a held name's state reaches only that recorded context, which
//	   the model derives from the scenario (the first file defining the name
//	   when it was parked, the files that did not load before it in doubt,
//	   kept by re-homing, forgotten when its file is removed in doubt), and
//	   the issues panel names it;
//	P4 every context's own state is what the user wrote by id and what
//	   merged into it, whatever the files do;
//	P5 nothing is stored under a context name outside the park.
//
// What it does not generate: ~/.kube/config and the in-cluster context,
// imports, symlinks and a file listed twice, a config.json that cannot be
// written or newer than this build, config.json put back from its .bak
// (TestF2_ConfigRestoredOrOlder), and frontend tab saves.

var (
	modelRuns = flag.Int("model.runs", 300, "random sequences of the context-state model check")
	modelSeed = flag.Uint64("model.seed", 0, "run only this sequence of the context-state model check")
	modelFrom = flag.Uint64("model.from", 1, "the seed of the first random sequence (runs split across processes)")
)

// modelRegressionSeeds are sequences that once failed. 465, 2623, 5071
// and 7504 found a gap of the model (an edit that would leave a file
// without names changed the model's record of the file but not the file);
// 1708 found that an older build's writable entry for a held name lowered
// its guard (parked twice, read-only now resolves under the global
// setting). Contexts are picked by slot and name since 1708, so a seed
// means the same sequence in every run; earlier ones ran other sequences
// then. 714 catches a merge into the name's current first context instead
// of the recorded one, which the default run missed (review).
var modelRegressionSeeds = []uint64{465, 2623, 5071, 7504, 1708, 714}

// modelSeen counts what the sequences reached, so that a long run that
// never holds, ends a hold, applies or discards fails instead of passing
// vacuously.
var modelSeen = map[string]int{}

var (
	modelSlots = []string{"f0", "f1", "f2", "f3"}
	modelNames = []string{"n0", "n1", "n2"}
)

type mFile struct {
	exists, broken bool
	names          []string
	origin         int
}

func (f *mFile) String() string {
	switch {
	case !f.exists:
		return "missing"
	case f.broken:
		return "broken"
	case len(f.names) == 0:
		return "empty"
	}
	return fmt.Sprintf("%v@%d", f.names, f.origin)
}

// mOwn is a context's own state, as the user wrote it by id and merges
// filled it.
type mOwn struct {
	ro   *bool
	dn   string
	prom string
	fwd  map[string]bool
	ns   string
}

// mParked is what is parked under a name, per file.
type mParked struct {
	ro                    *bool
	roSet                 bool // config.json keeps a cluster entry (ro may still be nil)
	dn, prom              string
	fwds                  []string
	startup               bool
	ns                    string
	tabs                  []string
	connected             bool
	superseded            map[string]bool
	cfgParked, sessParked bool
	// Held only: the one context the state may reach by itself (empty:
	// none, the user decides), the slots in doubt, and whether a doubtful
	// slot turned out to define the name too.
	target    string
	doubt     []string
	contested bool
}

type model struct {
	t      *testing.T
	rnd    *rand.Rand
	dir    string
	files  map[string]*mFile
	list   []string
	origin int
	k      int

	app *AppService
	svc *ClusterService
	cs  *ConfigService
	ms  *MetricsService
	pf  *portforward.Manager

	global bool
	own    map[string]*mOwn
	parked map[string]*mParked
	held   map[string]bool

	ids         map[string]string // slot/name -> id, at the last load
	name        map[string]string // id -> name, every id seen
	everDefined map[string]map[string]bool
	connected   map[string]bool

	allowFwd     map[string]bool // id/forward
	allowConn    map[string]bool
	allowStartup map[string]bool
	memories     [][]byte
	guards       map[string]bool
	// slotOf is the slot each id was last loaded from; memEpoch counts id
	// memory losses and restores, seenEpoch the epoch an id was last loaded
	// in (a memory event since leaves where its file is unknown).
	slotOf    map[string]string
	memEpoch  int
	seenEpoch map[string]int

	log []string
}

func (m *model) logf(format string, args ...any) {
	m.log = append(m.log, fmt.Sprintf(format, args...))
}

func (m *model) fail(format string, args ...any) {
	m.t.Helper()
	if os.Getenv("MODEL_DUMP") != "" {
		m.t.Logf("model: files=%v list=%v held=%v ids=%v", m.files, m.list, m.held, m.ids)
		for _, p := range stateFiles() {
			data, _ := os.ReadFile(p)
			m.t.Logf("%s: %s", p, data)
		}
	}
	m.t.Fatalf("%s\ntrace: %s", fmt.Sprintf(format, args...), strings.Join(m.log, " | "))
}

func (m *model) marker(prefix string) string {
	m.k++
	return fmt.Sprintf("%s%d", prefix, m.k)
}

func (m *model) path(slot string) string { return filepath.Join(m.dir, slot+".yaml") }

func (m *model) writeSlot(slot string) {
	f := m.files[slot]
	p := m.path(slot)
	switch {
	case !f.exists:
		_ = os.Remove(p)
	case f.broken:
		writeFile(m.t, m.dir, slot+".yaml", "apiVersion: v1\nclusters: [::: half")
	case len(f.names) == 0:
		writeFile(m.t, m.dir, slot+".yaml", "")
	default:
		writeFile(m.t, m.dir, slot+".yaml", multiContextKubeconfig(fmt.Sprintf("https://o%d.invalid:6443", f.origin), f.names...))
	}
}

func (m *model) paths() []string {
	var out []string
	for _, s := range m.list {
		out = append(out, m.path(s))
	}
	return out
}

func (m *model) loaded(slot string) bool {
	f := m.files[slot]
	return f.exists && !f.broken
}

// firstDefiner is the first listed file in load order that loads and
// defines n; definers counts them.
func (m *model) firstDefiner(n string) (string, int) {
	first, count := "", 0
	for _, s := range m.list {
		if m.loaded(s) && slices.Contains(m.files[s].names, n) {
			if first == "" {
				first = s
			}
			count++
		}
	}
	return first, count
}

// blocked: a listed file that did not load comes before n's first file
// (any file, when none defines n). definite counts missing and broken
// files; possible also empty ones, which block while the id memory
// remembers what they held.
func (m *model) blocked(n string) (definite, possible bool) {
	first, _ := m.firstDefiner(n)
	for _, s := range m.list {
		if s == first {
			break
		}
		f := m.files[s]
		if !f.exists || f.broken {
			definite = true
		}
		if f.exists && !f.broken && len(f.names) == 0 {
			possible = true
		}
	}
	return definite, definite || possible
}

type expect struct {
	stay    bool
	merge   string
	unhold  bool
	discard bool
}

// settleExpect is what the end of a load may do to n's parked state.
func (m *model) settleExpect(n string) expect {
	first, defs := m.firstDefiner(n)
	def, pos := m.blocked(n)
	id := ""
	if first != "" {
		id = m.ids[first+"/"+n]
	}
	if m.held[n] {
		// Only ever into the context recorded when the name was parked,
		// once it is loaded and nothing is in doubt; else it waits.
		p := m.parked[n]
		m.resolveDoubt(n, p)
		if t := p.target; t != "" && !p.contested && len(p.doubt) == 0 && slices.Contains(m.loadedIDs(), t) {
			return expect{merge: t}
		}
		return expect{stay: true}
	}
	switch {
	case !pos && defs == 1:
		return expect{merge: id}
	case def || defs != 1:
		return expect{stay: true}
	}
	return expect{stay: true, merge: id}
}

// resolveDoubt drops from p's doubt each slot that is listed and loaded
// now; one that defines n makes the state contested. A slot just written
// empty may count as not loaded yet (the id memory decides): then the
// product's record says.
func (m *model) resolveDoubt(n string, p *mParked) {
	var doubt []string
	for _, slot := range p.doubt {
		f := m.files[slot]
		switch {
		case !slices.Contains(m.list, slot), !f.exists, f.broken:
			doubt = append(doubt, slot)
		case len(f.names) == 0:
			rec, _ := m.app.config.Held(n)
			if slices.ContainsFunc(rec.Doubt, func(path string) bool { return filepath.Base(path) == slot+".yaml" }) {
				doubt = append(doubt, slot)
			}
			modelSeen["doubt: an empty file"]++
		case slices.Contains(f.names, n):
			p.contested = true
			modelSeen["contested"]++
		default:
			modelSeen["doubt resolved"]++
		}
	}
	p.doubt = doubt
}

func (m *model) start() {
	m.app, m.svc = startApp(m.t)
	m.cs = NewConfigService(m.app.ctx, m.app.config)
	m.cs.SetAppService(m.app)
	m.ms = &MetricsService{appService: m.app, ctx: m.app.ctx}
	m.pf = portforward.NewManager(m.app.clusterMgr, m.app.config, func(string, any) {}, m.app.ctx)
	m.app.clusterMgr.OnConnect(m.pf.ConnectContext)
	m.app.clusterMgr.OnDisconnect(m.pf.DisconnectContext)
	m.connected = map[string]bool{}
	m.observe()
}

func (m *model) stop() {
	if err := m.app.session.Close(); err != nil {
		m.fail("closing the session: %v", err)
	}
	_ = m.app.clusterMgr.DisconnectAll()
}

func (m *model) reload() {
	m.app.clusterMgr.ReloadKubeconfigs(m.paths())
	m.observe()
}

// observe reads the ids of the loaded contexts.
func (m *model) observe() {
	m.ids = map[string]string{}
	for _, kc := range m.app.clusterMgr.ListContexts() {
		slot := strings.TrimSuffix(filepath.Base(kc.SourcePath), ".yaml")
		m.ids[slot+"/"+kc.Name] = string(kc.ID)
		m.name[string(kc.ID)] = kc.Name
		m.slotOf[string(kc.ID)] = slot
		m.seenEpoch[string(kc.ID)] = m.memEpoch
		if slices.Contains(modelNames, kc.Name) {
			if m.everDefined[kc.Name] == nil {
				m.everDefined[kc.Name] = map[string]bool{}
			}
			m.everDefined[kc.Name][slot] = true
		}
	}
}

// loadedIDs lists the loaded contexts' ids by slot and name, so that a
// seed picks the same contexts whatever the ids are.
func (m *model) loadedIDs() []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(m.ids)) {
		if !strings.HasPrefix(k, "u/") && !slices.Contains(out, m.ids[k]) {
			out = append(out, m.ids[k])
		}
	}
	return out
}

func (m *model) ownOf(id string) *mOwn {
	if m.own[id] == nil {
		m.own[id] = &mOwn{fwd: map[string]bool{}}
	}
	return m.own[id]
}

func resolve(ro *bool, global bool) bool {
	if ro != nil {
		return *ro
	}
	return global
}

// initial writes the files and the state of a build from before ids and
// starts: the migration.
func (m *model) initial() {
	m.files = map[string]*mFile{}
	for _, s := range modelSlots {
		f := &mFile{}
		if m.rnd.IntN(4) > 0 {
			f.exists = true
			m.origin++
			f.origin = m.origin
			for _, n := range modelNames {
				if m.rnd.IntN(2) == 0 {
					f.names = append(f.names, n)
				}
			}
			if len(f.names) == 0 || m.rnd.IntN(6) == 0 {
				f.broken = true
			}
		}
		m.files[s] = f
		m.writeSlot(s)
	}
	m.list = slices.Clone(modelSlots[:2+m.rnd.IntN(3)])
	m.rnd.Shuffle(len(m.list), func(i, j int) { m.list[i], m.list[j] = m.list[j], m.list[i] })
	for _, s := range modelSlots {
		if !slices.Contains(m.list, s) {
			m.files[s] = &mFile{}
			m.writeSlot(s)
		}
	}

	cfg := map[string]any{"kubeconfigPaths": m.paths()}
	clusters, metrics, forwards := map[string]any{}, map[string]any{}, map[string]any{}
	sess := map[string]any{}
	namespaces := map[string]any{}
	var connected []string
	var tabs []any
	type v0 struct {
		ro                *bool
		dn, prom, fwd, ns string
		tab               string
		connected         bool
	}
	values := map[string]*v0{}
	for _, n := range modelNames {
		if m.rnd.IntN(4) == 0 {
			continue
		}
		v := &v0{}
		values[n] = v
		if m.rnd.IntN(3) > 0 {
			v.ro = new(m.rnd.IntN(2) == 0)
		}
		v.dn = m.marker("dn")
		entry := map[string]any{"displayName": v.dn}
		if v.ro != nil {
			entry["readOnly"] = *v.ro
		}
		clusters[n] = entry
		if m.rnd.IntN(2) == 0 {
			v.prom = "http://" + m.marker("p") + ".invalid"
			metrics[n] = map[string]any{"prometheusUrl": v.prom}
		}
		if m.rnd.IntN(2) == 0 {
			v.fwd = m.marker("pf")
			forwards[n] = []any{map[string]any{"id": v.fwd, "namespace": "db", "resource": "svc", "targetKind": "Service", "targetName": "pg", "localPort": 5432, "remotePort": 5432, "enabled": true}}
		}
		if m.rnd.IntN(2) == 0 {
			v.ns = m.marker("ns")
			namespaces[n] = v.ns
		}
		if m.rnd.IntN(3) == 0 {
			v.tab = m.marker("tab")
			tabs = append(tabs, map[string]any{"clusterContext": n, "gvr": v.tab})
		}
		if m.rnd.IntN(2) == 0 {
			v.connected = true
			connected = append(connected, n)
		}
	}
	startup := ""
	if len(values) > 0 && m.rnd.IntN(2) == 0 {
		startup = slices.Sorted(maps.Keys(values))[0]
		cfg["startupBehavior"] = "specific"
		cfg["startupCluster"] = startup
	}
	cfg["clusters"], cfg["metrics"], cfg["portForwards"] = clusters, metrics, forwards
	sess["activeNamespaces"], sess["connectedClusters"], sess["openTabs"] = namespaces, connected, tabs
	if len(connected) > 0 {
		sess["lastActiveContext"] = connected[0]
	}
	cfgJSON, _ := json.Marshal(cfg)
	sessJSON, _ := json.Marshal(sess)
	writeStateFiles(m.t, string(cfgJSON), string(sessJSON))
	m.logf("start files=%v list=%v state=%s", m.files, m.list, cfgJSON)

	m.start()
	// The migration: a name blocked by a file that did not load is held
	// and parked; a name no file defines is parked; any other moves to its
	// first context, all of it.
	for _, n := range slices.Sorted(maps.Keys(values)) {
		v := values[n]
		first, _ := m.firstDefiner(n)
		def, _ := m.blocked(n)
		if first != "" && !def {
			id := m.ids[first+"/"+n]
			o := m.ownOf(id)
			o.ro, o.dn, o.prom, o.ns = v.ro, v.dn, v.prom, v.ns
			if v.fwd != "" {
				o.fwd[v.fwd] = true
				m.allowFwd[id+"/"+v.fwd] = true
			}
			if v.connected {
				m.allowConn[id] = true
			}
			if startup == n {
				m.allowStartup[id] = true
			}
			continue
		}
		p := &mParked{ro: v.ro, roSet: true, dn: v.dn, prom: v.prom, ns: v.ns, connected: v.connected, startup: startup == n, superseded: map[string]bool{}, cfgParked: true}
		if v.fwd != "" {
			p.fwds = []string{v.fwd}
		}
		if v.tab != "" {
			p.tabs = []string{v.tab}
		}
		p.sessParked = p.ns != "" || len(p.tabs) > 0 || p.connected
		m.parked[n] = p
		m.held[n] = first != ""
		if m.held[n] {
			p.target = m.ids[first+"/"+n]
			for _, s := range m.list {
				if s == first {
					break
				}
				if f := m.files[s]; !f.exists || f.broken {
					p.doubt = append(p.doubt, s)
				}
			}
		}
		if m.held[n] {
			modelSeen["held at the migration"]++
		}
	}
	m.settled("start", nil, true)
}

// where finds every location of every value the model put in a file:
// "parked:<name>" or "id:<id>" (tabs: "tab:<id>").
func (m *model) where() map[string][]string {
	out := map[string][]string{}
	add := func(v, loc string) {
		if v != "" {
			out[v] = append(out[v], loc)
		}
	}
	m.app.config.Read(func(c *config.Config) {
		for k, p := range c.Clusters {
			if p != nil && p.DisplayName != nil {
				add(*p.DisplayName, "id:"+k)
			}
		}
		for k, mc := range c.Metrics {
			if mc != nil {
				add(mc.PrometheusURL, "id:"+k)
			}
		}
		for k, fs := range c.PortForwards {
			for _, f := range fs {
				add(f.ID, "id:"+k)
			}
		}
		for n, l := range c.LegacyContexts {
			var cl struct{ DisplayName string }
			_ = json.Unmarshal(l.Cluster, &cl)
			add(cl.DisplayName, "parked:"+n)
			var mc config.MetricsConfig
			_ = json.Unmarshal(l.Metrics, &mc)
			add(mc.PrometheusURL, "parked:"+n)
			var fs []config.SavedPortForward
			_ = json.Unmarshal(l.PortForwards, &fs)
			for _, f := range fs {
				add(f.ID, "parked:"+n)
			}
		}
	})
	m.app.session.Read(func(s *session.Session) {
		for k, ns := range s.ActiveNamespaces {
			add(ns, "id:"+k)
		}
		for _, tab := range slices.Concat(s.OpenTabs, s.PendingTabs) {
			add(tab.GVR, "tab:"+tab.ClusterContext)
		}
		for n, l := range s.LegacyContexts {
			var ns string
			_ = json.Unmarshal(l.ActiveNamespace, &ns)
			add(ns, "parked:"+n)
			for _, raw := range l.OpenTabs {
				var tab session.TabState
				_ = json.Unmarshal(raw, &tab)
				add(tab.GVR, "parked:"+n)
			}
		}
	})
	return out
}

// settled checks a step and moves the model on. ex says what the step may
// do to a parked name; for the others, a load (load) may do what the end
// of a load may, and any other step nothing.
func (m *model) settled(step string, ex map[string]expect, load bool) {
	m.t.Helper()
	m.logf("%s", step)
	loc := m.where()
	var cfgParked, sessParked map[string]bool
	var heldList []string
	m.app.config.Read(func(c *config.Config) {
		cfgParked = map[string]bool{}
		for n := range c.LegacyContexts {
			cfgParked[n] = true
		}
		heldList = slices.Clone(c.HeldContextNames)
	})
	m.app.session.Read(func(s *session.Session) {
		sessParked = map[string]bool{}
		for n := range s.LegacyContexts {
			sessParked[n] = true
		}
	})
	for n := range cfgParked {
		if m.parked[n] == nil || !m.parked[n].cfgParked {
			m.fail("%s: parked settings appeared under %s", step, n)
		}
	}
	for n := range sessParked {
		if m.parked[n] == nil || !m.parked[n].sessParked {
			m.fail("%s: parked session state appeared under %s", step, n)
		}
	}
	for _, n := range heldList {
		if !m.held[n] {
			m.fail("%s: %s became held", step, n)
		}
	}
	for _, n := range slices.Sorted(maps.Keys(m.parked)) {
		e, ok := ex[n]
		switch {
		case !ok && load:
			e = m.settleExpect(n)
		case !ok:
			e = expect{stay: true}
		}
		m.transition(step, n, m.parked[n], e, loc, cfgParked[n], sessParked[n], slices.Contains(heldList, n))
	}
	m.check(step)
}

// transition checks where n's parked state went and moves the model on.
func (m *model) transition(step, n string, p *mParked, e expect, loc map[string][]string, cfgNow, sessNow, heldNow bool) {
	m.t.Helper()
	cfgItems := slices.DeleteFunc(slices.Concat([]string{p.dn, p.prom}, p.fwds), func(s string) bool { return s == "" })
	sessItems := slices.DeleteFunc(slices.Concat([]string{p.ns}, p.tabs), func(s string) bool { return s == "" })
	for _, it := range slices.Concat(cfgItems, sessItems) {
		if len(loc[it]) > 1 {
			m.fail("%s: %s of %s is in %d places: %v (P3)", step, it, n, len(loc[it]), loc[it])
		}
	}
	cfgMerged := p.cfgParked && !cfgNow
	sessMerged := p.sessParked && !sessNow
	stillParked := func(items []string) {
		for _, it := range items {
			if !slices.Equal(loc[it], []string{"parked:" + n}) {
				m.fail("%s: %s of %s, still parked, is at %v (P3)", step, it, n, loc[it])
			}
		}
	}
	if p.cfgParked && !cfgMerged {
		stillParked(cfgItems)
	}
	if p.sessParked && !sessMerged {
		stillParked(sessItems)
	}
	if !cfgMerged && !sessMerged {
		if !e.stay && !e.unhold {
			m.fail("%s: %s stayed parked; the rule says %+v", step, n, e)
		}
		switch {
		case m.held[n] && !heldNow && !e.unhold:
			m.fail("%s: %s's hold ended with its state parked; the rule says %+v", step, n, e)
		case m.held[n] && heldNow && !e.stay:
			m.fail("%s: %s stays held; the rule says %+v", step, n, e)
		case m.held[n] && !heldNow:
			modelSeen["hold ended, no file defines the name"]++
		}
		m.held[n] = heldNow
		return
	}

	// Some of it left the park: merged into one context, or gone.
	target := ""
	for _, it := range slices.Concat(cfgItems, sessItems) {
		if len(loc[it]) == 0 || loc[it][0] == "parked:"+n {
			continue
		}
		l := loc[it][0]
		id := l[strings.Index(l, ":")+1:]
		if target != "" && target != id {
			m.fail("%s: %s merged into two contexts, %s and %s (P3)", step, n, target, id)
		}
		target = id
	}
	partial := p.cfgParked && p.sessParked && cfgMerged != sessMerged
	if partial && !strings.HasPrefix(step, "crash") {
		m.fail("%s: %s left the park in one file only (config %v, session %v)", step, n, cfgMerged, sessMerged)
	}
	discarded := false
	switch {
	case target != "":
	case e.discard && e.merge != "" && m.mergeLeavesNothing(p, e.merge):
		// Gone either way: the context's own read-only tells a merge.
		o := m.ownOf(e.merge)
		var stored *bool
		m.app.config.Read(func(c *config.Config) {
			if cp := c.Clusters[e.merge]; cp != nil {
				stored = cp.ReadOnly
			}
		})
		discarded = fmtBool(stored) == fmtBool(o.ro)
		target = e.merge
	case e.discard:
		discarded = true
	default:
		target = e.merge
	}
	if heldNow && !partial {
		m.fail("%s: %s left the park but stays held", step, n)
	}
	if discarded {
		for _, it := range slices.Concat(cfgItems, sessItems) {
			if len(loc[it]) > 0 {
				m.fail("%s: %s discarded, but %s is still at %v (P3)", step, n, it, loc[it])
			}
		}
		modelSeen["discarded"]++
	} else {
		if e.merge == "" || target != e.merge {
			m.fail("%s: %s merged into %q; the rule allows %+v (P3)", step, n, target, e)
		}
		if m.name[target] != n {
			m.fail("%s: %s merged into %s, a context called %s (P3)", step, n, target, m.name[target])
		}
		if cfgMerged {
			m.mergeConfig(step, n, p, target, loc)
		}
		if sessMerged {
			m.mergeSession(step, n, p, target, loc)
		}
		modelSeen["merged"]++
		if m.held[n] {
			modelSeen["hold ended by merging"]++
		}
	}
	if partial {
		// A crash between the files: what stays parked stays, held only
		// while config.json still holds it.
		if cfgMerged {
			p.cfgParked, p.ro, p.roSet, p.dn, p.prom, p.fwds, p.startup = false, nil, false, "", "", nil, false
		} else {
			p.sessParked, p.ns, p.tabs, p.connected = false, "", nil, false
		}
		m.held[n] = heldNow
		modelSeen["crash between the merge's files"]++
		return
	}
	delete(m.parked, n)
	delete(m.held, n)
}

// mergeLeavesNothing: merging n into id would leave nothing to see (the
// context has its own value of everything parked).
func (m *model) mergeLeavesNothing(p *mParked, id string) bool {
	o := m.ownOf(id)
	return len(p.fwds) == 0 && len(p.tabs) == 0 && (p.dn == "" || o.dn != "") && (p.prom == "" || o.prom != "") && (p.ns == "" || o.ns != "")
}

// mergeConfig applies the conservative merge of n's config.json part to
// the model's record of id, and checks where the values went.
func (m *model) mergeConfig(step, n string, p *mParked, id string, loc map[string][]string) {
	o := m.ownOf(id)
	expectAt := func(item string, fills bool) {
		if item == "" {
			return
		}
		got := loc[item]
		if fills && !slices.Equal(got, []string{"id:" + id}) {
			m.fail("%s: %s of %s should fill %s, is at %v", step, item, n, id, got)
		}
		if !fills && len(got) > 0 {
			m.fail("%s: %s of %s should yield to %s's own value, is at %v", step, item, n, id, got)
		}
	}
	expectAt(p.dn, o.dn == "")
	expectAt(p.prom, o.prom == "")
	if o.dn == "" {
		o.dn = p.dn
	}
	if o.prom == "" {
		o.prom = p.prom
	}
	for _, f := range p.fwds {
		expectAt(f, true)
		o.fwd[f] = false
	}
	switch {
	case p.ro != nil && *p.ro && (o.ro == nil || !*o.ro):
		o.ro = new(true)
	case p.ro == nil && m.global && o.ro != nil && !*o.ro:
		o.ro = new(true)
	}
}

func (m *model) mergeSession(step, n string, p *mParked, id string, loc map[string][]string) {
	o := m.ownOf(id)
	if p.ns != "" {
		got := loc[p.ns]
		if o.ns == "" && !slices.Equal(got, []string{"id:" + id}) {
			m.fail("%s: namespace %s of %s should go to %s, is at %v", step, p.ns, n, id, got)
		}
		if o.ns != "" && len(got) > 0 {
			m.fail("%s: namespace %s of %s should yield to %s's own, is at %v", step, p.ns, n, id, got)
		}
		if o.ns == "" {
			o.ns = p.ns
		}
	}
	for _, tab := range p.tabs {
		if got := loc[tab]; !slices.Equal(got, []string{"tab:" + id}) {
			m.fail("%s: tab %s of %s should reopen on %s, is at %v", step, tab, n, id, got)
		}
	}
}

// check asserts P1, P2, P4 and P5 after a step.
func (m *model) check(step string) {
	m.t.Helper()
	isKey := func(k string) bool { return cluster.LooksLikeID(k) }
	m.app.config.Read(func(c *config.Config) {
		if c.ReadOnly != m.global {
			m.fail("%s: global read-only %v, the user set %v", step, c.ReadOnly, m.global)
		}
		for _, k := range slices.Concat(slices.Collect(maps.Keys(c.Clusters)), slices.Collect(maps.Keys(c.Metrics)), slices.Collect(maps.Keys(c.PortForwards))) {
			if !isKey(k) {
				m.fail("%s: state stored under %q (P5)", step, k)
			}
		}
		if c.StartupCluster != "" && !m.allowStartup[c.StartupCluster] {
			m.fail("%s: startup cluster %q comes from parked state (P1)", step, c.StartupCluster)
		}
		for k, fs := range c.PortForwards {
			for _, f := range fs {
				if f.Enabled && !m.allowFwd[k+"/"+f.ID] {
					m.fail("%s: forward %s enabled on %s from parked state (P1)", step, f.ID, k)
				}
			}
		}
		ids := map[string]bool{}
		for k := range c.Clusters {
			ids[k] = true
		}
		for k := range c.Metrics {
			ids[k] = true
		}
		for k := range c.PortForwards {
			ids[k] = true
		}
		for id := range m.own {
			ids[id] = true
		}
		for id := range ids {
			o := m.own[id]
			if o == nil {
				o = &mOwn{fwd: map[string]bool{}}
			}
			var ro *bool
			dn := ""
			if p := c.Clusters[id]; p != nil {
				ro = p.ReadOnly
				if p.DisplayName != nil {
					dn = *p.DisplayName
				}
			}
			prom := ""
			if mc := c.Metrics[id]; mc != nil {
				prom = mc.PrometheusURL
			}
			fwd := map[string]bool{}
			for _, f := range c.PortForwards[id] {
				fwd[f.ID] = f.Enabled
			}
			if fmt.Sprint(ro != nil && *ro, ro == nil) != fmt.Sprint(o.ro != nil && *o.ro, o.ro == nil) || dn != o.dn || prom != o.prom || !maps.Equal(fwd, o.fwd) {
				m.fail("%s: %s stores ro=%v dn=%q prom=%q fwd=%v; its own state is ro=%v dn=%q prom=%q fwd=%v (P4)", step, id, fmtBool(ro), dn, prom, fwd, fmtBool(o.ro), o.dn, o.prom, o.fwd)
			}
		}
	})
	m.app.session.Read(func(s *session.Session) {
		for _, k := range slices.Concat(slices.Collect(maps.Keys(s.ActiveNamespaces)), s.ConnectedClusters) {
			if !isKey(k) {
				m.fail("%s: session state stored under %q (P5)", step, k)
			}
		}
		for _, k := range s.ConnectedClusters {
			if !m.allowConn[k] {
				m.fail("%s: %s connected from parked state (P1)", step, k)
			}
		}
		if s.LastActiveContext != "" && !m.allowConn[s.LastActiveContext] {
			m.fail("%s: last active context %s from parked state (P1)", step, s.LastActiveContext)
		}
		for id, o := range m.own {
			if s.ActiveNamespaces[id] != o.ns {
				m.fail("%s: %s's namespace is %q; its own is %q (P4)", step, id, s.ActiveNamespaces[id], o.ns)
			}
		}
		for k := range s.ActiveNamespaces {
			if m.own[k] == nil || m.own[k].ns == "" {
				m.fail("%s: a namespace %q is stored for %s (P4)", step, s.ActiveNamespaces[k], k)
			}
		}
	})

	held := func(n string) bool {
		p := m.parked[n]
		if !m.held[n] {
			return false
		}
		if p == nil || p.ro == nil {
			return m.global
		}
		return *p.ro
	}
	for _, id := range m.loadedIDs() {
		n := m.name[id]
		want := resolve(m.ownOf(id).ro, m.global) || held(n)
		if got := m.app.ReadOnly(id); got != want {
			m.fail("%s: %s (%s) read-only %v; own %v, held %v (P2)", step, id, n, got, fmtBool(m.ownOf(id).ro), held(n))
		}
		if got := m.cs.GetResolvedPrefs(id); got.ReadOnly != want || got.HeldReadOnly != held(n) {
			m.fail("%s: %s's settings say read-only %v (held %v), want %v (held %v)", step, id, got.ReadOnly, got.HeldReadOnly, want, held(n))
		}
		if held(n) && !resolve(m.ownOf(id).ro, m.global) {
			modelSeen["guarded by a held name only"]++
		}
	}
	issues := m.svc.ListKubeconfigIssues().Parked
	var listed []string
	for _, p := range issues {
		listed = append(listed, p.Name)
		if p.Held != m.held[p.Name] || p.ReadOnly != held(p.Name) {
			m.fail("%s: the issues panel says %s held %v read-only %v", step, p.Name, p.Held, p.ReadOnly)
		}
		if mp := m.parked[p.Name]; mp != nil && m.held[p.Name] {
			got := ""
			if p.Target != nil {
				got = p.Target.ID
			}
			if got != mp.target {
				m.fail("%s: %s's state is recorded for %q; the context it belongs to is %q", step, p.Name, got, mp.target)
			}
		}
	}
	var want []string
	for n := range m.parked {
		want = append(want, n)
	}
	for n := range m.held {
		want = append(want, n)
	}
	slices.Sort(want)
	if want = slices.Compact(want); !slices.Equal(listed, want) {
		m.fail("%s: the issues panel lists %v, parked are %v", step, listed, want)
	}
	m.guards = map[string]bool{}
	for _, id := range m.loadedIDs() {
		m.guards[id] = m.app.ReadOnly(id)
	}
}

// guardsBefore checks, after a load, that no context became writable
// unless its name's hold ended (P2).
func (m *model) guardsBefore(before map[string]bool, heldBefore map[string]bool, step string) {
	for _, id := range m.loadedIDs() {
		if before[id] && !m.app.ReadOnly(id) && !(heldBefore[m.name[id]] && !m.held[m.name[id]]) {
			m.fail("%s: %s became writable at a load though no hold ended (P2)", step, id)
		}
	}
}

func fmtBool(b *bool) string {
	if b == nil {
		return "unset"
	}
	return fmt.Sprint(*b)
}

func (m *model) pick(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[m.rnd.IntN(len(list))]
}

func (m *model) parkedNames() []string { return slices.Sorted(maps.Keys(m.parked)) }

// step runs one random step.
func (m *model) step() {
	before := maps.Clone(m.guards)
	heldBefore := maps.Clone(m.held)
	switch r := m.rnd.IntN(100); {
	case r < 30:
		m.fileStep()
		m.guardsBefore(before, heldBefore, "file")
	case r < 34:
		m.removePath()
		m.guardsBefore(before, heldBefore, "remove")
	case r < 37:
		m.addPath()
	case r < 62:
		m.userWrite()
	case r < 66:
		m.global = !m.global
		if err := m.app.SetReadOnly(m.app.ctx, m.global); err != nil {
			m.fail("global read-only: %v", err)
		}
		m.settled(fmt.Sprintf("global read-only %v", m.global), nil, false)
	case r < 73:
		m.apply()
	case r < 77:
		m.discard()
	default:
		m.restart()
		m.guardsBefore(before, heldBefore, "restart")
	}
}

func (m *model) fileStep() {
	slot := m.pick(modelSlots)
	f := m.files[slot]
	var what string
	switch m.rnd.IntN(8) {
	case 0, 1:
		m.origin++
		*f = mFile{exists: true, origin: m.origin}
		for _, n := range modelNames {
			if m.rnd.IntN(2) == 0 {
				f.names = append(f.names, n)
			}
		}
		if len(f.names) == 0 {
			f.names = []string{m.pick(modelNames)}
		}
		what = "written"
	case 2:
		if !f.exists || f.broken || len(f.names) == 0 {
			return
		}
		n := m.pick(modelNames)
		names := append(slices.Clone(f.names), n)
		if slices.Contains(f.names, n) {
			names = slices.DeleteFunc(slices.Clone(f.names), func(x string) bool { return x == n })
		}
		if len(names) == 0 {
			return
		}
		slices.Sort(names)
		f.names = names
		what = "edited"
	case 3:
		f.exists, f.broken = true, true
		what = "broken"
	case 4:
		f.exists, f.broken = false, false
		what = "missing"
	case 5:
		if !f.exists {
			return
		}
		f.broken, f.names = false, nil
		what = "emptied"
		modelSeen["emptied"]++
	case 6:
		m.rnd.Shuffle(len(m.list), func(i, j int) { m.list[i], m.list[j] = m.list[j], m.list[i] })
		m.reloadAndSettle(fmt.Sprintf("reordered %v", m.list))
		return
	case 7:
		m.move(slot)
		return
	}
	m.writeSlot(slot)
	m.reloadAndSettle(fmt.Sprintf("%s %s %s", slot, what, f))
}

// move renames slot's file to a free slot; the old path stays listed
// (missing) or is replaced in the list.
func (m *model) move(slot string) {
	var free []string
	for _, s := range modelSlots {
		if !m.files[s].exists && !slices.Contains(m.list, s) {
			free = append(free, s)
		}
	}
	to := m.pick(free)
	if to == "" || !m.loaded(slot) || len(m.files[slot].names) == 0 || !slices.Contains(m.list, slot) {
		return
	}
	if err := os.Rename(m.path(slot), m.path(to)); err != nil {
		m.fail("move: %v", err)
	}
	m.files[to] = &mFile{exists: true, names: m.files[slot].names, origin: m.files[slot].origin}
	m.files[slot] = &mFile{}
	keep := m.rnd.IntN(2) == 0
	if keep {
		m.list = append(m.list, to)
	} else {
		m.list[slices.Index(m.list, slot)] = to
	}
	modelSeen["moved"]++
	m.reloadAndSettle(fmt.Sprintf("moved %s to %s, old path kept listed %v", slot, to, keep))
}

// reloadAndSettle reloads the listed files, as the file watcher does; the
// list itself is in config.json, as an edit of the list would leave it.
func (m *model) reloadAndSettle(step string) {
	if err := m.app.config.Update(func(c *config.Config) { c.KubeconfigPaths = m.paths() }); err != nil {
		m.fail("saving the list: %v", err)
	}
	m.reload()
	m.countDefiners()
	m.settled(step, nil, true)
}

func (m *model) countDefiners() {
	for _, n := range modelNames {
		if _, d := m.firstDefiner(n); d >= 2 {
			modelSeen[fmt.Sprintf("%d files define a name", d)]++
		}
	}
}

func (m *model) removePath() {
	slot := m.pick(m.list)
	if slot == "" || len(m.list) < 2 {
		return
	}
	var forget []string
	for k, id := range m.ids {
		if strings.HasPrefix(k, slot+"/") {
			forget = append(forget, id)
		}
	}
	// Rule 3c: removing the file of the recorded context discards the
	// state when nothing is in doubt, and forgets the context when
	// something is. Where the file of a context not loaded now is unknown
	// (the id memory changed since), either may happen.
	ex := map[string]expect{}
	forgets := map[string]bool{}
	unsure := map[string]bool{}
	for n, p := range m.parked {
		if !m.held[n] || p.target == "" {
			continue
		}
		loaded := slices.Contains(m.loadedIDs(), p.target)
		if !loaded && m.seenEpoch[p.target] != m.memEpoch {
			unsure[n] = true
			ex[n] = expect{discard: len(p.doubt) == 0 && !p.contested, stay: true}
			continue
		}
		if m.slotOf[p.target] != slot {
			continue
		}
		if len(p.doubt) == 0 && !p.contested {
			ex[n] = expect{discard: true}
			modelSeen["discarded by removing its context's file"]++
		} else {
			ex[n] = expect{stay: true}
			forgets[n] = true
			modelSeen["recorded context forgotten at a removal"]++
		}
	}
	if _, err := m.svc.RemoveKubeconfigPath(m.path(slot)); err != nil {
		m.fail("remove %s: %v", slot, err)
	}
	m.list = slices.DeleteFunc(m.list, func(s string) bool { return s == slot })
	for _, id := range forget {
		o := m.ownOf(id)
		o.ro, o.dn, o.prom, o.fwd = nil, "", "", map[string]bool{}
		o.ns = ""
		delete(m.connected, id)
	}
	m.observe()
	for n := range forgets {
		m.parked[n].target = ""
	}
	for n := range unsure {
		if rec, ok := m.app.config.Held(n); ok && rec.ID == "" {
			m.parked[n].target = ""
		}
	}
	before := len(m.parked)
	m.settled("removed "+slot+" in the app", ex, true)
	if len(m.parked) < before {
		modelSeen["parked state left at a removal"]++
	}
}

func (m *model) addPath() {
	var free []string
	for _, s := range modelSlots {
		if !slices.Contains(m.list, s) {
			free = append(free, s)
		}
	}
	slot := m.pick(free)
	if slot == "" {
		return
	}
	f := m.files[slot]
	m.origin++
	*f = mFile{exists: true, origin: m.origin, names: []string{m.pick(modelNames)}}
	m.writeSlot(slot)
	if _, err := m.svc.AddKubeconfigPath(m.path(slot)); err != nil {
		m.fail("add %s: %v", slot, err)
	}
	m.list = append(m.list, slot)
	m.observe()
	m.settled("added "+slot+" "+f.String(), nil, true)
}

func (m *model) userWrite() {
	id := m.pick(m.loadedIDs())
	if id == "" {
		return
	}
	o := m.ownOf(id)
	var what string
	switch m.rnd.IntN(9) {
	case 0:
		var v *bool
		if m.rnd.IntN(3) > 0 {
			v = new(m.rnd.IntN(2) == 0)
		}
		if err := m.cs.UpdateClusterSettings(id, config.ClusterSettingsPatch{ReadOnly: config.Optional[bool]{Set: true, Value: v}}); err != nil {
			m.fail("ro: %v", err)
		}
		o.ro = v
		what = "ro=" + fmtBool(v)
	case 1:
		v := m.marker("dn")
		if err := m.cs.UpdateClusterSettings(id, config.ClusterSettingsPatch{DisplayName: config.Optional[string]{Set: true, Value: &v}}); err != nil {
			m.fail("dn: %v", err)
		}
		o.dn = v
		what = "dn=" + v
	case 2:
		if m.connected[id] {
			return
		}
		v := "http://" + m.marker("p") + ".invalid"
		if err := m.app.config.Update(func(c *config.Config) {
			if c.Metrics == nil {
				c.Metrics = map[string]*config.MetricsConfig{}
			}
			c.Metrics[id] = &config.MetricsConfig{PrometheusURL: v}
		}); err != nil {
			m.fail("prom: %v", err)
		}
		o.prom = v
		what = "prom=" + v
	case 3:
		v := m.marker("u")
		on := m.rnd.IntN(2) == 0
		if err := m.pf.SaveForward(id, config.SavedPortForward{ID: v, Namespace: "db", Resource: "svc", TargetKind: "Service", TargetName: "pg", LocalPort: 6000 + m.k, RemotePort: 5432, Enabled: on}); err != nil {
			m.fail("forward: %v", err)
		}
		o.fwd[v] = on
		m.allowFwd[id+"/"+v] = on
		what = fmt.Sprintf("fwd %s %v", v, on)
	case 4:
		f := m.pick(slices.Sorted(maps.Keys(o.fwd)))
		if f == "" {
			return
		}
		on := !o.fwd[f]
		if err := m.pf.SetForwardEnabled(id, f, on); err != nil {
			m.fail("forward toggle: %v", err)
		}
		o.fwd[f] = on
		m.allowFwd[id+"/"+f] = on
		what = fmt.Sprintf("fwd %s %v", f, on)
	case 5:
		v := m.marker("ns")
		if err := m.svc.SwitchNamespace(id, v); err != nil {
			m.fail("namespace: %v", err)
		}
		o.ns = v
		what = "ns=" + v
	case 6:
		if err := m.svc.Connect(id); err != nil {
			m.fail("connect: %v", err)
		}
		m.connected[id] = true
		m.allowConn[id] = true
		if err := m.app.SetLastActiveContext(id); err != nil {
			m.fail("last active: %v", err)
		}
		what = "connect"
	case 7:
		if err := m.cs.SetStartupBehavior("specific", id); err != nil {
			m.fail("startup: %v", err)
		}
		m.allowStartup[id] = true
		what = "startup"
	case 8:
		if err := m.cs.UpdateClusterSettings(id, config.ClusterSettingsPatch{ReadOnly: config.Optional[bool]{Set: true}, DisplayName: config.Optional[string]{Set: true}}); err != nil {
			m.fail("reset: %v", err)
		}
		o.ro, o.dn = nil, ""
		what = "reset"
	}
	m.settled(fmt.Sprintf("write %s (%s) %s", id, m.name[id], what), nil, false)
}

func (m *model) apply() {
	n := m.pick(m.parkedNames())
	if n == "" {
		return
	}
	var targets []string
	for _, id := range m.loadedIDs() {
		if m.name[id] == n {
			targets = append(targets, id)
		}
	}
	id := m.pick(targets)
	if id == "" {
		return
	}
	if err := m.svc.ApplyParkedState(n, id); err != nil {
		m.fail("apply %s to %s: %v", n, id, err)
	}
	modelSeen["applied"]++
	m.settled(fmt.Sprintf("apply %s to %s", n, id), map[string]expect{n: {merge: id}}, false)
}

func (m *model) discard() {
	n := m.pick(m.parkedNames())
	if n == "" {
		return
	}
	if err := m.svc.DiscardParkedState(n); err != nil {
		m.fail("discard %s: %v", n, err)
	}
	modelSeen["discarded by the user"]++
	m.settled("discard "+n, map[string]expect{n: {discard: true}}, false)
}

// restart stops and starts again, sometimes after losing the id memory,
// putting an older one back, an older build writing state by name, or one
// state file losing the writes of the step before (a crash).
func (m *model) restart() {
	cfgPath := filepath.Join(xdg.ConfigHome, "klados", "config.json")
	sessPath := filepath.Join(xdg.StateHome, "klados", "session.json")
	switch m.rnd.IntN(6) {
	case 0:
		m.crash(cfgPath, sessPath)
		return
	case 1:
		m.stop()
		m.editJSON(cfgPath, func(doc map[string]any) {
			if old, ok := doc["knownContexts"]; ok {
				data, _ := json.Marshal(old)
				m.memories = append(m.memories, data)
			}
			delete(doc, "knownContexts")
		})
		modelSeen["id memory lost"]++
		m.memEpoch++
		m.start()
		m.settled("restart, the id memory lost", nil, true)
	case 2:
		if len(m.memories) == 0 {
			break
		}
		m.stop()
		old := m.memories[m.rnd.IntN(len(m.memories))]
		m.editJSON(cfgPath, func(doc map[string]any) { doc["knownContexts"] = json.RawMessage(old) })
		modelSeen["id memory restored"]++
		m.memEpoch++
		m.start()
		m.settled("restart, an older id memory", nil, true)
	case 3:
		m.stop()
		m.stray(cfgPath, sessPath)
		return
	}
	m.stop()
	m.start()
	m.settled("restart", nil, true)
}

func (m *model) editJSON(path string, edit func(map[string]any)) {
	data, err := os.ReadFile(path)
	if err != nil {
		m.fail("read %s: %v", path, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		m.fail("parse %s: %v", path, err)
	}
	edit(doc)
	out, _ := json.Marshal(doc)
	if err := os.WriteFile(path, out, 0o600); err != nil {
		m.fail("write %s: %v", path, err)
	}
}

// stray is what an older build writes: state by name.
func (m *model) stray(cfgPath, sessPath string) {
	n := m.pick(modelNames)
	// Held when a loaded file defines the name, for that file's context. A
	// failed file before it (any, when none defines it) might be known to
	// the id memory and change that: such a write is not generated unless
	// the name is held already (its record stays).
	first, _ := m.firstDefiner(n)
	alreadyHeld := m.held[n]
	if !alreadyHeld {
		for _, s := range m.list {
			if s == first {
				break
			}
			if f := m.files[s]; !f.exists || f.broken || len(f.names) == 0 {
				m.start()
				m.settled("restart", nil, true)
				return
			}
		}
	}
	p := m.parked[n]
	if p == nil {
		p = &mParked{superseded: map[string]bool{}}
	}
	dn := m.marker("dn")
	ro := m.rnd.IntN(2) == 0
	m.editJSON(cfgPath, func(doc map[string]any) {
		cl, _ := doc["clusters"].(map[string]any)
		if cl == nil {
			cl = map[string]any{}
		}
		cl[n] = map[string]any{"displayName": dn, "readOnly": ro}
		doc["clusters"] = cl
	})
	ns := ""
	if m.rnd.IntN(2) == 0 {
		ns = m.marker("ns")
		m.editJSON(sessPath, func(doc map[string]any) {
			a, _ := doc["activeNamespaces"].(map[string]any)
			if a == nil {
				a = map[string]any{}
			}
			a[n] = ns
			doc["activeNamespaces"] = a
		})
	}
	// Parked under the name: the new value wins, the earlier fills; read-
	// only is the more protective, an unset earlier one resolving to the
	// global setting.
	if p.dn != "" {
		p.superseded[p.dn] = true
	}
	p.dn = dn
	if !ro && ((p.ro != nil && *p.ro) || (p.roSet && p.ro == nil && m.global)) {
		ro = true
	}
	p.ro, p.roSet, p.cfgParked = new(ro), true, true
	if ns != "" {
		if p.ns != "" {
			p.superseded[p.ns] = true
		}
		p.ns, p.sessParked = ns, true
	}
	m.parked[n] = p
	modelSeen["stray name-keyed state"]++
	m.start()
	if !alreadyHeld && first != "" {
		m.held[n] = true
		p.target, p.doubt, p.contested = m.ids[first+"/"+n], nil, false
	}
	m.dropSuperseded(p)
	m.settled("restart after an older build wrote "+n+" by name", nil, true)
}

// dropSuperseded forgets values an older build's write replaced.
func (m *model) dropSuperseded(p *mParked) {
	for v := range p.superseded {
		if len(m.where()[v]) > 0 {
			m.fail("a superseded value %s is still stored", v)
		}
	}
	p.superseded = map[string]bool{}
}

// crash runs a load, then puts one state file back as it was before it
// (all its writes of the step lost) and starts again: the step and the
// restart are checked as one.
func (m *model) crash(cfgPath, sessPath string) {
	// What the steps before wrote is on disk (session saves are debounced).
	if err := m.app.session.Save(); err != nil {
		m.fail("saving the session: %v", err)
	}
	cfgBefore, _ := os.ReadFile(cfgPath)
	sessBefore, _ := os.ReadFile(sessPath)
	slot := m.pick(m.list)
	f := m.files[slot]
	switch m.rnd.IntN(3) {
	case 0:
		f.exists, f.broken = true, true
	case 1:
		m.origin++
		*f = mFile{exists: true, origin: m.origin, names: []string{m.pick(modelNames)}}
	default:
		f.exists, f.broken = false, false
	}
	m.writeSlot(slot)
	m.reload()
	m.stop()
	dropped := "config.json"
	if m.rnd.IntN(2) == 0 {
		dropped = "session.json"
		_ = os.WriteFile(sessPath, sessBefore, 0o600)
	} else {
		_ = os.WriteFile(cfgPath, cfgBefore, 0o600)
		m.memEpoch++
	}
	// A crash undoes nothing the user wrote: no user write ran in the step.
	modelSeen["crash"]++
	m.start()
	m.settled(fmt.Sprintf("crash after %s %s, %s lost", slot, f, dropped), nil, true)
}

func runModel(t *testing.T, seed uint64, steps int) {
	m := &model{
		t:            t,
		rnd:          rand.New(rand.NewPCG(seed, seed^0x5bd1e995)),
		dir:          t.TempDir(),
		own:          map[string]*mOwn{},
		parked:       map[string]*mParked{},
		held:         map[string]bool{},
		name:         map[string]string{},
		everDefined:  map[string]map[string]bool{},
		allowFwd:     map[string]bool{},
		allowConn:    map[string]bool{},
		allowStartup: map[string]bool{},
		slotOf:       map[string]string{},
		seenEpoch:    map[string]int{},
	}
	t.Setenv("KUBECONFIG", writeFile(t, m.dir, "u.yaml", multiContextKubeconfig("https://u.invalid:6443", "u0")))
	m.initial()
	for range steps {
		m.step()
	}
	m.stop()
}

func TestContextStateModel(t *testing.T) {
	if *modelSeed != 0 {
		runModel(t, *modelSeed, 24)
		return
	}
	seeds := slices.Clone(modelRegressionSeeds)
	for i := range uint64(*modelRuns) {
		seeds = append(seeds, *modelFrom+i)
	}
	for _, seed := range seeds {
		if !t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) { runModel(t, seed, 24) }) {
			t.Logf("rerun with -model.seed=%d", seed)
			return
		}
	}
	t.Logf("reached: %v", modelSeen)
	if *modelRuns >= 200 {
		for _, what := range []string{"held at the migration", "hold ended by merging", "merged", "applied", "discarded by the user", "crash", "stray name-keyed state", "moved", "guarded by a held name only", "contested", "doubt resolved", "recorded context forgotten at a removal"} {
			if modelSeen[what] == 0 {
				t.Errorf("no sequence reached %q", what)
			}
		}
	}
}
