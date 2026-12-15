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

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/session"
)

// A randomized model check of context state across kubeconfig changes,
// restarts, writes, path removal and downgrades: the real services against a
// small reference of what they must do, and of what the old name-keyed build
// showed while a name is held. Seeded and deterministic; -model.runs sets
// how many sequences run (more for a long check), and the seeds a run found
// failing stay in modelRegressionSeeds.

var modelRuns = flag.Int("model.runs", 300, "random sequences of the context-state model check")

// Seeds that failed against the code before the third review's fixes
// (one held list per file, R1; removal keeping held state, R2; the empty
// file rule, R3; the id's entry winning at release, S-c).
var modelRegressionSeeds = []uint64{1, 4, 12, 22, 59, 62, 71, 94}

// modelSeen counts what the sequences reached, so that a run that never
// holds, releases or attaches anything fails instead of passing vacuously.
var modelSeen = map[string]int{}

var (
	modelFiles = []string{"f0", "f1", "f2"}
	modelNames = []string{"n0", "n1", "n2"}
)

// mEntry is the state kept under one key: cluster read-only, the saved
// forward's enabled flag, the active namespace. nil: no entry.
type mEntry struct {
	ro, fwd *bool
	ns      *string
}

func (e mEntry) empty() bool { return e.ro == nil && e.fwd == nil && e.ns == nil }

func (e mEntry) String() string {
	f := func(b *bool) string {
		if b == nil {
			return "-"
		}
		return fmt.Sprint(*b)
	}
	ns := "-"
	if e.ns != nil {
		ns = *e.ns
	}
	return fmt.Sprintf("{ro:%s fwd:%s ns:%s}", f(e.ro), f(e.fwd), ns)
}

// mFile is a kubeconfig file: absent, empty, broken, or the names it
// defines.
type mFile struct {
	present, empty, broken bool
	names                  []string
}

type model struct {
	t       *testing.T
	rng     *rand.Rand
	dir     string
	files   map[string]mFile
	listed  []string
	byKey   map[string]mEntry // stored state: ids and held names
	legacy  map[string]mEntry
	legacyS map[string]bool // legacy startup cluster marks
	held    map[string]bool
	startup string
	old     map[string]mEntry // the old build's state, by name
	ids     map[[2]string]string
	// everHad: files listed and loaded with contexts since the id memory
	// last started over; wasFailed: files missing or broken at the previous
	// load of this process. An empty file outside both is just empty.
	// prevFailed: wasFailed as it was before the current load.
	everHad, wasFailed, prevFailed map[string]bool
	app                            *AppService
	svc                            *ClusterService
	cfgSvc                         *ConfigService
	pf                             *portforward.Manager
	log                            []string
}

func (m *model) path(f string) string { return filepath.Join(m.dir, f+".yaml") }

func (m *model) writeFileState(f string) {
	p := m.path(f)
	s := m.files[f]
	switch {
	case !s.present:
		_ = os.Remove(p)
	case s.empty:
		testza.AssertNoError(m.t, os.WriteFile(p, nil, 0o600))
	case s.broken:
		testza.AssertNoError(m.t, os.WriteFile(p, []byte("apiVersion: v1\nclusters: [::: oops\n"), 0o600))
	default:
		var b strings.Builder
		b.WriteString("apiVersion: v1\nkind: Config\nclusters:\n")
		for _, n := range s.names {
			fmt.Fprintf(&b, "- name: %s\n  cluster: {server: \"https://%s-%s.invalid:6443\"}\n", n, f, n)
		}
		b.WriteString("users:\n- name: u\n  user: {token: tok}\ncontexts:\n")
		for _, n := range s.names {
			fmt.Fprintf(&b, "- name: %s\n  context: {cluster: %s, user: u}\n", n, n)
		}
		if len(s.names) == 0 {
			b.Reset()
			b.WriteString("apiVersion: v1\nkind: Config\nusers:\n- name: u\n  user: {token: tok}\n")
		}
		testza.AssertNoError(m.t, os.WriteFile(p, []byte(b.String()), 0o600))
	}
}

func (m *model) loaded(f string) bool {
	s := m.files[f]
	return s.present && !s.broken
}

