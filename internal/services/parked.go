package services

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session"
)

// Parked state is state a file keeps under a context name, not an id: from
// before context ids, or written by an older build. It applies to no
// context and causes no action: no connection, port-forward, tab, startup
// cluster or setting of any context comes from it. One exception only
// protects: while a name is held, every loaded context of that name is
// read-only when the parked settings say so (ReadOnly).
//
// A name is held when its state is parked while a listed kubeconfig that
// did not load comes before its first definer. When it is parked, the
// context it belongs to is recorded if it is known (config.HeldContext:
// the name's context in the first listed file known to define it), with the
// failed files before it the id memory knew nothing of, any of which may
// define the name too (the doubt). A hold ends by itself only by merging
// into the recorded context, once it is loaded and the doubt is gone (each
// doubtful file loaded without the name); never into whichever context has
// the name now. Otherwise the user decides in the issues panel: Apply to…
// (ApplyParked) or Discard (DiscardParked). Removing the file the recorded
// context belongs to discards the state when nothing is in doubt, and
// forgets the recorded context when something is (heldDefinedBy). Every
// merge and discard decides in one write of config.json, which records the
// outcome for session.json, so a crash never splits an entry.

// wireContextState is the context-id part of Startup: the id memory before
// the first kubeconfig load, then the migration of files from before ids and
// of the one switch for TLS verification, and after every later load the
// settling of parked state.
func (a *AppService) wireContextState(extraPaths []string) {
	a.clusterMgr.SetContextMemory(configMemory{cfg: a.config, sess: a.session})
	if err := a.clusterMgr.LoadKubeconfigs(extraPaths); err != nil {
		slox.Warn(a.ctx, "failed to load kubeconfigs", "error", err)
	}
	a.migrateContextState()
	a.splitSkipTLSVerify()
	a.FollowTLSVerify()
	a.clusterMgr.RefreshNames() // those that the settings had under names
	a.clusterMgr.OnLoad(func() { a.settleContextState(false) })
	a.clusterMgr.OnLoad(a.links.failed.Clear)
}

// migrateContextState moves the state of files from before context ids
// from names to ids, after the first kubeconfig load. A name meant the
// first context of that name in load order, so it moves to that context,
// unless a listed file that did not load, or loaded empty mid-rewrite,
// comes before it (Manager.Blockers): that file may define the name, and
// may be the context the name meant. Such a name is held, and its state
// parked. A name no loaded context has is parked too. config.json lists the
// held names in the write that migrates it; they hold the session's parked
// state too, whenever that file migrates.
func (a *AppService) migrateContextState() {
	mgr, cfg, sess := a.clusterMgr, a.config, a.session
	ids := map[string]string{}
	held := map[string]config.HeldContext{}
	for _, key := range slices.Concat(cfg.PendingContextKeys(), sess.PendingContextKeys()) {
		if _, done := ids[key]; done {
			continue
		}
		if _, done := held[key]; done {
			continue
		}
		if id, ok := mgr.Resolve(key); ok && string(id) == key {
			ids[key] = key
			continue
		}
		id, match := mgr.ResolveName(key)
		switch {
		case match == cluster.NameUnknown && cluster.LooksLikeID(key):
			// An id no context has now: an older build ran in between and
			// dropped the id memory, and the context's file is missing.
			// It stays, inert until the context is back (review D1).
			ids[key] = key
		case match == cluster.NameUnknown:
		case len(mgr.Blockers(key)) > 0:
			held[key] = a.holdRecord(key)
		default:
			ids[key] = string(id)
		}
	}
	if len(held) > 0 {
		slox.Warn(a.ctx, "kubeconfig files that did not load come before these contexts: their settings are parked until those files load", "contexts", slices.Sorted(maps.Keys(held)))
	}
	if err := cfg.MigrateContextKeys(ids, held); err != nil {
		slox.Error(a.ctx, "config: moving settings to context ids failed; using them in memory, the file is unchanged", "error", err)
	}
	// config.json may have migrated in an earlier start that stopped before
	// the session did: the session's held names join its list.
	if err := cfg.Park(nil, held); err != nil {
		slox.Error(a.ctx, "config: recording held context names failed", "error", err)
	}
	if err := sess.MigrateContextKeys(ids); err != nil {
		slox.Error(a.ctx, "session: moving state to context ids failed; using it in memory, the file is unchanged", "error", err)
	}
	a.settleContextState(true)
}

