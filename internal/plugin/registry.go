package plugin

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/sasha-s/go-deadlock"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/resource"
	words "github.com/Vilsol/klados/internal/visible"
)

type PluginStatus string

const (
	StatusActive   PluginStatus = "active"
	StatusDisabled PluginStatus = "disabled"
	StatusErrored  PluginStatus = "errored"
	// StatusAsks: off until the user agrees to what it asks for.
	StatusAsks PluginStatus = "asks"
)

type SidebarEntry struct {
	Category string `json:"category"`
	Label    string `json:"label"`
	GVR      string `json:"gvr"`
	Icon     string `json:"icon,omitempty"`
	Plugin   string `json:"plugin"`
}

type ResourcePerm struct {
	Group    string   `json:"group"`
	Version  string   `json:"version"`
	Resource string   `json:"resource"`
	Verbs    []string `json:"verbs"`
}

type DetailTabEntry struct {
	PluginName string       `json:"pluginName"`
	GVR        string       `json:"gvr"`
	ID         string       `json:"id"`
	Label      string       `json:"label"`
	Component  string       `json:"component"`
	Perms      PermsSummary `json:"perms"`
}

type CommandEntry struct {
	PluginName string       `json:"pluginName"`
	ID         string       `json:"id"`
	Label      string       `json:"label"`
	Icon       *string      `json:"icon,omitempty"`
	Component  *string      `json:"component,omitempty"`
	Perms      PermsSummary `json:"perms"`
}

type OverviewFieldEntry struct {
	PluginName string `json:"pluginName"`
	GVR        string `json:"gvr"`
	ID         string `json:"id"`
	Label      string `json:"label"`
	Component  string `json:"component"`
}

// ListColumnEntry is a plugin list column. ColumnID names its cells in the
// realtime Projector's set ("<plugin>/<id>", inputs "<plugin>/<id>:<name>").
type ListColumnEntry struct {
	PluginName  string            `json:"pluginName"`
	GVR         string            `json:"gvr"`
	ID          string            `json:"id"`
	ColumnID    string            `json:"columnId"`
	Label       string            `json:"label"`
	Component   string            `json:"component"`
	Expr        string            `json:"expr"`
	SortExpr    string            `json:"sortExpr,omitempty"`
	Inputs      map[string]string `json:"inputs,omitempty"`
	NeedsObject bool              `json:"needsObject,omitempty"`
	Width       int               `json:"width,omitempty"`
}

type ContextMenuEntry struct {
	PluginName string `json:"pluginName"`
	GVR        string `json:"gvr"`
	ID         string `json:"id"`
	Label      string `json:"label"`
	Component  string `json:"component"`
}

type HeaderWidgetEntry struct {
	PluginName string `json:"pluginName"`
	ID         string `json:"id"`
	Component  string `json:"component"`
}

type StatusBarEntry struct {
	PluginName string `json:"pluginName"`
	ID         string `json:"id"`
	Component  string `json:"component"`
}

type MetricQueryEntry struct {
	PluginName string `json:"pluginName"`
	GVR        string `json:"gvr"`
	Name       string `json:"name"`
	Query      string `json:"query"`
	Unit       string `json:"unit"`
}

type PermsSummary struct {
	Resources []ResourcePerm `json:"resources,omitempty"`
	Logs      bool           `json:"logs,omitempty"`
	Exec      bool           `json:"exec,omitempty"`
	Storage   bool           `json:"storage,omitempty"`
	Events    bool           `json:"events,omitempty"`
	Wasi      []string       `json:"wasi,omitempty"`
}