// firstDefiner is the file whose context a name meant before ids: the first
// listed file that loads and defines it.
func (m *model) firstDefiner(n string) string {
	for _, f := range m.listed {
		if m.loaded(f) && slices.Contains(m.files[f].names, n) {
			return f
		}
	}
	return ""
}

func (m *model) definers(n string) int {
	c := 0
	for _, f := range m.listed {
		if m.loaded(f) && slices.Contains(m.files[f].names, n) {
			c++
		}
	}
	return c
}

// failed is the set of listed files that may define any name: missing and
// broken ones, as the model knows; whether an empty file counts (a rewrite
// in progress) is the Manager's call, checked against the file state.
func (m *model) failed() map[string]bool {
	out := map[string]bool{}
	for _, fs := range m.app.clusterMgr.Blockers("no-such-context") {
		f := strings.TrimSuffix(filepath.Base(fs.Path), ".yaml")
		s := m.files[f]
		if s.present && !s.broken && !s.empty {
			m.t.Fatalf("%s: %s counts as failed but loads with content", m.trace(), f)
		}
		if s.empty && !m.everHad[f] && !m.prevFailed[f] {
			m.t.Fatalf("%s: %s is just empty and counts as failed", m.trace(), f)
		}
		out[f] = true
	}
	for _, f := range m.listed {
		if s := m.files[f]; !s.present || s.broken {
			if !out[f] {
				m.t.Fatalf("%s: %s is missing or broken and does not count as failed", m.trace(), f)
			}
		}
	}
	return out
}

func (m *model) blocked(n string) bool {
	failed := m.failed()
	fd := m.firstDefiner(n)
	for _, f := range m.listed {
		if f == fd {
			return false
		}
		if failed[f] {
			return true
		}
	}
	return false
}

func (m *model) id(f, n string) string {
	id, ok := m.ids[[2]string{f, n}]
	if !ok {
		m.t.Fatalf("%s: no id learned for %s/%s", m.trace(), f, n)
	}
	return id
}

// learnIDs records the id of every loaded context and checks that ids are
// unique and never change for a (file, name).
func (m *model) learnIDs() {
	seen := map[cluster.ContextID]string{}
	for _, kc := range m.app.clusterMgr.ListContexts() {
		f := strings.TrimSuffix(filepath.Base(kc.SourcePath), ".yaml")
		if f == "anchor" {
			continue
		}
		key := [2]string{f, kc.Name}
		if other, dup := seen[kc.ID]; dup {
			m.t.Fatalf("%s: %s and %s share id %s", m.trace(), other, f+"/"+kc.Name, kc.ID)
		}
		seen[kc.ID] = f + "/" + kc.Name
		if prev, ok := m.ids[key]; ok && prev != string(kc.ID) {
			m.t.Fatalf("%s: %s/%s changed id %s -> %s", m.trace(), f, kc.Name, prev, kc.ID)
		}
		m.ids[key] = string(kc.ID)
		if kc.Status != cluster.StatusDisconnected {
			m.t.Fatalf("%s: %s/%s is connected", m.trace(), f, kc.Name)
		}
	}
}

func (m *model) trace() string { return strings.Join(m.log, " | ") }

// loaded records, after a load, what the next load's empty-file rule
// depends on.
func (m *model) afterLoad() {
	m.prevFailed = m.wasFailed
	m.failed()
	m.wasFailed = map[string]bool{}
	for _, f := range m.listed {
		s := m.files[f]
		if !s.present || s.broken {
			m.wasFailed[f] = true
		}
		if m.loaded(f) && len(s.names) > 0 {
			m.everHad[f] = true
		}
	}
}

func (m *model) start() {
	m.wasFailed = map[string]bool{}
	app, svc := startApp(m.t)
	m.app, m.svc = app, svc
	m.cfgSvc = NewConfigService(app.ctx, app.config)
	m.cfgSvc.SetAppService(app)
	m.pf = portforward.NewManager(app.clusterMgr, app.config, func(string, any) {}, app.ctx)
	m.learnIDs()
	m.afterLoad()
}

func (m *model) reload() {
	m.app.clusterMgr.ReloadKubeconfigs(slices.Collect(func(yield func(string) bool) {
		for _, f := range m.listed {
			if !yield(m.path(f)) {
				return
			}
		}
	}))
	m.afterLoad()
}