// isStateKey reports whether key is a context id state can be stored under:
// a loaded or remembered context's, the in-cluster context's, or any key of
// an id's form (an id the memory lost, review D1).
func (a *AppService) isStateKey(key string) bool {
	if key == cluster.InClusterContextName || cluster.LooksLikeID(key) || a.clusterMgr.Remembers(cluster.ContextID(key)) {
		return true
	}
	id, ok := a.clusterMgr.Resolve(key)
	return ok && string(id) == key
}

// holdRecord is what a name parked as held belongs to, by the list now.
func (a *AppService) holdRecord(name string) config.HeldContext {
	id, doubt := a.clusterMgr.HoldRecord(name)
	return config.HeldContext{ID: string(id), Doubt: doubt}
}

// settleContextState runs after every kubeconfig load. First it finishes
// any merge or discard a crash cut after its config.json write. State a
// migrated file keeps under a key that is no context id is parked, held
// when a file is known to define its name (its record taken now), so that
// it never applies to a context by name. A held name's doubt shrinks by
// each doubtful file that loaded; once its recorded context is loaded and
// nothing is in doubt, it merges there. Any other parked name merges only
// while exactly one loaded context has the name and no failed file comes
// before it (decision 4). Tabs reopen only at a start, before the frontend
// reads the session.
func (a *AppService) settleContextState(withTabs bool) {
	a.parkMu.Lock()
	defer a.parkMu.Unlock()
	mgr, cfg, sess := a.clusterMgr, a.config, a.session
	a.finishOutcomes(withTabs)
	// Beside a config.json of a newer version nothing can be held: the
	// strays are left alone.
	if cfg.CanHold() {
		var strays []string
		for _, k := range slices.Concat(cfg.ContextKeys(), sess.ContextKeys()) {
			if !a.isStateKey(k) && !slices.Contains(strays, k) {
				strays = append(strays, k)
			}
		}
		held := map[string]config.HeldContext{}
		for _, n := range strays {
			if rec := a.holdRecord(n); rec.ID != "" {
				held[n] = rec
			}
		}
		// A name held before records (an earlier build's list) gets one.
		for _, n := range cfg.HeldNames() {
			if _, recorded := cfg.Held(n); !recorded {
				held[n] = a.holdRecord(n)
			}
		}
		if len(strays) > 0 {
			slox.Warn(a.ctx, "context state stored under names, not context ids: parked until its context is known", "contexts", strays)
		}
		if err := cfg.Park(strays, held); err != nil {
			slox.Warn(a.ctx, "config: parking context settings failed", "error", err)
		}
		// The held names too: open tabs of one (an earlier build kept them
		// in openTabs) are parked, not reopened.
		if err := sess.Park(slices.Concat(strays, cfg.HeldNames())); err != nil {
			slox.Warn(a.ctx, "session: parking context state failed", "error", err)
		}
	}
	if withTabs {
		sess.RestorePendingTabs()
	}
	a.repeatChoices(withTabs)
	for _, name := range cfg.HeldNames() {
		rec, _ := cfg.Held(name)
		if a.resolveDoubt(name, &rec) {
			if err := cfg.SetHeld(name, rec); err != nil {
				slox.Warn(a.ctx, "config: recording a held name failed", "context", name, "error", err)
			}
		}
		if _, loaded := mgr.Resolve(rec.ID); rec.Settled() && loaded {
			a.autoMerge(name, rec.ID, withTabs)
		}
	}
	held := cfg.HeldNames()
	for _, name := range a.parkedNames() {
		if slices.Contains(held, name) || len(mgr.Blockers(name)) > 0 {
			continue
		}
		if id, match := mgr.ResolveName(name); match == cluster.NameUnique {
			a.autoMerge(name, string(id), withTabs)
		}
	}
}

// resolveDoubt drops from rec's doubt every file that loaded; one that
// defines the name moves to Contested. Whether rec changed.
func (a *AppService) resolveDoubt(name string, rec *config.HeldContext) bool {
	var doubt []string
	for _, path := range rec.Doubt {
		loaded, defines := a.clusterMgr.SourceLoaded(path, name)
		switch {
		case !loaded:
			doubt = append(doubt, path)
		case defines:
			rec.Contested = append(rec.Contested, path)
		}
	}
	changed := len(doubt) != len(rec.Doubt)
	rec.Doubt = doubt
	return changed
}