type PluginInfo struct {
	Name             string   `json:"name"`
	Version          string   `json:"version"`
	DisplayName      string   `json:"displayName"`
	Description      string   `json:"description,omitempty"`
	Status           string   `json:"status"`
	Error            string   `json:"error,omitempty"`
	ConflictWarnings []string `json:"conflictWarnings,omitempty"`
	// LeavesOut says what it takes of klados' own from the pages of kinds, which do
	// not say it (resource.WithPlugins).
	LeavesOut   []string      `json:"leavesOut,omitempty"`
	Dir         string        `json:"dir"`
	Permissions *PermsSummary `json:"permissions,omitempty"`
	// Grants says what it may do.
	Grants []Grant `json:"grants,omitempty"`
	// Second: another klados owns the plugin (Owner), so nothing that it stores,
	// its settings neither, can be changed here.
	Second bool `json:"second,omitempty"`
	// Confirmed: the user looked at the permissions and agreed. Not for a plugin
	// from before klados asked.
	Confirmed bool `json:"confirmed"`
	// Development: klados asks nothing when its files change on disk.
	Development bool `json:"development,omitempty"`
	// Components is how many parts of it are JavaScript of its own.
	Components int `json:"components,omitempty"`
	// ComponentsRun: that JavaScript runs, with the whole of klados.
	ComponentsRun bool `json:"componentsRun,omitempty"`
	// ComponentsChanged: it does not, as it is not what the user trusted.
	ComponentsChanged bool `json:"componentsChanged,omitempty"`
	// UI is the outcome of loading the plugin's templates: each file and
	// every problem with its place (docs/PLUGIN_UI.md, 10.6).
	UI *ui.Set `json:"ui,omitempty"`
	// Failures are the expressions of its templates that failed in open
	// panels (5.7); the server's ListPlugins adds them.
	Failures []ui.Failure `json:"failures,omitempty"`
	// Load counts the loads of every plugin up to this one's last, so it
	// differs after each reload of it. 0 for one that never loaded.
	Load uint64 `json:"-"`
	// Reloading: the plugin is between two loads (Registry.Reloading), the rest
	// is what it was.
	Reloading bool `json:"-"`
}

type Registry struct {
	mu               deadlock.RWMutex
	plugins          []*LoadedPlugin
	sidebarEntries   []SidebarEntry
	detailTabs       []DetailTabEntry
	commands         []CommandEntry
	overviewFields   []OverviewFieldEntry
	listColumns      []ListColumnEntry
	contextMenuItems []ContextMenuEntry
	headerWidgets    []HeaderWidgetEntry
	statusBarWidgets []StatusBarEntry
	metricQueries    []MetricQueryEntry
	pluginNames      map[string]struct{}
	// Names held by RegisterFailed: they run nothing and take no key.
	failed map[string]bool
	// The load each registered plugin came from (PluginInfo.Load).
	loadOf map[string]uint64
	// What the plugins between two loads were (Reloading).
	reloading map[string]PluginInfo
	ctx       context.Context
	// Template cells of active plugins (columns.go), and the loads so far.
	templateCells []templateCell
	loads         uint64
	// kladosColumns are the kinds that the user has klados' own columns for.
	kladosColumns map[string]bool
	logMu         mutex
	overLogged    map[string]int
}

func NewRegistry(ctx context.Context) *Registry {
	return &Registry{pluginNames: make(map[string]struct{}), failed: map[string]bool{}, loadOf: map[string]uint64{}, reloading: map[string]PluginInfo{}, ctx: ctx}
}