func setField(e *mEntry, field string, v any) {
	switch field {
	case "ro":
		b := v.(bool)
		e.ro = &b
	case "fwd":
		b := v.(bool)
		e.fwd = &b
	case "ns":
		s := v.(string)
		e.ns = &s
	}
}

func getField(e mEntry, field string) any {
	switch field {
	case "ro":
		if e.ro != nil {
			return *e.ro
		}
	case "fwd":
		if e.fwd != nil {
			return *e.fwd
		}
	case "ns":
		if e.ns != nil {
			return *e.ns
		}
	}
	return nil
}

func clearField(e *mEntry, field string) {
	switch field {
	case "ro":
		e.ro = nil
	case "fwd":
		e.fwd = nil
	case "ns":
		e.ns = nil
	}
}

var modelFields = []string{"ro", "fwd", "ns"}

// migrate is the reference migration of name-keyed state at a start over
// files from before ids (the first start, and after a downgrade).
func (m *model) migrate(stored map[string]mEntry) {
	loadedID := map[string]bool{}
	for k, id := range m.ids {
		if m.loaded(k[0]) && slices.Contains(m.files[k[0]].names, k[1]) && slices.Contains(m.listed, k[0]) {
			loadedID[id] = true
		}
	}
	m.byKey = map[string]mEntry{}
	held := map[string]bool{}
	// Id keys of loaded contexts first: they stay, and a name moving onto
	// one of them yields to it.
	for _, field := range modelFields {
		for k, e := range stored {
			if v := getField(e, field); v != nil && loadedID[k] {
				x := m.byKey[k]
				setField(&x, field, v)
				m.byKey[k] = x
			}
		}
		for _, k := range slices.Sorted(maps.Keys(stored)) {
			v := getField(stored[k], field)
			if v == nil || loadedID[k] {
				continue
			}
			fd := m.firstDefiner(k)
			switch {
			case fd == "":
				m.toLegacy(k, field, v)
			case m.blocked(k):
				held[k] = true
				x := m.byKey[k]
				setField(&x, field, v)
				m.byKey[k] = x
			default:
				id := m.id(fd, k)
				if getField(m.byKey[id], field) != nil {
					m.toLegacy(k, field, v)
					continue
				}
				x := m.byKey[id]
				setField(&x, field, v)
				m.byKey[id] = x
			}
		}
	}
	if s := m.startup; s != "" && !loadedID[s] {
		switch fd := m.firstDefiner(s); {
		case fd == "":
			m.legacyS[s] = true
			m.startup = ""
		case m.blocked(s):
			held[s] = true
		default:
			m.startup = m.id(fd, s)
		}
	}
	m.held = held
	if len(held) > 0 {
		modelSeen["held at a migration"]++
	}
}

func (m *model) toLegacy(n, field string, v any) {
	x := m.legacy[n]
	setField(&x, field, v)
	m.legacy[n] = x
}

// settle is the reference of what follows every load: held names nothing
// blocks any more move to their context (the held entry wins) or to legacy
// state; legacy state attaches to the one context of its name, never
// enabling a forward or setting the startup cluster.
func (m *model) settle() {
	for _, n := range slices.Sorted(maps.Keys(m.held)) {
		if m.blocked(n) {
			continue
		}
		delete(m.held, n)
		e := m.byKey[n]
		delete(m.byKey, n)
		fd := m.firstDefiner(n)
		modelSeen["hold ended"]++
		if fd == "" {
			modelSeen["hold ended in legacy state"]++
			for _, field := range modelFields {
				if v := getField(e, field); v != nil {
					m.toLegacy(n, field, v)
				}
			}
			if m.startup == n {
				m.legacyS[n] = true
				m.startup = ""
			}
			continue
		}
		id := m.id(fd, n)
		x := m.byKey[id]
		for _, field := range modelFields {
			if v := getField(e, field); v != nil {
				if old := getField(x, field); old != nil {
					m.toLegacy(n, field, old)
					modelSeen["held entry won over the id's"]++
				}
				setField(&x, field, v)
			}
		}
		if !x.empty() {
			m.byKey[id] = x
		}
		if m.startup == n {
			m.startup = id
		}
	}
	for _, n := range slices.Sorted(maps.Keys(m.legacy)) {
		fd := m.firstDefiner(n)
		if fd == "" || m.definers(n) != 1 || m.blocked(n) {
			continue
		}
		id := m.id(fd, n)
		e, x := m.legacy[n], m.byKey[id]
		for _, field := range modelFields {
			v := getField(e, field)
			if v == nil || getField(x, field) != nil {
				continue
			}
			if field == "fwd" {
				v = false
			}
			setField(&x, field, v)
			clearField(&e, field)
			modelSeen["legacy state attached"]++
		}
		if !x.empty() {
			m.byKey[id] = x
		}
		if e.empty() {
			delete(m.legacy, n)
		} else {
			m.legacy[n] = e
		}
	}
	for _, n := range slices.Sorted(maps.Keys(m.legacyS)) {
		if fd := m.firstDefiner(n); fd != "" && m.definers(n) == 1 && !m.blocked(n) {
			delete(m.legacyS, n)
		}
	}
}