// finishOutcomes does the session.json part of every merge or discard
// whose config.json part is done, then forgets it.
func (a *AppService) finishOutcomes(withTabs bool) {
	for name, o := range a.config.Outcomes() {
		var err error
		if o.Discard {
			err = a.session.DiscardParked(name)
		} else {
			err = a.session.MergeParked(name, o.Into, withTabs)
		}
		if err == nil {
			err = a.config.ClearOutcome(name)
		}
		if err != nil {
			slox.Warn(a.ctx, "finishing a parked context state change failed", "context", name, "error", err)
		}
	}
}

// autoMerge merges name into id, as nobody chose, and tells the user what
// happened (a notice, and the issues panel for this run).
func (a *AppService) autoMerge(name, id string, withTabs bool) {
	summary := a.summarize(name, id)
	if err := a.mergeParked(name, id, withTabs); err != nil {
		return
	}
	a.tellMerged(summary)
	a.Emit("app:notice", map[string]string{"level": "info", "kind": "parked", "context": id, "message": summary.Text})
}

func (a *AppService) tellMerged(did MergeSummary) {
	a.mergedMu.Lock()
	defer a.mergedMu.Unlock()
	a.merged = append(a.merged, did)
}

// parkedNames lists every name with parked state in either file, or held.
func (a *AppService) parkedNames() []string {
	names := a.config.ParkedNames()
	if a.session != nil {
		names = append(names, a.session.LegacyNames()...)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// mergeParked merges name's parked state into id. The config.json write
// decides it (merged, no longer held, the outcome recorded); the session
// part follows, and a crash in between is finished by the next settling
// (finishOutcomes).
func (a *AppService) mergeParked(name, id string, withTabs bool) error {
	slox.Info(a.ctx, "merging parked context state", "context", name, "into", a.clusterMgr.DisplayName(id))
	return a.changeParked(name, func() error { return a.config.MergeParked(name, id) }, func() error { return a.session.MergeParked(name, id, withTabs) })
}

func (a *AppService) changeParked(name string, cfgPart, sessPart func() error) error {
	if !a.config.CanHold() {
		return errors.New("config.json is of a newer klados, so what it keeps is left as it is")
	}
	if err := cfgPart(); err != nil {
		slox.Warn(a.ctx, "config: changing parked context settings failed", "context", name, "error", err)
		return err
	}
	if err := sessPart(); err != nil {
		slox.Warn(a.ctx, "session: changing parked context state failed", "context", name, "error", err)
		return err
	}
	return a.config.ClearOutcome(name)
}

// ApplyParked merges what is parked under name into ref, a loaded context
// of that name the user picked (rule 3b).
func (a *AppService) ApplyParked(name, ref string) error {
	a.parkMu.Lock()
	defer a.parkMu.Unlock()
	if !slices.Contains(a.parkedNames(), name) {
		return fmt.Errorf("no settings are kept for %q", name)
	}
	id, err := a.parkedTarget(name, ref)
	if err != nil {
		return err
	}
	mark := a.config.ParkedMark(name)
	if err := a.mergeParked(name, id, false); err != nil {
		return err
	}
	a.keepChoice(name, session.ParkedChoice{Into: id, Of: mark})
	return nil
}

// keepChoice has the next start do the same, if config.json is not written.
func (a *AppService) keepChoice(name string, c session.ParkedChoice) {
	if !a.config.Detached() {
		return
	}
	a.session.Update(func(s *session.Session) {
		if s.ParkedChoices == nil {
			s.ParkedChoices = map[string]session.ParkedChoice{}
		}
		s.ParkedChoices[name] = c
	})
}

// repeatChoices does what the user chose in an earlier run, once the context is
// there. At the start, when all of config.json is known, a choice about something
// that it does not keep any more is forgotten.
func (a *AppService) repeatChoices(start bool) {
	if !a.config.Detached() {
		return
	}
	var chosen map[string]session.ParkedChoice
	a.session.Read(func(s *session.Session) { chosen = maps.Clone(s.ParkedChoices) })
	for name, c := range chosen {
		if !slices.Contains(a.parkedNames(), name) || a.config.ParkedMark(name) != c.Of {
			if start {
				a.session.Update(func(s *session.Session) { delete(s.ParkedChoices, name) })
			}
			continue
		}
		did, do := a.summarize(name, c.Into), a.discardLocked
		if c.Into != "" {
			if _, loaded := a.clusterMgr.Resolve(c.Into); !loaded {
				continue
			}
			do = func(name string) error { return a.mergeParked(name, c.Into, start) }
		}
		if do(name) == nil {
			// The file may have come to keep the same again since then.
			did.Text = "As you chose in an earlier run: " + did.Text
			a.tellMerged(did)
		}
	}
}

func (a *AppService) parkedTarget(name, ref string) (string, error) {
	id, ok := a.clusterMgr.Resolve(ref)
	if !ok {
		return "", &UnknownContextError{Ref: ref}
	}
	if a.clusterMgr.NameOf(string(id)) != name {
		return "", fmt.Errorf("settings kept for %q apply only to a context called %q, not to %s", name, name, a.clusterMgr.DisplayName(string(id)))
	}
	return string(id), nil
}

// DiscardParked deletes what is parked under name, in both files, and ends
// its hold.
func (a *AppService) DiscardParked(name string) error {
	a.parkMu.Lock()
	defer a.parkMu.Unlock()
	mark := a.config.ParkedMark(name)
	if err := a.discardLocked(name); err != nil {
		return err
	}
	a.keepChoice(name, session.ParkedChoice{Of: mark})
	return nil
}

func (a *AppService) discardLocked(name string) error {
	if !slices.Contains(a.parkedNames(), name) {
		return fmt.Errorf("no settings are kept for %q", name)
	}
	slox.Info(a.ctx, "discarding parked context state", "context", name)
	return a.changeParked(name, func() error { return a.config.DiscardParked(name) }, func() error { return a.session.DiscardParked(name) })
}

// removeDefinedBy applies rule 3c before path leaves the list: a held
// name whose recorded context comes from path is discarded when nothing is
// in doubt, as removing a file deleted its contexts' settings before
// context ids; when something is, the recorded context is forgotten and
// the state stays parked for the user.
func (a *AppService) removeDefinedBy(path string) {
	a.parkMu.Lock()
	defer a.parkMu.Unlock()
	for _, name := range a.config.HeldNames() {
		rec, _ := a.config.Held(name)
		src, ok := a.clusterMgr.SourceOf(cluster.ContextID(rec.ID))
		if rec.ID == "" || !ok || !cluster.SameSource(path, src) {
			continue
		}
		if len(rec.Doubt)+len(rec.Contested) == 0 {
			slox.Info(a.ctx, "discarding the parked settings of a held context name: the removed kubeconfig is its context's", "path", path, "context", name)
			if err := a.discardLocked(name); err != nil {
				slox.Warn(a.ctx, "discarding parked settings of a removed kubeconfig failed", "context", name, "error", err)
			}
			continue
		}
		slox.Info(a.ctx, "the removed kubeconfig held the context parked settings were recorded for; other files may define it: they stay parked", "path", path, "context", name)
		rec.ID = ""
		if err := a.config.SetHeld(name, rec); err != nil {
			slox.Warn(a.ctx, "config: recording a held name failed", "context", name, "error", err)
		}
	}
}

// ParkedContext is a parked name as the kubeconfig issues panel shows it.
type ParkedContext struct {
	Name string `json:"name"`
	// Held: its parked settings guard every context of the name.
	Held bool `json:"held"`
	// ReadOnly: held, and every loaded context of the name is read-only
	// for it.
	ReadOnly bool `json:"readOnly"`
	// Target is the context the state is recorded to belong to (held), if
	// known; TargetLoaded whether it is loaded now.
	Target       *ParkedTarget `json:"target,omitempty"`
	TargetLoaded bool          `json:"targetLoaded,omitempty"`
	// Doubt are files listed before it that did not load and may define the
	// name; Contested files that loaded and do.
	Doubt     []string `json:"doubt,omitempty"`
	Contested []string `json:"contested,omitempty"`
	// Reason says why the state is parked.
	Reason   string                `json:"reason"`
	Settings config.ParkedSettings `json:"settings"`
	Session  session.ParkedState   `json:"session"`
	// Contexts are the loaded contexts of the name, where Apply can put it.
	Contexts []ParkedTarget `json:"contexts"`
}

type ParkedTarget struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

// parked describes every parked name for the issues panel.
func (a *AppService) parked() []ParkedContext {
	mgr := a.clusterMgr
	held := a.config.HeldNames()
	contexts := mgr.ListContexts()
	var out []ParkedContext
	for _, name := range a.parkedNames() {
		p := ParkedContext{
			Name:     name,
			Held:     slices.Contains(held, name),
			ReadOnly: a.config.HeldReadOnly(name),
			Settings: a.config.Parked(name),
			Contexts: []ParkedTarget{},
		}
		if a.session != nil {
			p.Session = a.session.Parked(name)
		}
		for _, kc := range contexts {
			if kc.Name == name {
				p.Contexts = append(p.Contexts, ParkedTarget{ID: string(kc.ID), DisplayName: kc.DisplayName})
			}
		}
		rec, _ := a.config.Held(name)
		p.Doubt, p.Contested = rec.Doubt, rec.Contested
		if rec.ID != "" {
			_, p.TargetLoaded = mgr.Resolve(rec.ID)
			p.Target = &ParkedTarget{ID: rec.ID, DisplayName: "a context that is not loaded now"}
			if p.TargetLoaded {
				p.Target.DisplayName = mgr.DisplayName(rec.ID)
			}
		}
		switch {
		case p.Held && len(p.Contested) > 0:
			p.Reason = fmt.Sprintf("%s, listed before the context these settings were kept for, define %q too, so it is not known which context they belong to.", strings.Join(p.Contested, ", "), name)
		case p.Held && len(p.Doubt) > 0:
			var listed, gone []string
			for _, path := range p.Doubt {
				if mgr.SourceListed(path) {
					listed = append(listed, path)
				} else {
					gone = append(gone, path)
				}
			}
			var parts []string
			if len(listed) > 0 {
				parts = append(parts, fmt.Sprintf("A kubeconfig file listed before the first one defining %q did not load (%s). It may define %q too, so it is not known which context these settings belong to until it loads.", name, strings.Join(listed, ", "), name))
			}
			if len(gone) > 0 {
				parts = append(parts, fmt.Sprintf("A kubeconfig file that may have defined %q is no longer listed and never loaded (%s), so it will not tell whose these settings are.", name, strings.Join(gone, ", ")))
			}
			p.Reason = strings.Join(append(parts, "Apply them to a context, or discard them."), " ")
		case p.Held && p.Target == nil:
			p.Reason = fmt.Sprintf("The file of the context these settings were kept for was removed while other files might define %q, so it is not known which context they belong to.", name)
		case p.Held && !p.TargetLoaded:
			p.Reason = fmt.Sprintf("They belong to a %q context whose file does not load now.", name)
		case len(p.Contexts) == 0:
			p.Reason = fmt.Sprintf("No loaded kubeconfig file defines %q.", name)
		case len(p.Contexts) > 1:
			p.Reason = fmt.Sprintf("%d loaded kubeconfig files define %q.", len(p.Contexts), name)
		default:
			var blocked []string
			for _, f := range mgr.Blockers(name) {
				blocked = append(blocked, f.Path)
			}
			p.Reason = fmt.Sprintf("A kubeconfig file listed before the one defining %q did not load (%s).", name, strings.Join(blocked, ", "))
		}
		out = append(out, p)
	}
	return out
}

// MergeSummary says what merging what is parked under a name into a
// context (Into), or discarding it (no Into), does: by kinds of settings,
// never values, and which contexts stop being read-only.
type MergeSummary struct {
	Name     string        `json:"name"`
	Into     *ParkedTarget `json:"into,omitempty"`
	Fills    []string      `json:"fills,omitempty"`
	Drops    []string      `json:"drops,omitempty"`
	Gone     []string      `json:"gone,omitempty"`
	Writable []string      `json:"writable,omitempty"`
	Text     string        `json:"text"`
}

var settingLabels = map[string]string{
	"displayName":        "display name",
	"accentColor":        "accent colour",
	"compactRows":        "compact rows",
	"favoriteNamespaces": "favourite namespaces",
	"metrics":            "Prometheus URL",
	"prometheusUrl":      "Prometheus URL",
	"columnPrefs":        "column settings",
	"savedFilters":       "saved filters",
	"volumeBrowser":      "volume browser settings",
	"realtime":           "loading settings",
	"readOnly":           "read-only",

	"insecureSkipTLSVerify": "skipped TLS verification",
}

func settingLabel(key string) string {
	if l, ok := settingLabels[key]; ok {
		return l
	}
	return key
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// summarize says what merging name into id does; with no id, what
// discarding it does.
func (a *AppService) summarize(name, id string) MergeSummary {
	cfg, mgr := a.config, a.clusterMgr
	sum := MergeSummary{Name: name}
	kept := cfg.Parked(name)
	sess := session.ParkedState{}
	if a.session != nil {
		sess = a.session.Parked(name)
	}
	if id == "" {
		for _, k := range kept.Settings {
			sum.Gone = append(sum.Gone, settingLabel(k))
		}
		if kept.PrometheusURL {
			sum.Gone = append(sum.Gone, "Prometheus URL")
		}
		if kept.Forwards > 0 {
			sum.Gone = append(sum.Gone, count(kept.Forwards, "saved port-forward", "saved port-forwards"))
		}
		if sess.Namespace {
			sum.Gone = append(sum.Gone, "namespace")
		}
		if sess.Tabs > 0 {
			sum.Gone = append(sum.Gone, count(sess.Tabs, "open tab", "open tabs"))
		}
		if kept.StartupCluster {
			sum.Gone = append(sum.Gone, "startup cluster")
		}
	} else {
		sum.Into = &ParkedTarget{ID: id, DisplayName: mgr.DisplayName(id)}
		pv := cfg.PreviewMerge(name, id)
		if cfg.MergedReadOnly(name, id) && !cfg.ResolveForCluster(id).ReadOnly {
			sum.Fills = append(sum.Fills, "read-only")
		}
		for _, k := range pv.Fills {
			sum.Fills = append(sum.Fills, settingLabel(k))
		}
		for _, k := range pv.Drops {
			sum.Drops = append(sum.Drops, settingLabel(k))
		}
		if pv.Forwards > 0 {
			sum.Fills = append(sum.Fills, count(pv.Forwards, "saved port-forward (off)", "saved port-forwards (off)"))
		}
		var sp session.MergePreview
		if a.session != nil {
			sp = a.session.PreviewMerge(name, id)
		}
		if sp.NamespaceFills {
			sum.Fills = append(sum.Fills, "namespace")
		}
		if sp.NamespaceDrops {
			sum.Drops = append(sum.Drops, "namespace")
		}
		if sp.Tabs > 0 {
			sum.Fills = append(sum.Fills, count(sp.Tabs, "open tab (at the next start)", "open tabs (at the next start)"))
		}
		if pv.StartupCluster {
			sum.Gone = append(sum.Gone, "startup cluster")
		}
		if slices.Contains(kept.Settings, "insecureSkipTLSVerify") {
			sum.Gone = append(sum.Gone, settingLabel("insecureSkipTLSVerify"))
		}
		if sess.Connected {
			sum.Gone = append(sum.Gone, "connection")
		}
	}
	for _, kc := range mgr.ListContexts() {
		if kc.Name != name || !a.ReadOnly(string(kc.ID)) {
			continue
		}
		after := cfg.ResolveForCluster(string(kc.ID)).ReadOnly
		if string(kc.ID) == id {
			after = cfg.MergedReadOnly(name, id)
		}
		if !after {
			sum.Writable = append(sum.Writable, kc.DisplayName)
		}
	}
	var parts []string
	if sum.Into != nil {
		parts = append(parts, fmt.Sprintf("Into %s: %s.", sum.Into.DisplayName, listOr(sum.Fills, "nothing it has not set itself")))
		if len(sum.Drops) > 0 {
			parts = append(parts, fmt.Sprintf("Dropped, %s has its own: %s.", sum.Into.DisplayName, strings.Join(sum.Drops, ", ")))
		}
		if len(sum.Gone) > 0 {
			parts = append(parts, "Not carried over: "+strings.Join(sum.Gone, ", ")+".")
		}
	} else {
		parts = append(parts, "Deleted: "+listOr(sum.Gone, "nothing but the name")+".")
	}
	if len(sum.Writable) > 0 {
		parts = append(parts, "No longer read-only: "+strings.Join(sum.Writable, ", ")+".")
	}
	sum.Text = fmt.Sprintf("Settings kept for %q from before context ids. ", name) + strings.Join(parts, " ")
	return sum
}

func listOr(items []string, none string) string {
	if len(items) == 0 {
		return none
	}
	return strings.Join(items, ", ")
}

// PreviewParked says what ApplyParked(name, ref) would do, or with no ref
// DiscardParked(name).
func (a *AppService) PreviewParked(name, ref string) (MergeSummary, error) {
	a.parkMu.Lock()
	defer a.parkMu.Unlock()
	if !slices.Contains(a.parkedNames(), name) {
		return MergeSummary{}, fmt.Errorf("no settings are kept for %q", name)
	}
	id := ""
	if ref != "" {
		var err error
		if id, err = a.parkedTarget(name, ref); err != nil {
			return MergeSummary{}, err
		}
	}
	return a.summarize(name, id), nil
}

// mergedByThemselves lists the parked entries merged or discarded with nobody
// choosing in this run.
func (a *AppService) mergedByThemselves() []MergeSummary {
	a.mergedMu.Lock()
	defer a.mergedMu.Unlock()
	return slices.Clone(a.merged)
}