// Register validates a plugin's descriptors and collects sidebar entries.
// Descriptors are stored in the plugin registry only — the frontend is responsible
// for merging them with builtins (via GetPluginDescriptors), which supports hot-reload.
// Returns an error if the plugin name is already registered, or if a
// registered plugin, active or not, has the same PluginKey: expressions could
// not tell the output of the two apart.
func (r *Registry) Register(p *LoadedPlugin, descReg *resource.Registry) error {
	name := p.Manifest.Name
	// Parsing the expressions of a hostile plugin takes seconds, and readers
	// of the registry do not wait for it.
	listColumns, err := r.validate(p, descReg)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.pluginNames[name]; exists {
		return fmt.Errorf("plugin %q already registered", name)
	}
	key := PluginKey(name)
	for other := range r.pluginNames {
		if PluginKey(other) == key && !r.failed[other] {
			return fmt.Errorf("plugin %q cannot be used together with plugin %q: expressions would read the output of both as plugins.%s; uninstall one of them", name, other, key)
		}
	}

	if p.Manifest.Extensions != nil {
		for _, se := range p.Manifest.Extensions.Sidebar {
			r.sidebarEntries = append(r.sidebarEntries, toSidebarEntry(se, name))
		}
		perms := derefPermsSummary(buildPermsSummary(p.Manifest.Permissions))
		for _, dt := range p.Manifest.Extensions.DetailTabs {
			if p.NoComponents || replaced(p.UI, "detailTab", dt.Id, dt.Gvr) {
				continue
			}
			r.detailTabs = append(r.detailTabs, DetailTabEntry{
				PluginName: name,
				GVR:        dt.Gvr,
				ID:         dt.Id,
				Label:      dt.Label,
				Component:  dt.Component,
				Perms:      perms,
			})
		}
		for _, cmd := range p.Manifest.Extensions.Commands {
			if p.UI.Template("command", cmd.Id) != nil || p.NoComponents && cmd.Component != nil {
				continue
			}
			r.commands = append(r.commands, CommandEntry{
				PluginName: name,
				ID:         cmd.Id,
				Label:      cmd.Label,
				Icon:       cmd.Icon,
				Component:  cmd.Component,
				Perms:      perms,
			})
		}
		for _, of := range p.Manifest.Extensions.OverviewFields {
			gvr := ""
			if of.Gvr != nil {
				gvr = *of.Gvr
			}
			if p.NoComponents || replaced(p.UI, "overviewField", of.Id, gvr) {
				continue
			}
			r.overviewFields = append(r.overviewFields, OverviewFieldEntry{
				PluginName: name, GVR: gvr, ID: of.Id, Label: of.Label, Component: of.Component,
			})
		}
		for _, lc := range listColumns {
			if !p.NoComponents && !replaced(p.UI, "listColumn", lc.ID, lc.GVR) {
				r.listColumns = append(r.listColumns, lc)
			}
		}
		for _, cm := range p.Manifest.Extensions.ContextMenu {
			gvr := ""
			if cm.Gvr != nil {
				gvr = *cm.Gvr
			}
			if p.NoComponents || replaced(p.UI, "contextMenu", cm.Id, gvr) {
				continue
			}
			r.contextMenuItems = append(r.contextMenuItems, ContextMenuEntry{
				PluginName: name, GVR: gvr, ID: cm.Id, Label: cm.Label, Component: cm.Component,
			})
		}
		for _, hw := range p.Manifest.Extensions.HeaderWidgets {
			if p.NoComponents || p.UI.Template("headerWidget", hw.Id) != nil {
				continue
			}
			r.headerWidgets = append(r.headerWidgets, HeaderWidgetEntry{
				PluginName: name, ID: hw.Id, Component: hw.Component,
			})
		}
		for _, sb := range p.Manifest.Extensions.StatusBar {
			if p.NoComponents || p.UI.Template("statusBar", sb.Id) != nil {
				continue
			}
			r.statusBarWidgets = append(r.statusBarWidgets, StatusBarEntry{
				PluginName: name, ID: sb.Id, Component: sb.Component,
			})
		}
		for _, mg := range p.Manifest.Extensions.Metrics {
			for _, q := range mg.Queries {
				r.metricQueries = append(r.metricQueries, MetricQueryEntry{
					PluginName: name, GVR: mg.Gvr, Name: q.Name, Query: q.Query, Unit: q.Unit,
				})
			}
		}
	}

	r.loads++
	r.loadOf[name] = r.loads
	r.templateCells = append(r.templateCells, collectTemplateCells(p, fmt.Sprintf("%s#%d", name, r.loads))...)

	p.Status = StatusActive
	r.pluginNames[name] = struct{}{}
	r.plugins = append(r.plugins, p)
	slox.Info(r.ctx, "plugin registered", "plugin", name)
	logUIProblems(r.ctx, name, p.UI)
	return nil
}