// stateKey is where a write for ref (a name, or an id of the loaded context
// c) lands: the held name while it means the context, else the id.
func (m *model) stateKey(n, f string) string {
	if m.held[n] && m.firstDefiner(n) == f {
		return n
	}
	return m.id(f, n)
}

// check compares the real files' state with the reference, and the held
// names' effective state with the old build's.
func (m *model) check() {
	m.t.Helper()
	m.learnIDs()
	real := map[string]mEntry{}
	realLegacy := map[string]mEntry{}
	realLegacyS := map[string]bool{}
	var startup string
	var held []string
	m.app.config.Read(func(c *config.Config) {
		for k, p := range c.Clusters {
			if p != nil && p.ReadOnly != nil {
				x := real[k]
				setField(&x, "ro", *p.ReadOnly)
				real[k] = x
			}
		}
		for k, fwds := range c.PortForwards {
			if len(fwds) > 0 {
				x := real[k]
				setField(&x, "fwd", fwds[0].Enabled)
				real[k] = x
			}
		}
		for n, l := range c.LegacyContexts {
			if l == nil {
				continue
			}
			x := realLegacy[n]
			if len(l.Cluster) > 0 {
				var p config.ClusterPrefs
				testza.AssertNoError(m.t, json.Unmarshal(l.Cluster, &p))
				if p.ReadOnly != nil {
					setField(&x, "ro", *p.ReadOnly)
				}
			}
			if len(l.PortForwards) > 0 {
				var f []config.SavedPortForward
				testza.AssertNoError(m.t, json.Unmarshal(l.PortForwards, &f))
				setField(&x, "fwd", f[0].Enabled)
			}
			if !x.empty() {
				realLegacy[n] = x
			}
			if l.StartupCluster {
				realLegacyS[n] = true
			}
		}
		startup = c.StartupCluster
		held = slices.Clone(c.HeldContextNames)
	})
	m.app.session.Read(func(s *session.Session) {
		for k, ns := range s.ActiveNamespaces {
			x := real[k]
			setField(&x, "ns", ns)
			real[k] = x
		}
		for n, l := range s.LegacyContexts {
			if l != nil && len(l.ActiveNamespace) > 0 {
				var ns string
				testza.AssertNoError(m.t, json.Unmarshal(l.ActiveNamespace, &ns))
				x := realLegacy[n]
				setField(&x, "ns", ns)
				realLegacy[n] = x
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
	if show(real) != show(m.byKey) {
		m.t.Fatalf("%s\nstored state:\n  real  %s\n  model %s", m.trace(), show(real), show(m.byKey))
	}
	if show(realLegacy) != show(m.legacy) {
		m.t.Fatalf("%s\nlegacy state:\n  real  %s\n  model %s", m.trace(), show(realLegacy), show(m.legacy))
	}
	if fmt.Sprint(slices.Sorted(maps.Keys(realLegacyS))) != fmt.Sprint(slices.Sorted(maps.Keys(m.legacyS))) {
		m.t.Fatalf("%s\nlegacy startup: real %v model %v", m.trace(), realLegacyS, m.legacyS)
	}
	slices.Sort(held)
	if fmt.Sprint(held) != fmt.Sprint(slices.Sorted(maps.Keys(m.held))) {
		m.t.Fatalf("%s\nheld: real %v model %v", m.trace(), held, slices.Sorted(maps.Keys(m.held)))
	}
	if startup != m.startup {
		m.t.Fatalf("%s\nstartup cluster: real %q model %q", m.trace(), startup, m.startup)
	}

	// While a name is held, its context shows what the old build showed for
	// the name, and is never less protective.
	for n := range m.held {
		if m.firstDefiner(n) == "" {
			continue
		}
		old := m.old[n]
		ro := m.cfgSvc.GetResolvedPrefs(n).ReadOnly
		if old.ro != nil && *old.ro && !ro {
			m.t.Fatalf("%s\n%s is held and read-only in the old build, but not here", m.trace(), n)
		}
		var fwd *bool
		if saved := m.pf.ListSavedForwards(n); len(saved) > 0 {
			fwd = &saved[0].Enabled
		}
		ns := m.svc.GetActiveNamespace(n)
		got := mEntry{fwd: fwd}
		if prefs := m.cfgSvc.GetClusterPrefs(n); prefs != nil && prefs.ReadOnly != nil {
			got.ro = prefs.ReadOnly
		}
		if ns != "" {
			got.ns = &ns
		}
		if got.String() != old.String() {
			m.t.Fatalf("%s\n%s is held: shows %s, the old build %s", m.trace(), n, got, old)
		}
	}
}

func (m *model) writeOld(n, field string, v any) {
	x := m.old[n]
	setField(&x, field, v)
	m.old[n] = x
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
		return mFile{present: true, names: names}
	}
}

func (m *model) randValue(field string) any {
	if field == "ns" {
		return fmt.Sprint("ns-", m.rng.IntN(4))
	}
	return m.rng.IntN(2) == 0
}

// write performs a per-cluster write through the real services.
func (m *model) write(ref, field string, v any) error {
	switch field {
	case "ro":
		b := v.(bool)
		return m.cfgSvc.UpdateClusterSettings(ref, config.ClusterSettingsPatch{ReadOnly: config.Optional[bool]{Set: true, Value: &b}})
	case "fwd":
		return m.pf.SaveForward(ref, config.SavedPortForward{ID: "pf", Namespace: "db", Resource: "svc", TargetKind: "Service", TargetName: "pg", LocalPort: 5432, RemotePort: 5432, Enabled: v.(bool)})
	default:
		return m.svc.SwitchNamespace(ref, v.(string))
	}
}

func (m *model) step() {
	switch r := m.rng.IntN(20); {
	case r < 5:
		f := modelFiles[m.rng.IntN(len(modelFiles))]
		m.files[f] = m.randFile()
		m.writeFileState(f)
		m.log = append(m.log, fmt.Sprintf("file %s=%+v", f, m.files[f]))
		m.reload()
		m.learnIDs()
		m.settle()
	case r < 6:
		m.rng.Shuffle(len(m.listed), func(i, j int) { m.listed[i], m.listed[j] = m.listed[j], m.listed[i] })
		m.log = append(m.log, fmt.Sprint("order ", m.listed))
		paths := make([]string, len(m.listed))
		for i, f := range m.listed {
			paths[i] = m.path(f)
		}
		testza.AssertNoError(m.t, m.app.config.Update(func(c *config.Config) { c.KubeconfigPaths = paths }))
		m.reload()
		m.learnIDs()
		m.settle()
	case r < 7:
		if len(m.listed) == 0 {
			return
		}
		f := m.listed[m.rng.IntN(len(m.listed))]
		m.log = append(m.log, "remove "+f)
		if m.loaded(f) {
			for _, n := range m.files[f].names {
				id := m.id(f, n)
				delete(m.byKey, id)
				if m.startup == id {
					m.startup = ""
				}
				if m.firstDefiner(n) == f {
					delete(m.old, n)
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
		}
		m.listed = slices.DeleteFunc(m.listed, func(x string) bool { return x == f })
		delete(m.everHad, f)
		_, err := m.svc.RemoveKubeconfigPath(m.path(f))
		testza.AssertNoError(m.t, err)
		m.afterLoad()
		m.learnIDs()
		m.settle()
	case r < 8:
		var unlisted []string
		for _, f := range modelFiles {
			if !slices.Contains(m.listed, f) && m.loaded(f) && !m.files[f].empty && len(m.files[f].names) > 0 {
				unlisted = append(unlisted, f)
			}
		}
		if len(unlisted) == 0 {
			return
		}
		f := unlisted[m.rng.IntN(len(unlisted))]
		m.log = append(m.log, "add "+f)
		m.listed = append(m.listed, f)
		_, err := m.svc.AddKubeconfigPath(m.path(f))
		testza.AssertNoError(m.t, err)
		m.afterLoad()
		m.learnIDs()
		m.settle()
	case r < 9:
		m.log = append(m.log, "restart")
		testza.AssertNoError(m.t, m.app.session.Close())
		m.start()
		m.settle()
	case r < 10:
		m.downgrade()
	case r < 16:
		n := modelNames[m.rng.IntN(len(modelNames))]
		field := modelFields[m.rng.IntN(len(modelFields))]
		v := m.randValue(field)
		fd := m.firstDefiner(n)
		if fd == "" && !m.held[n] {
			return
		}
		m.log = append(m.log, fmt.Sprintf("write %s.%s=%v by name", n, field, v))
		if m.held[n] {
			modelSeen["write to a held name"]++
		}
		testza.AssertNoError(m.t, m.write(n, field, v), m.trace())
		key := n
		if fd != "" {
			key = m.stateKey(n, fd)
		}
		x := m.byKey[key]
		setField(&x, field, v)
		m.byKey[key] = x
		m.writeOld(n, field, v)
	default:
		var ctxs [][2]string
		for _, f := range m.listed {
			if m.loaded(f) {
				for _, n := range m.files[f].names {
					ctxs = append(ctxs, [2]string{f, n})
				}
			}
		}
		if len(ctxs) == 0 {
			return
		}
		c := ctxs[m.rng.IntN(len(ctxs))]
		field := modelFields[m.rng.IntN(len(modelFields))]
		v := m.randValue(field)
		if m.rng.IntN(4) == 0 {
			m.log = append(m.log, fmt.Sprintf("startup %s/%s", c[0], c[1]))
			testza.AssertNoError(m.t, m.cfgSvc.SetStartupBehavior("specific", m.id(c[0], c[1])))
			m.startup = m.stateKey(c[1], c[0])
			return
		}
		m.log = append(m.log, fmt.Sprintf("write %s/%s.%s=%v by id", c[0], c[1], field, v))
		testza.AssertNoError(m.t, m.write(m.id(c[0], c[1]), field, v), m.trace())
		key := m.stateKey(c[1], c[0])
		x := m.byKey[key]
		setField(&x, field, v)
		m.byKey[key] = x
		if m.firstDefiner(c[1]) == c[0] {
			m.writeOld(c[1], field, v)
		}
	}
}

// downgrade runs "an older build": it drops what it does not know
// (schemaVersion, the id memory, legacy state, the held list) and writes by
// name, then this build starts over the files again.
func (m *model) downgrade() {
	n := modelNames[m.rng.IntN(len(modelNames))]
	field := modelFields[m.rng.IntN(len(modelFields))]
	v := m.randValue(field)
	m.log = append(m.log, fmt.Sprintf("downgrade, old build writes %s.%s=%v", n, field, v))
	modelSeen["downgrade"]++
	testza.AssertNoError(m.t, m.app.session.Close())
	cfgPath := filepath.Join(xdg.ConfigHome, "klados", "config.json")
	sessPath := filepath.Join(xdg.StateHome, "klados", "session.json")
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
	rewrite(cfgPath, func(doc map[string]any) {
		switch field {
		case "ro":
			c, _ := sub(doc, "clusters")[n].(map[string]any)
			if c == nil {
				c = map[string]any{}
			}
			c["readOnly"] = v
			sub(doc, "clusters")[n] = c
		case "fwd":
			sub(doc, "portForwards")[n] = []any{map[string]any{"id": "pf", "namespace": "db", "resource": "svc", "targetKind": "Service", "targetName": "pg", "localPort": 5432, "remotePort": 5432, "enabled": v}}
		}
	})
	rewrite(sessPath, func(doc map[string]any) {
		if field == "ns" {
			sub(doc, "activeNamespaces")[n] = v
		}
	})

	// The old build showed, by name, what is stored under each name.
	stored := maps.Clone(m.byKey)
	x := stored[n]
	setField(&x, field, v)
	stored[n] = x
	m.old = map[string]mEntry{}
	for k, e := range stored {
		if slices.Contains(modelNames, k) {
			m.old[k] = e
		}
	}
	m.legacy = map[string]mEntry{}
	m.legacyS = map[string]bool{}
	m.everHad = map[string]bool{}

	m.start()
	m.migrate(stored)
	m.settle()
}

func runModel(t *testing.T, seed uint64, steps int) {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "anchor.yaml", multiContextKubeconfig("https://anchor.invalid:6443", "anchor")))
	m := &model{t: t, rng: rng, dir: dir, files: map[string]mFile{}, byKey: map[string]mEntry{}, legacy: map[string]mEntry{}, legacyS: map[string]bool{}, held: map[string]bool{}, old: map[string]mEntry{}, ids: map[[2]string]string{}, everHad: map[string]bool{}}
	for _, f := range modelFiles {
		m.files[f] = m.randFile()
		m.writeFileState(f)
	}
	m.listed = slices.Clone(modelFiles)
	rng.Shuffle(len(m.listed), func(i, j int) { m.listed[i], m.listed[j] = m.listed[j], m.listed[i] })

	// The old build's files: state by name.
	initial := map[string]mEntry{}
	clusters, forwards, namespaces := map[string]any{}, map[string]any{}, map[string]any{}
	for _, n := range modelNames {
		var e mEntry
		if rng.IntN(2) == 0 {
			v := rng.IntN(2) == 0
			e.ro = &v
			clusters[n] = map[string]any{"readOnly": v}
		}
		if rng.IntN(3) == 0 {
			v := rng.IntN(2) == 0
			e.fwd = &v
			forwards[n] = []any{map[string]any{"id": "pf", "namespace": "db", "resource": "svc", "targetKind": "Service", "targetName": "pg", "localPort": 5432, "remotePort": 5432, "enabled": v}}
		}
		if rng.IntN(2) == 0 {
			v := fmt.Sprint("ns-", rng.IntN(4))
			e.ns = &v
			namespaces[n] = v
		}
		if !e.empty() {
			initial[n] = e
		}
	}
	if rng.IntN(2) == 0 {
		m.startup = modelNames[rng.IntN(len(modelNames))]
	}
	paths := make([]string, len(m.listed))
	for i, f := range m.listed {
		paths[i] = m.path(f)
	}
	cfgDoc := map[string]any{"kubeconfigPaths": paths, "clusters": clusters, "portForwards": forwards}
	if m.startup != "" {
		cfgDoc["startupCluster"] = m.startup
	}
	cfgJSON, _ := json.Marshal(cfgDoc)
	sessJSON, _ := json.Marshal(map[string]any{"activeNamespaces": namespaces})
	writeStateFiles(t, string(cfgJSON), string(sessJSON))
	m.old = maps.Clone(initial)
	m.log = append(m.log, fmt.Sprintf("seed %d: files %+v listed %v state %v startup %q", seed, m.files, m.listed, initial, m.startup))

	m.start()
	m.migrate(initial)
	m.settle()
	m.check()
	for range steps {
		m.step()
		m.check()
	}
}

func TestContextStateModel(t *testing.T) {
	seeds := slices.Clone(modelRegressionSeeds)
	for i := range *modelRuns {
		seeds = append(seeds, uint64(i)+1)
	}
	clear(modelSeen)
	for _, seed := range seeds {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) { runModel(t, seed, 16) })
	}
	for _, what := range []string{"held at a migration", "hold ended", "hold ended in legacy state", "held entry won over the id's", "legacy state attached", "held state forgotten with its file", "write to a held name", "downgrade"} {
		t.Logf("%s: %d", what, modelSeen[what])
		// The held entry meeting an id entry at release needs a downgrade
		// during a hold that lasts: rare, so asserted on long runs only (it
		// has a unit test, TestHold_HeldEntryWinsOverTheIDsAtRelease).
		if len(seeds) >= 100 && (what != "held entry won over the id's" || len(seeds) >= 1000) {
			testza.AssertTrue(t, modelSeen[what] > 0, "no sequence reached: "+what)
		}
	}
}