// replaced tells whether a template takes the place of the manifest's
// component for a slot (docs/PLUGIN_UI.md, 9.4): one of the same id and kind.
func replaced(set *ui.Set, slot, id, gvr string) bool {
	t := set.Template(slot, id)
	return t != nil && (t.GVR == gvr || t.GVR == "*")
}

// anyKindActions are the actions of klados that a plugin's descriptor may offer,
// by klados' own label: they act on the object they are shown for, whatever its
// kind, and ask first. The others do not: "pause" pauses the Deployment that has
// the object's name, with no question. The plugin needs no permission for any.
var anyKindActions = map[string]string{"delete": "Delete", "restart": "Restart", "scale": "Scale"}

// validate checks a plugin's descriptors and list columns, and gives the
// latter.
func (r *Registry) validate(p *LoadedPlugin, descReg *resource.Registry) ([]ListColumnEntry, error) {
	name := p.Manifest.Name
	for _, d := range p.Descriptors {
		if err := descReg.Validate(d); err != nil {
			return nil, fmt.Errorf("plugin %q descriptor %s: %w", name, d.GVR(), err)
		}
	}
	// A plan is data: a wrong one costs the plugin its plan, not its kinds.
	for _, d := range p.Descriptors {
		if _, err := d.LoadPlan.Plan(); err != nil {
			slox.Warn(r.ctx, "ignoring an invalid load plan", "plugin", name, "gvr", d.GVR(), "error", err)
			d.LoadPlan = nil
		}
	}
	for _, d := range p.Descriptors {
		var kept []resource.Action
		for _, a := range d.Actions {
			label, ok := anyKindActions[a.Name]
			if !ok {
				p.ConflictWarnings = append(p.ConflictWarnings, fmt.Sprintf("action %q left out of %s: klados does it for a kind of its own only", plainMessage(a.Name), d.GVR()))
				continue
			}
			a.Label = label
			kept = append(kept, a)
		}
		d.Actions = kept
		d.Plugin, d.KladosColumns = name, false
		if len(d.Columns) > 0 {
			builtin, _ := descReg.Get(d.GVR())
			d.Columns = withKladosColumns(d.Columns, builtin)
		}
	}
	var listColumns []ListColumnEntry
	if p.Manifest.Extensions != nil {
		seen := map[string]bool{}
		for _, lc := range p.Manifest.Extensions.ListColumns {
			entry := toListColumnEntry(name, lc)
			if seen[entry.GVR+"\x00"+entry.ID] {
				return nil, fmt.Errorf("plugin %q declares list column %q twice for %s", name, lc.Id, entry.GVR)
			}
			seen[entry.GVR+"\x00"+entry.ID] = true
			if err := descReg.Validate(&resource.Descriptor{Columns: []resource.Column{entry.Column()}}); err != nil {
				return nil, fmt.Errorf("plugin %q list column %q: %w", name, lc.Id, err)
			}
			listColumns = append(listColumns, entry)
		}
	}
	return listColumns, nil
}

// logUIProblems logs a plugin's template problems once per load: at ERROR
// when a template was refused, else at WARN.
func logUIProblems(ctx context.Context, name string, set *ui.Set) {
	if set == nil || len(set.Problems) == 0 {
		return
	}
	if n := set.Errors(); n > 0 {
		slox.Error(ctx, "plugin templates loaded with problems", "plugin", name, "errors", n, "problems", ui.Format(set.Problems))
		return
	}
	slox.Warn(ctx, "plugin templates loaded with warnings", "plugin", name, "problems", ui.Format(set.Problems))
}

// UI returns an active plugin's loaded templates, or nil. A reload replaces the set
// in one step, so a caller sees the old set or the new one, never a mix.
func (r *Registry) UI(name string) *ui.Set {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, p := range r.plugins {
		if p.Manifest != nil && p.Manifest.Name == name && p.Status == StatusActive {
			return p.UI
		}
	}
	return nil
}

// Active returns an active plugin's manifest and templates, of one load. Both
// are shared: never modify them.
func (r *Registry) Active(name string) (m *types.ManifestV1Json, set *ui.Set, ok bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, p := range r.plugins {
		if p.Manifest != nil && p.Manifest.Name == name && p.Status == StatusActive {
			return p.Manifest, p.UI, true
		}
	}
	return nil, nil, false
}

// ComponentsDir is the folder of an active plugin whose JavaScript runs.
func (r *Registry) ComponentsDir(name string) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, p := range r.plugins {
		if p.Manifest.Name == name && p.Status == StatusActive && !p.NoComponents && p.Components() > 0 {
			return p.Dir, true
		}
	}
	return "", false
}

// RegisterFailed lists a plugin that could not load (see Failed), so the
// plugin page shows it with its error. It contributes nothing.
func (r *Registry) RegisterFailed(p *LoadedPlugin) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	name := p.Manifest.Name
	if _, exists := r.pluginNames[name]; exists {
		return fmt.Errorf("plugin %q already registered", name)
	}
	p.Status = StatusErrored
	r.pluginNames[name] = struct{}{}
	r.failed[name] = true
	r.plugins = append(r.plugins, p)
	return nil
}

// Deactivate removes a plugin's extension points (sidebar, tabs, commands)
// but keeps its entry in the registry for management UI display.
func (r *Registry) Deactivate(name string) {
	slox.Info(r.ctx, "plugin deactivated", "plugin", name)
	r.mu.Lock()
	defer r.mu.Unlock()

	r.sidebarEntries = filterSidebarEntries(r.sidebarEntries, name)
	r.detailTabs = filterDetailTabs(r.detailTabs, name)
	r.commands = filterCommands(r.commands, name)
	r.overviewFields = filterOverviewFields(r.overviewFields, name)
	r.listColumns = filterListColumns(r.listColumns, name)
	r.contextMenuItems = filterContextMenuItems(r.contextMenuItems, name)
	r.headerWidgets = filterHeaderWidgets(r.headerWidgets, name)
	r.statusBarWidgets = filterStatusBarWidgets(r.statusBarWidgets, name)
	r.metricQueries = filterMetricQueries(r.metricQueries, name)
	r.templateCells = slices.DeleteFunc(r.templateCells, func(tc templateCell) bool { return tc.plugin == name })
}

// Remove completely removes a plugin from the registry (for uninstall).
func (r *Registry) Remove(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var plugins []*LoadedPlugin
	for _, p := range r.plugins {
		if p.Manifest.Name != name {
			plugins = append(plugins, p)
		}
	}
	r.plugins = plugins
	delete(r.pluginNames, name)
	delete(r.failed, name)
	delete(r.loadOf, name)

	r.sidebarEntries = filterSidebarEntries(r.sidebarEntries, name)
	r.detailTabs = filterDetailTabs(r.detailTabs, name)
	r.commands = filterCommands(r.commands, name)
	r.overviewFields = filterOverviewFields(r.overviewFields, name)
	r.listColumns = filterListColumns(r.listColumns, name)
	r.contextMenuItems = filterContextMenuItems(r.contextMenuItems, name)
	r.headerWidgets = filterHeaderWidgets(r.headerWidgets, name)
	r.statusBarWidgets = filterStatusBarWidgets(r.statusBarWidgets, name)
	r.metricQueries = filterMetricQueries(r.metricQueries, name)
	r.templateCells = slices.DeleteFunc(r.templateCells, func(tc templateCell) bool { return tc.plugin == name })
}

// Reloading says that a plugin is about to be removed and registered again.
// Until done is called GetPlugins keeps it, marked, so that nobody takes the
// time in between for its end. Call done once the plugin is registered or has
// failed, and announce the outcome after it.
func (r *Registry) Reloading(name string) (done func()) {
	infos := r.GetPlugins()
	i := slices.IndexFunc(infos, func(p PluginInfo) bool { return p.Name == name })
	if i < 0 {
		return func() {}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reloading[name] = infos[i]
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.reloading, name)
	}
}

// SetStatus updates the status of a registered plugin.
func (r *Registry) SetStatus(name string, status PluginStatus, errMsg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.plugins {
		if p.Manifest.Name == name {
			p.Status = status
			p.ErrorMessage = errMsg
			return
		}
	}
}

// AddConflictWarning adds a warning to a registered plugin's entry.
func (r *Registry) AddConflictWarning(name, warning string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.plugins {
		if p.Manifest.Name == name {
			p.ConflictWarnings = append(slices.Clone(p.ConflictWarnings), warning)
			return
		}
	}
}

func (r *Registry) GetPlugins() []PluginInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]PluginInfo, len(r.plugins), len(r.plugins)+len(r.reloading))
	for i, p := range r.plugins {
		out[i] = toPluginInfo(p)
		out[i].LeavesOut = r.leavesOut(p)
		out[i].Load = r.loadOf[p.Manifest.Name]
	}
	for name, info := range r.reloading {
		if _, registered := r.pluginNames[name]; !registered {
			info.Reloading = true
			out = append(out, info)
		}
	}
	return out
}

func (r *Registry) GetDescriptors() []*resource.Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var out []*resource.Descriptor
	for _, p := range r.plugins {
		if p.Status == StatusActive {
			for _, d := range p.Descriptors {
				out = append(out, r.shown(d))
			}
		}
	}
	return out
}

// SetKladosColumns says for which kinds the columns of plugin descriptors are
// left out.
func (r *Registry) SetKladosColumns(gvrs []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.kladosColumns = map[string]bool{}
	for _, gvr := range gvrs {
		r.kladosColumns[gvr] = true
	}
}

// shown is a plugin's descriptor as the user wants it. The caller holds mu.
func (r *Registry) shown(d *resource.Descriptor) *resource.Descriptor {
	if !r.kladosColumns[d.GVR()] {
		return d
	}
	c := *d
	c.Columns, c.KladosColumns = nil, true
	return &c
}

// leavableTabs and leavableActions are what a plugin can leave out on the page of a kind
// that klados knows from the cluster alone.
var leavableActions = []string{"scale", "edit-yaml", "delete"}

func leavableTabs() []string {
	return append(slices.DeleteFunc(slices.Clone(resource.UniversalPanels), func(p string) bool { return p == "yaml" }), "status")
}

// builtinKinds have a descriptor of klados' own, from which a plugin takes nothing.
var builtinKinds = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for _, d := range resource.BuiltinDescriptors() {
		out[d.GVR()] = true
	}
	return out
})

func (r *Registry) leavesOut(p *LoadedPlugin) (out []string) {
	for _, d := range p.Descriptors {
		if d = r.shown(d); p.Status != StatusActive || builtinKinds()[d.GVR()] {
			continue
		}
		has := slices.Clone(d.DetailPanels)
		for _, a := range d.Actions {
			has = append(has, a.Name)
		}
		var all []string
		left := func(what string, of []string) {
			var labels []string
			for _, name := range of {
				if slices.Contains(d.Without, name) && !slices.Contains(has, name) {
					labels = append(labels, strings.Replace(strings.ToUpper(name[:1])+name[1:], "Edit-yaml", "Edit YAML", 1))
				}
			}
			if len(labels) > 1 {
				what += "s"
			}
			if len(labels) > 0 {
				all = append(all, what+" "+words.List(labels))
			}
		}
		left("the tab", leavableTabs())
		left("the action", leavableActions)
		if len(d.Columns) > 0 {
			all = append(all, "klados' own columns of its list")
		}
		if len(all) > 0 {
			out = append(out, fmt.Sprintf("Leaves out for %s (%s): %s", plainMessage(cmp.Or(d.Kind, d.Resource)), plainMessage(d.Group), strings.Join(all, ", ")))
		}
	}
	return out
}

// withKladosColumns puts klados' own Name and Namespace before the columns of a
// plugin, which has neither: what tells objects apart is never a plugin's word.
// Whether a kind without a built-in descriptor has namespaces is left to
// whoever knows the cluster.
func withKladosColumns(cols []resource.Column, builtin *resource.Descriptor) []resource.Column {
	own := resource.FallbackColumns[:2]
	if builtin != nil {
		if named := slices.DeleteFunc(slices.Clone(builtin.Columns), func(c resource.Column) bool { return !namesObjects(c.ColumnID()) }); len(named) > 0 {
			own = named
		}
	}
	return append(slices.Clone(own), slices.DeleteFunc(slices.Clone(cols), func(c resource.Column) bool { return namesObjects(c.Name) || namesObjects(c.ID) })...)
}

func namesObjects(column string) bool {
	name := strings.ToLower(strings.TrimSpace(visible(column)))
	return name == "name" || name == "namespace"
}

func (r *Registry) GetSidebarEntries() []SidebarEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.sidebarEntries
}

func (r *Registry) GetDetailTabs() []DetailTabEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.detailTabs
}

func (r *Registry) GetCommands() []CommandEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.commands
}

func toPluginInfo(p *LoadedPlugin) PluginInfo {
	desc := ""
	if p.Manifest.Description != nil {
		desc = *p.Manifest.Description
	}
	status := string(p.Status)
	if status == "" {
		status = string(StatusActive)
	}
	return PluginInfo{
		Name:             p.Manifest.Name,
		Version:          p.Manifest.Version,
		DisplayName:      p.Manifest.DisplayName,
		Description:      desc,
		Status:           status,
		Error:            p.ErrorMessage,
		ConflictWarnings: p.ConflictWarnings,
		Dir:              p.Dir,
		Permissions:      buildPermsSummary(p.Manifest.Permissions),
		UI:               p.UI,

		Components:        p.Components(),
		ComponentsRun:     p.Components() > 0 && !p.NoComponents,
		ComponentsChanged: p.ComponentsChanged,
	}
}

func derefPermsSummary(p *PermsSummary) PermsSummary {
	if p == nil {
		return PermsSummary{}
	}
	return *p
}

func buildPermsSummary(perms *types.Permissions) *PermsSummary {
	if perms == nil {
		return nil
	}
	s := &PermsSummary{
		Resources: toResourcePerms(perms),
	}
	if perms.Logs != nil {
		s.Logs = *perms.Logs
	}
	if perms.Exec != nil {
		s.Exec = *perms.Exec
	}
	if perms.Storage != nil {
		s.Storage = *perms.Storage
	}
	if perms.Events != nil {
		s.Events = *perms.Events
	}
	if perms.Wasi != nil {
		w := perms.Wasi
		for _, cap := range []struct {
			flag *bool
			name string
		}{
			{w.Clock, "clock"}, {w.Env, "env"}, {w.Filesystem, "filesystem"}, {w.Network, "network"},
		} {
			if cap.flag != nil && *cap.flag {
				s.Wasi = append(s.Wasi, cap.name)
			}
		}
	}
	return s
}

func toResourcePerms(perms *types.Permissions) []ResourcePerm {
	if perms == nil {
		return nil
	}
	out := make([]ResourcePerm, len(perms.Resources))
	for i, rp := range perms.Resources {
		verbs := make([]string, len(rp.Verbs))
		for j, v := range rp.Verbs {
			verbs[j] = string(v)
		}
		out[i] = ResourcePerm{
			Group:    rp.Group,
			Version:  rp.Version,
			Resource: rp.Resource,
			Verbs:    verbs,
		}
	}
	return out
}

func toSidebarEntry(se types.SidebarEntry, pluginName string) SidebarEntry {
	icon := ""
	if se.Icon != nil {
		icon = *se.Icon
	}
	return SidebarEntry{
		Category: se.Category,
		Label:    se.Label,
		GVR:      se.Gvr,
		Icon:     icon,
		Plugin:   pluginName,
	}
}

func filterSidebarEntries(entries []SidebarEntry, name string) []SidebarEntry {
	var out []SidebarEntry
	for _, e := range entries {
		if e.Plugin != name {
			out = append(out, e)
		}
	}
	return out
}

func filterDetailTabs(tabs []DetailTabEntry, name string) []DetailTabEntry {
	var out []DetailTabEntry
	for _, t := range tabs {
		if t.PluginName != name {
			out = append(out, t)
		}
	}
	return out
}

func filterCommands(cmds []CommandEntry, name string) []CommandEntry {
	var out []CommandEntry
	for _, c := range cmds {
		if c.PluginName != name {
			out = append(out, c)
		}
	}
	return out
}

func filterOverviewFields(entries []OverviewFieldEntry, name string) []OverviewFieldEntry {
	var out []OverviewFieldEntry
	for _, e := range entries {
		if e.PluginName != name {
			out = append(out, e)
		}
	}
	return out
}

func filterListColumns(entries []ListColumnEntry, name string) []ListColumnEntry {
	var out []ListColumnEntry
	for _, e := range entries {
		if e.PluginName != name {
			out = append(out, e)
		}
	}
	return out
}

func filterContextMenuItems(entries []ContextMenuEntry, name string) []ContextMenuEntry {
	var out []ContextMenuEntry
	for _, e := range entries {
		if e.PluginName != name {
			out = append(out, e)
		}
	}
	return out
}

func filterHeaderWidgets(entries []HeaderWidgetEntry, name string) []HeaderWidgetEntry {
	var out []HeaderWidgetEntry
	for _, e := range entries {
		if e.PluginName != name {
			out = append(out, e)
		}
	}
	return out
}

func filterStatusBarWidgets(entries []StatusBarEntry, name string) []StatusBarEntry {
	var out []StatusBarEntry
	for _, e := range entries {
		if e.PluginName != name {
			out = append(out, e)
		}
	}
	return out
}

func (r *Registry) GetOverviewFields(gvr string) []OverviewFieldEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if gvr == "" {
		return r.overviewFields
	}
	var out []OverviewFieldEntry
	for _, e := range r.overviewFields {
		if e.GVR == gvr {
			out = append(out, e)
		}
	}
	return out
}

func (r *Registry) GetListColumns(gvr string) []ListColumnEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if gvr == "" {
		return r.listColumns
	}
	var out []ListColumnEntry
	for _, e := range r.listColumns {
		if e.GVR == gvr {
			out = append(out, e)
		}
	}
	return out
}

func (r *Registry) GetContextMenuItems(gvr string) []ContextMenuEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if gvr == "" {
		return r.contextMenuItems
	}
	var out []ContextMenuEntry
	for _, e := range r.contextMenuItems {
		if e.GVR == gvr {
			out = append(out, e)
		}
	}
	return out
}

func (r *Registry) GetHeaderWidgets() []HeaderWidgetEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.headerWidgets
}

func (r *Registry) GetStatusBarWidgets() []StatusBarEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.statusBarWidgets
}

func (r *Registry) GetLoadedPlugin(name string) *LoadedPlugin {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, p := range r.plugins {
		if p.Manifest != nil && p.Manifest.Name == name {
			return p
		}
	}
	return nil
}

func (r *Registry) GetMetricQueries(gvr string) []MetricQueryEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if gvr == "" {
		return r.metricQueries
	}
	var out []MetricQueryEntry
	for _, e := range r.metricQueries {
		if e.GVR == gvr {
			out = append(out, e)
		}
	}
	return out
}

func filterMetricQueries(entries []MetricQueryEntry, name string) []MetricQueryEntry {
	var out []MetricQueryEntry
	for _, e := range entries {
		if e.PluginName != name {
			out = append(out, e)
		}
	}
	return out
}
